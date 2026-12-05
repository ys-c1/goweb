// Package fallback 定义可区分的错误兜底类型、每类的文案与跳转目标，
// 并按会话统计跳转次数，用上限阻断死链循环。
package fallback

import (
	"fmt"
	"sort"
	"sync"

	"goweb/internal/model"
)

// Kind 是可区分的错误类型。兜底策略集合的大小与它的数量一致：
// 每多一种用户能感知的错误，就多一条对应的兜底路径。
type Kind string

const (
	// KindExpired 失效：链接不存在、内容已下线。
	KindExpired Kind = "expired"
	// KindForbidden 无权限：登录状态不足或没有页面授权。
	KindForbidden Kind = "forbidden"
	// KindNetwork 网络错：下游请求失败或超时，页面数据没拿到。
	KindNetwork Kind = "network"
)

var kinds = []Kind{KindExpired, KindForbidden, KindNetwork}

// Kinds 返回全部可区分错误类型（按声明顺序）。
func Kinds() []Kind { return append([]Kind(nil), kinds...) }

// Valid 判断类型是否在集合内。
func (k Kind) Valid() bool {
	for _, one := range kinds {
		if k == one {
			return true
		}
	}
	return false
}

// ErrUnknownKind 表示配置里出现了集合之外的错误类型。
var ErrUnknownKind = fmt.Errorf("%w: 未知兜底类型", model.ErrBadOption)

// Strategy 是一类错误对应的兜底策略：文案不同，跳转目标也不同。
type Strategy struct {
	Kind    Kind
	Title   string // 兜底页标题
	Message string // 兜底页正文
	Target  string // 兜底页的跳转目标
}

// Override 是按类型覆盖配置的写法，留空字段沿用默认策略。
type Override struct {
	Title   string
	Message string
	Target  string
}

// Config 是完整的三类兜底策略表。
type Config struct {
	m map[Kind]Strategy
}

// DefaultConfig 返回三类兜底默认策略。三类的文案与跳转目标均不同：
// 失效回首页，无权限去登录，网络错去重试。
func DefaultConfig() Config {
	return Config{m: map[Kind]Strategy{
		KindExpired: {
			Kind:    KindExpired,
			Title:   "链接已失效",
			Message: "这个链接已经失效，可能内容已下线或地址有误。请从首页重新进入。",
			Target:  "/",
		},
		KindForbidden: {
			Kind:    KindForbidden,
			Title:   "没有访问权限",
			Message: "当前账号无权查看这个页面。请确认登录状态，或联系管理员开通权限。",
			Target:  "/login",
		},
		KindNetwork: {
			Kind:    KindNetwork,
			Title:   "网络连接异常",
			Message: "暂时无法连接到服务，页面数据没有加载成功。请检查网络后重试。",
			Target:  "/retry",
		},
	}}
}

// Get 取某一类的策略。
func (c Config) Get(k Kind) (Strategy, bool) {
	s, ok := c.m[k]
	return s, ok
}

// Len 返回策略数。
func (c Config) Len() int { return len(c.m) }

// Kinds 返回配置内实际存在的类型，按声明顺序。
func (c Config) Kinds() []Kind {
	out := make([]Kind, 0, len(c.m))
	for _, k := range kinds {
		if _, ok := c.m[k]; ok {
			out = append(out, k)
		}
	}
	return out
}

// Strategies 返回全部策略，按类型声明顺序。
func (c Config) Strategies() []Strategy {
	out := make([]Strategy, 0, len(c.m))
	for _, k := range kinds {
		if s, ok := c.m[k]; ok {
			out = append(out, s)
		}
	}
	return out
}

// Validate 校验策略集合：必须与可区分错误类型一一对应，文案与目标不能为空，
// 且三类目标必须各不相同，否则用户仍然无法靠落点区分错误。
func (c Config) Validate() error {
	if len(c.m) != len(kinds) {
		return fmt.Errorf("%w: 策略数 %d 与可区分错误类型数 %d 不一致", model.ErrBadOption, len(c.m), len(kinds))
	}
	targets := map[string]Kind{}
	for _, k := range kinds {
		s, ok := c.m[k]
		if !ok {
			return fmt.Errorf("%w: 缺少 %q 的兜底策略", model.ErrBadOption, k)
		}
		if s.Kind != k {
			return fmt.Errorf("%w: %q 的策略类型写成 %q", model.ErrBadOption, k, s.Kind)
		}
		if s.Title == "" || s.Message == "" || s.Target == "" {
			return fmt.Errorf("%w: %q 的标题、文案与跳转目标不能为空", model.ErrBadOption, k)
		}
		if prev, dup := targets[s.Target]; dup {
			return fmt.Errorf("%w: %q 与 %q 的跳转目标重复：%s", model.ErrBadOption, prev, k, s.Target)
		}
		targets[s.Target] = k
	}
	return nil
}

