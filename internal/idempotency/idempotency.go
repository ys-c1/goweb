// Package idempotency 实现后端幂等：稳定键构造、请求体指纹与原子去重存储。
//
// 对应事故：表单双击（毫秒级两个请求，时间戳不同）与超时重试（秒~分钟级、
// 可能经过网关/SDK）都会让“完全相同的请求”到达建单接口，后端若无幂等，
// 就会建出两条订单。
//
// 核心结论（由 internal/idemsim 的受控实验核对）：
//   - 幂等正确性只能由后端保证：前端禁用按钮只是减少到达后端的双击概率；
//   - 键必须是“用户作用域 + 表单标识 + 下单意图令牌”的稳定复合键，
//     不能使用每次请求都变化的时间戳/请求 ID；
//   - 同键同体的重复请求只允许一个执行者建单，其余回放首次结果；
//   - 同键不同体属于键复用冲突，必须返回 409，不能静默回放旧单；
//   - 记录带 TTL，覆盖双击与重试的时间窗。
package idempotency

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

var (
	// ErrPayloadMismatch 同一幂等键绑定了不同的请求体指纹。
	ErrPayloadMismatch = errors.New("幂等键已用于不同请求内容")
	// ErrInFlight 同键的首次执行仍在进行，等待超时。
	ErrInFlight = errors.New("幂等键正在处理中")
	// ErrEmptyKey 幂等键为空。
	ErrEmptyKey = errors.New("幂等键不能为空")
)

// 键字段名。既用于规范化编码，也用于报告中的字段核对表。
const (
	PartUser    = "user"    // 用户标识：服务端会话解析，禁止取前端传值
	PartForm    = "form"    // 表单/业务标识（可带版本，如 order.create.v1）
	PartToken   = "token"   // 下单意图令牌：同一次下单的双击与重试原样复用
	PartPayload = "payload" // 请求体指纹：内容绑定（消融时可入键）
	PartTS      = "ts"      // 时间戳：仅用于反例与观测，不得作为稳定键成分
)

// keyDomain 做域分隔，避免与其它用途的哈希串混用。
const keyDomain = "goweb/idempotency-key/v1"

// Part 是幂等键的一个具名字段。
type Part struct {
	Name  string
	Value string
}

// EncodeKey 以带长度前缀的确定性编码拼接字段后做 SHA-256，返回 hex。
// 长度前缀消除 "ab"+"c" 与 "a"+"bc" 之类的拼接歧义；字段顺序由调用方固定。
func EncodeKey(parts ...Part) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", keyDomain)
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s=%d:%s;", len(p.Name), p.Name, len(p.Value), p.Value)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Materials 是合成键时可用的全部请求材料。
// Timestamp/RequestID 每次 HTTP 请求都不同，生产 KeyFunc 不得把它们放入键。
type Materials struct {
	UserID    string // 服务端会话认定的用户
	FormID    string // 表单/业务标识
	Token     string // 下单意图令牌（稳定锚点）
	PayloadFP string // 规范化请求体指纹
	Timestamp string // 请求时间戳（仅日志/反例）
	RequestID string // 每次请求唯一的 request-id（仅日志/反例）
}

// KeyFunc 由调用方决定键包含哪些材料；生产路径使用 FullKey。
type KeyFunc func(Materials) string

// FullKey 是推荐的生产键：用户作用域 + 表单标识 + 下单意图令牌。
//
// 请求体指纹不放进键，而是随记录保存并在 Begin 时校验：同一令牌出现
// 不同内容时返回 ErrPayloadMismatch（HTTP 409），而不是用新内容另建一单
// （若把载荷放进键，同令牌异体只会得到一个新键，失去冲突识别）。
func FullKey(m Materials) string {
	return EncodeKey(
		Part{Name: PartUser, Value: m.UserID},
		Part{Name: PartForm, Value: m.FormID},
		Part{Name: PartToken, Value: m.Token},
	)
}

// FullKeyWithPayload 把载荷指纹也纳入键，用于“四字段全含”的消融对照。
func FullKeyWithPayload(m Materials) string {
	return EncodeKey(
		Part{Name: PartUser, Value: m.UserID},
		Part{Name: PartForm, Value: m.FormID},
		Part{Name: PartToken, Value: m.Token},
		Part{Name: PartPayload, Value: m.PayloadFP},
	)
}

