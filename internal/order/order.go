// Package order 是下单业务：内存订单仓储与“校验 → 幂等键 → 原子去重 → 建单 → 回放”编排。
//
// 它把 internal/idempotency 的去重原语接到真实业务上：
// HTTP 层（api 包）与仿真器（internal/idemsim）都通过 Service.Create 下单，
// 因此“双击/重试只建一条订单”的语义在接口测试与大规模核对中是同一份代码。
package order

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"goweb/internal/form"
	"goweb/internal/idempotency"
	"goweb/internal/model"
)

// FormID 是下单表单的业务标识（带版本）。键的组成部分，
// 同一用户的不同表单（下单/开票/兑换）靠它隔离。
const FormID = "order.create.v1"

// CheckoutTokenKey 是会话数据槽里锚定下单意图令牌的键名。
const CheckoutTokenKey = "order_token"

// Fields 下单表单字段与校验规则，复用 internal/form 的规则引擎，
// 服务端一次收集全部错误（与既有 Submit 行为一致）。
var Fields = []model.Field{
	{Name: "name", Label: "收货人", Rule: "required,len:2:32"},
	{Name: "phone", Label: "手机号", Rule: "required,phone"},
	{Name: "sku", Label: "商品", Rule: "required,oneof:sku-a|sku-b|sku-c"},
	{Name: "qty", Label: "数量", Rule: "required,int"},
	{Name: "address", Label: "地址", Rule: "required,len:5:120"},
}

// ErrNoUser 表示请求没有服务端认定的用户身份。
var ErrNoUser = errors.New("缺少登录用户")

// ErrMissingToken 表示请求没有携带下单意图令牌。
var ErrMissingToken = errors.New("缺少幂等令牌 idem_token")

// Order 是一张订单。
type Order struct {
	ID        string
	UserID    string
	FormID    string
	SKU       string
	Qty       string
	Phone     string
	Address   string
	CreatedAt time.Time
}

// Repository 是内存订单表。生产环境对应 orders 表，
// order_id 由数据库序列/雪花算法生成，幂等记录里存它用于回放。
type Repository struct {
	mu     sync.Mutex
	seq    int
	orders map[string]*Order
}

// NewRepository 建仓储。
func NewRepository() *Repository {
	return &Repository{orders: map[string]*Order{}}
}

// Create 落一张新订单并返回（ID 自动生成）。
func (r *Repository) Create(o *Order) *Order {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	o.ID = fmt.Sprintf("ORD-%06d", r.seq)
	if o.CreatedAt.IsZero() {
		o.CreatedAt = time.Now()
	}
	r.orders[o.ID] = o
	return o
}

// Get 按 ID 取订单。
func (r *Repository) Get(id string) (*Order, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.orders[id]
	return o, ok
}

// Count 返回订单总数（含重复请求若绕过幂等时产生的多行）。
func (r *Repository) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.orders)
}

// CountByUser 统计某用户的订单数。
func (r *Repository) CountByUser(user string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, o := range r.orders {
		if o.UserID == user {
			n++
		}
	}
	return n
}

// ValidationError 携带字段级校验错误，HTTP 层映射为 422 并回显表单。
type ValidationError struct {
	Errs map[string]string
}

func (e *ValidationError) Error() string { return "表单校验未通过" }

// CreateInput 是一次下单请求的材料。
type CreateInput struct {
	UserID    string            // 来自服务端会话，绝不取表单里的 user 字段
	FormID    string            // 表单/业务标识；留空用 FormID（下单服务默认）。仿真多表单消融时透传
	Token     string            // 表单隐藏域 idem_token（下单意图令牌，双击/重试复用）
	Timestamp string            // 请求时间戳，仅用于日志；正确键不使用
	RequestID string            // 每次请求唯一的 request-id，仅用于日志
	Fields    map[string]string // 业务字段（不含 idem_token）
}

// Service 把表单校验、幂等去重与订单仓储编排在一起。
type Service struct {
	idem  *idempotency.Store
	repo  *Repository
	keyer idempotency.KeyFunc
	now   func() time.Time
}

// NewService 建下单服务；keyer 传 nil 时使用推荐的 idempotency.FullKey。
// 仿真器可注入裁剪过字段的 KeyFunc 做消融实验。
func NewService(idem *idempotency.Store, repo *Repository, keyer idempotency.KeyFunc) *Service {
	if keyer == nil {
		keyer = idempotency.FullKey
	}
	return &Service{idem: idem, repo: repo, keyer: keyer, now: time.Now}
}

// SetKeyer 替换键构造（仿真消融用）。
func (s *Service) SetKeyer(k idempotency.KeyFunc) {
	if k != nil {
		s.keyer = k
	}
}

// Repository 暴露仓储（测试/HTTP 确认页用）。
func (s *Service) Repository() *Repository { return s.repo }

// Idem 暴露幂等存储（测试/观测用）。
func (s *Service) Idem() *idempotency.Store { return s.idem }

// Create 执行一次幂等下单。
//
// 返回 (订单, replay, err)：
//   - 校验失败返回 *ValidationError，且不占用幂等键（用户改完可重试）；
//   - 同键同体的重复请求返回首次订单且 replay=true，不会新增订单；
//   - 同键异体返回 idempotency.ErrPayloadMismatch（HTTP 映射 409）；
//   - 缺少用户/令牌返回哨兵错误（HTTP 映射 401/400）。
func (s *Service) Create(ctx context.Context, in CreateInput) (*Order, bool, error) {
	if strings.TrimSpace(in.UserID) == "" {
		return nil, false, ErrNoUser
	}
	if strings.TrimSpace(in.Token) == "" {
		return nil, false, ErrMissingToken
	}

	errs := form.Validate(Fields, in.Fields)
	if len(errs) > 0 {
		return nil, false, &ValidationError{Errs: errs}
	}

	// 只取声明过的业务字段并 Trim，保证指纹口径与校验口径一致。
	clean := make(map[string]string, len(Fields))
	for _, f := range Fields {
		clean[f.Name] = strings.TrimSpace(in.Fields[f.Name])
	}
	fp := idempotency.Fingerprint(idempotency.CanonicalForm(clean))

	formID := strings.TrimSpace(in.FormID)
	if formID == "" {
		formID = FormID
	}
	key := s.keyer(idempotency.Materials{
		UserID:    in.UserID,
		FormID:    formID,
		Token:     in.Token,
		PayloadFP: fp,
		Timestamp: in.Timestamp,
		RequestID: in.RequestID,
	})

	claim, err := s.idem.Begin(ctx, key, fp)
	if err != nil {
		return nil, false, err
	}
	if !claim.Won {
		o, ok := s.repo.Get(claim.Record.Outcome.OrderID)
		if !ok {
			return nil, false, fmt.Errorf("回放的订单不存在: %s", claim.Record.Outcome.OrderID)
		}
		return o, true, nil
	}

	o := &Order{
		UserID:    in.UserID,
		FormID:    formID,
		SKU:       clean["sku"],
		Qty:       clean["qty"],
		Phone:     clean["phone"],
		Address:   clean["address"],
		CreatedAt: s.now(),
	}
	o = s.repo.Create(o)
	_ = s.idem.Complete(key, idempotency.Outcome{OrderID: o.ID, Status: 200})
	return o, false, nil
}