// Override 按类型覆盖标题、文案或跳转目标，未填的字段沿用默认。
// 返回新配置，原配置不变；覆盖后仍须通过 Validate。
func (c Config) Override(k Kind, o Override) (Config, error) {
	if !k.Valid() {
		return Config{}, fmt.Errorf("%w: %q", ErrUnknownKind, k)
	}
	if c.m == nil {
		return Config{}, fmt.Errorf("%w: 配置未初始化", model.ErrBadOption)
	}
	cur, ok := c.m[k]
	if !ok {
		return Config{}, fmt.Errorf("%w: 缺少 %q 的兜底策略", model.ErrBadOption, k)
	}
	if o.Title != "" {
		cur.Title = o.Title
	}
	if o.Message != "" {
		cur.Message = o.Message
	}
	if o.Target != "" {
		cur.Target = o.Target
	}

	next := Config{m: make(map[Kind]Strategy, len(c.m))}
	for kk, ss := range c.m {
		next.m[kk] = ss
	}
	next.m[k] = cur
	if err := next.Validate(); err != nil {
		return Config{}, err
	}
	return next, nil
}

// 到达上限后不再自动跳转，兜底页保留入口让用户自行选择。
const ReasonRedirectCap = "redirect_cap"

// Decision 是一次兜底判定结果。
type Decision struct {
	Kind             Kind
	Strategy         Strategy
	Redirect         bool   // 是否自动跳转；false 时停在兜底页，避免死链循环
	Target           string // 兜底页的跳转目标，自动跳转关闭时仍可作页面入口
	Reason           string // Redirect=false 的原因
	SessionRedirects int    // 本会话累计自动跳转次数（含本次）
	LinkHits         int    // 该链接在本会话累计进入兜底的次数
}

// Counter 按会话统计跳转次数与同一链接的重复次数。
type Counter struct {
	max int
	mu  sync.Mutex
	m   map[string]*sessionState
}

type sessionState struct {
	redirects int
	links     map[string]int
}

// NewCounter 建计数器；max 是一次会话允许自动跳转的次数。
func NewCounter(max int) (*Counter, error) {
	if max <= 0 {
		return nil, fmt.Errorf("%w: 跳转上限需为正数，实为 %d", model.ErrBadOption, max)
	}
	return &Counter{max: max, m: map[string]*sessionState{}}, nil
}

func (c *Counter) state(sessionID string) *sessionState {
	s, ok := c.m[sessionID]
	if !ok {
		s = &sessionState{links: map[string]int{}}
		c.m[sessionID] = s
	}
	return s
}

// record 记一次兜底进入；返回是否允许自动跳转、会话累计跳转数、该链接累计次数。
func (c *Counter) record(sessionID, link string) (bool, int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.state(sessionID)
	s.links[link]++
	if s.redirects >= c.max {
		return false, s.redirects, s.links[link]
	}
	s.redirects++
	return true, s.redirects, s.links[link]
}

// Redirects 返回会话已自动跳转的次数。
func (c *Counter) Redirects(sessionID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.m[sessionID]; ok {
		return s.redirects
	}
	return 0
}

// LinkHits 返回某链接在会话内进入兜底的次数。
func (c *Counter) LinkHits(sessionID, link string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.m[sessionID]; ok {
		return s.links[link]
	}
	return 0
}

// Forget 清掉一个会话的计数，供会话结束时回收。
func (c *Counter) Forget(sessionID string) {
	c.mu.Lock()
	delete(c.m, sessionID)
	c.mu.Unlock()
}

// Decider 用一组策略对错误做兜底判定。
type Decider struct {
	cfg Config
	ctr *Counter
}

// New 建判定器：策略集合必须覆盖全部可区分类型，maxRedirects 是每会话自动跳转上限。
func New(cfg Config, maxRedirects int) (*Decider, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	ctr, err := NewCounter(maxRedirects)
	if err != nil {
		return nil, err
	}
	return &Decider{cfg: cfg, ctr: ctr}, nil
}

// Config 返回当前策略集合。
func (d *Decider) Config() Config { return d.cfg }

// Decide 为一次错误选出兜底策略，并记一次会话跳转。
// 同一会话自动跳转达到上限后 Redirect=false，原因记为 ReasonRedirectCap。
// sessionID 必须标识到访客；空 ID 会让所有匿名访客共用一份预算，直接报错。
func (d *Decider) Decide(sessionID, link string, k Kind) (Decision, error) {
	if sessionID == "" {
		return Decision{}, fmt.Errorf("%w: 会话 ID 为空，无法按会话统计跳转", model.ErrBadOption)
	}
	s, ok := d.cfg.Get(k)
	if !ok {
		return Decision{}, fmt.Errorf("%w: %q", ErrUnknownKind, k)
	}
	allowed, sessionRedirects, linkHits := d.ctr.record(sessionID, link)
	dec := Decision{
		Kind:             k,
		Strategy:         s,
		Redirect:         allowed,
		Target:           s.Target,
		SessionRedirects: sessionRedirects,
		LinkHits:         linkHits,
	}
	if !allowed {
		dec.Reason = ReasonRedirectCap
	}
	return dec, nil
}

// Redirects 返回会话已自动跳转的次数。
func (d *Decider) Redirects(sessionID string) int { return d.ctr.Redirects(sessionID) }

// LinkHits 返回某链接进入兜底的次数。
func (d *Decider) LinkHits(sessionID, link string) int { return d.ctr.LinkHits(sessionID, link) }

// Forget 清掉会话计数。
func (d *Decider) Forget(sessionID string) { d.ctr.Forget(sessionID) }

// SortedStrategies 返回按类型排序的策略，便于稳定展示或调试。
func (d *Decider) SortedStrategies() []Strategy {
	out := d.cfg.Strategies()
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}