// TimestampOnlyKey 是被否定的反例：键里只有时间戳。
// 双击的两个请求时间戳必然不同，键不同 → 去重完全失效，重复率回到基线。
func TimestampOnlyKey(m Materials) string {
	return EncodeKey(Part{Name: PartTS, Value: m.Timestamp})
}

// NewToken 生成 128bit 加密随机令牌（hex），用作下单意图令牌。
func NewToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// 熵源不可用时继续发弱令牌等于放弃幂等，直接失败更安全。
		panic(fmt.Errorf("生成幂等令牌失败: %w", err))
	}
	return hex.EncodeToString(b)
}

// CanonicalForm 把表单字段按 key 排序后编码为确定性 JSON，
// 使字段提交顺序、map 遍历顺序不影响请求体指纹。
// 调用方应先 TrimSpace，并剔除 idem_token 等非业务字段。
func CanonicalForm(fields map[string]string) []byte {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	canon := make([][2]string, 0, len(keys))
	for _, k := range keys {
		canon = append(canon, [2]string{k, fields[k]})
	}
	b, _ := json.Marshal(canon) // [["k","v"],...] 结构与顺序均确定
	return b
}

// Fingerprint 返回规范字节的 SHA-256 hex。
func Fingerprint(canonical []byte) string {
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// Outcome 是首次执行成功后保存、供重复请求回放的结果。
type Outcome struct {
	OrderID string
	Status  int    // 预留：HTTP 状态码
	Body    []byte // 预留：可缓存首次响应体
}

// Record 是一个幂等键的去重记录（状态机：in-flight → done/failed）。
type Record struct {
	Key       string
	PayloadFP string
	Done      bool
	Outcome   Outcome
	Err       error
	CreatedAt time.Time
	ExpiresAt time.Time

	doneCh chan struct{}
}

// Claim 是 Begin 的结果。
type Claim struct {
	Key    string
	Won    bool    // true=本次调用赢得执行权，之后必须 Complete 或 Fail
	Record *Record // Won=false 时携带已完成记录的 Outcome
}

// Options 控制 Store 行为。
type Options struct {
	TTL          time.Duration // 记录保留时长，默认 24h（覆盖重试窗口）
	CheckPayload bool          // 是否校验同键载荷一致，默认 true
	Now          func() time.Time
	WaitInFlight time.Duration // 等待同键在途执行的上限，默认 5s
}

// Store 是带 TTL、并发安全的幂等记录表。
//
// 生产部署应把它换成数据库表，例如
//
//	CREATE TABLE idem_records (
//	  key TEXT PRIMARY KEY,            -- 或 (user_id, form_id, token) 联合唯一
//	  payload_fp TEXT NOT NULL,
//	  order_id TEXT NOT NULL,
//	  status TEXT NOT NULL,
//	  expires_at TIMESTAMP NOT NULL
//	);
//
// 用 INSERT ... ON CONFLICT DO NOTHING 抢占用，插入成功者建单，
// 冲突者读回记录回放——语义与本实现的 Begin/Complete 完全一致，
// 且多实例下依然成立（进程内 map 只用于演示、测试与仿真）。
type Store struct {
	ttl          time.Duration
	checkPayload bool
	now          func() time.Time
	wait         time.Duration

	mu sync.Mutex
	m  map[string]*Record
}

// NewStore 用默认选项建表（TTL 24h，开启载荷校验）。
func NewStore(ttl time.Duration) *Store {
	return NewStoreWithOptions(Options{TTL: ttl, CheckPayload: true})
}

// NewStoreWithOptions 建表。
func NewStoreWithOptions(opt Options) *Store {
	ttl := opt.TTL
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	now := opt.Now
	if now == nil {
		now = time.Now
	}
	wait := opt.WaitInFlight
	if wait <= 0 {
		wait = 5 * time.Second
	}
	return &Store{ttl: ttl, checkPayload: opt.CheckPayload, now: now, wait: wait, m: make(map[string]*Record)}
}

// Len 返回当前记录数（顺带惰性清理过期记录）。
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeLocked()
	return len(s.m)
}

// PurgeExpired 清理过期记录，返回删除条数。
func (s *Store) PurgeExpired() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.purgeLocked()
}

func (s *Store) purgeLocked() int {
	now := s.now()
	n := 0
	for k, r := range s.m {
		if now.After(r.ExpiresAt) {
			delete(s.m, k)
			n++
		}
	}
	return n
}

func (s *Store) expired(r *Record) bool { return s.now().After(r.ExpiresAt) }

// Begin 原子地占用一个幂等键：
//   - 键不存在或已过期：创建 in-flight 记录并返回 Won=true；
//     调用方执行建单后必须 Complete，失败必须 Fail；
//   - 键已完成且载荷一致：返回 Won=false 与首次 Outcome（回放）；
//   - 键已完成但载荷不一致（开启校验）：返回 ErrPayloadMismatch；
//   - 键在途且载荷一致：等待首个执行者落定后回放，超时返回 ErrInFlight；
//   - 键在途但载荷不一致：立即返回 ErrPayloadMismatch。
func (s *Store) Begin(ctx context.Context, key, payloadFP string) (*Claim, error) {
	if key == "" {
		return nil, ErrEmptyKey
	}
	s.mu.Lock()
	// 只惰性处理“当前键”的过期；绝不在每次 Begin 时全表扫描
	// （记录量随流量增长，全表 purge 会退化成 O(N²)）。
	// 全量过期清理由 PurgeExpired / 生产库的 expires_at 索引 + 定时任务负责。
	r, ok := s.m[key]
	if !ok {
		r = &Record{
			Key:       key,
			PayloadFP: payloadFP,
			CreatedAt: s.now(),
			ExpiresAt: s.now().Add(s.ttl),
			doneCh:    make(chan struct{}),
		}
		s.m[key] = r
		s.mu.Unlock()
		return &Claim{Key: key, Won: true, Record: r}, nil
	}
	if s.expired(r) {
		delete(s.m, key)
		r = &Record{
			Key:       key,
			PayloadFP: payloadFP,
			CreatedAt: s.now(),
			ExpiresAt: s.now().Add(s.ttl),
			doneCh:    make(chan struct{}),
		}
		s.m[key] = r
		s.mu.Unlock()
		return &Claim{Key: key, Won: true, Record: r}, nil
	}
	if s.checkPayload && r.PayloadFP != payloadFP {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: key=%s", ErrPayloadMismatch, key)
	}
	if r.Done {
		out := r.Outcome
		s.mu.Unlock()
		return &Claim{Key: key, Won: false, Record: &Record{Key: key, Done: true, Outcome: out, PayloadFP: r.PayloadFP}}, nil
	}
	ch := r.doneCh
	s.mu.Unlock()

	// 同键在途：等待首个执行者 Complete/Fail。
	wait := s.wait
	if dl, ok := ctx.Deadline(); ok {
		if d := time.Until(dl); d < wait {
			wait = d
		}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ch:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("%w: key=%s", ErrInFlight, key)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Err != nil {
		return nil, r.Err
	}
	if !r.Done {
		return nil, fmt.Errorf("%w: key=%s", ErrInFlight, key)
	}
	if s.checkPayload && r.PayloadFP != payloadFP {
		return nil, fmt.Errorf("%w: key=%s", ErrPayloadMismatch, key)
	}
	return &Claim{Key: key, Won: false, Record: &Record{Key: key, Done: true, Outcome: r.Outcome, PayloadFP: r.PayloadFP}}, nil
}

// Complete 由赢得执行权的一方在建单成功后调用：保存结果并唤醒等待者。
func (s *Store) Complete(key string, out Outcome) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.m[key]
	if !ok {
		return fmt.Errorf("幂等记录不存在: %s", key)
	}
	if r.Done && r.Err == nil {
		return nil // 重复完成直接忽略
	}
	r.Done = true
	r.Outcome = out
	close(r.doneCh)
	return nil
}

// Fail 由赢得执行权的一方在执行失败时调用：删除占用并唤醒等待者，
// 使客户端重试可以重新执行——失败的请求不占用幂等键。
func (s *Store) Fail(key string, cause error) {
	s.mu.Lock()
	r, ok := s.m[key]
	if !ok {
		s.mu.Unlock()
		return
	}
	delete(s.m, key)
	if !r.Done {
		r.Err = cause
		r.Done = true
		close(r.doneCh)
	}
	s.mu.Unlock()
}

// Get 读取已完成记录的结果（测试与调试用）。
func (s *Store) Get(key string) (Outcome, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.m[key]
	if !ok || !r.Done || r.Err != nil {
		return Outcome{}, false
	}
	return r.Outcome, true
}
