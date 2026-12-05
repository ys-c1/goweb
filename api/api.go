// Package api 是 goweb 的对外入口。
package api

import (
	"fmt"
	"time"

	"goweb/internal/bff"
	"goweb/internal/fallback"
	"goweb/internal/form"
	"goweb/internal/model"
	"goweb/internal/route"
	"goweb/internal/session"
	"goweb/internal/tmpl"
)

// 类型别名。
type (
	Page   = model.Page
	Field  = model.Field
	Call   = model.Call
	Result = model.Result
	Store  = session.Store

	FallbackKind     = fallback.Kind
	FallbackStrategy = fallback.Strategy
	FallbackOverride = fallback.Override
	FallbackDecision = fallback.Decision
)

// 可区分错误类型。兜底策略数等于这里的类型数。
const (
	KindExpired   = fallback.KindExpired
	KindForbidden = fallback.KindForbidden
	KindNetwork   = fallback.KindNetwork
)

// 每会话自动跳转上限的默认值。观测到死链在单次会话里被重复点了五次。
const DefaultMaxFallbackRedirects = 5

// Options 是所有可调参数的唯一入口。
type Options struct {
	SessionTTL           int // 会话存活秒数，默认 1800
	BudgetMS             int // 聚合预算毫秒，默认 300
	MaxFallbackRedirects int // 每会话自动跳转上限，默认 5；0 表示用默认值
	// FallbackOverrides 按错误类型覆盖兜底文案与跳转目标，只填要改的字段。
	FallbackOverrides map[fallback.Kind]fallback.Override
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{
		SessionTTL:           1800,
		BudgetMS:             300,
		MaxFallbackRedirects: DefaultMaxFallbackRedirects,
	}
}

// normalize 把未填的可选项补成默认值，避免零值结构体直接不可用。
func (o Options) normalize() Options {
	if o.MaxFallbackRedirects == 0 {
		o.MaxFallbackRedirects = DefaultMaxFallbackRedirects
	}
	return o
}

func (o Options) validate() error {
	if o.SessionTTL <= 0 || o.BudgetMS <= 0 {
		return fmt.Errorf("%w: SessionTTL=%d BudgetMS=%d", model.ErrBadOption, o.SessionTTL, o.BudgetMS)
	}
	if o.MaxFallbackRedirects <= 0 {
		return fmt.Errorf("%w: MaxFallbackRedirects=%d", model.ErrBadOption, o.MaxFallbackRedirects)
	}
	return nil
}

// fallbackConfig 从默认策略出发，逐类套用覆盖配置。
func fallbackConfig(overrides map[fallback.Kind]fallback.Override) (fallback.Config, error) {
	cfg := fallback.DefaultConfig()
	for kind, ov := range overrides {
		next, err := cfg.Override(kind, ov)
		if err != nil {
			return fallback.Config{}, err
		}
		cfg = next
	}
	return cfg, nil
}

// App 组装渲染、表单、会话、聚合与兜底。
type App struct {
	Opt       Options
	Sessions  *Store
	Layout    string
	Partials  map[string]string
	Fallbacks *fallback.Decider
}

// New 建应用。
func New(opt Options, layout string, partials map[string]string) (*App, error) {
	opt = opt.normalize()
	if err := opt.validate(); err != nil {
		return nil, err
	}
	cfg, err := fallbackConfig(opt.FallbackOverrides)
	if err != nil {
		return nil, err
	}
	dec, err := fallback.New(cfg, opt.MaxFallbackRedirects)
	if err != nil {
		return nil, err
	}
	return &App{Opt: opt, Sessions: session.New(time.Duration(opt.SessionTTL) * time.Second),
		Layout: layout, Partials: partials, Fallbacks: dec}, nil
}

// Render 渲染页面；表单错误写进 page.Errs 后一并渲染。
func (a *App) Render(page Page, slots map[string]string) (string, error) {
	if page.Errs == nil {
		page.Errs = map[string]string{}
	}
	return tmpl.Render(a.Layout, a.Partials, slots, page)
}

// Submit 校验表单，返回错误表与渲染后的页面。
func (a *App) Submit(page Page, in map[string]string, slots map[string]string) (map[string]string, string, error) {
	errs := form.Validate(page.Forms, in)
	page.Errs = errs
	html, err := tmpl.Render(a.Layout, a.Partials, slots, page)
	return errs, html, err
}

// Aggregate 聚合下游，返回结果与降级信息。
func (a *App) Aggregate(calls []Call) ([]Result, int, []string) {
	rs := bff.Aggregate(calls, time.Duration(a.Opt.BudgetMS)*time.Millisecond)
	ok, failed := bff.Degrade(rs)
	return rs, ok, failed
}

// Login 建会话。
func (a *App) Login(user string) string { return a.Sessions.Create(user) }

// Logout 结束会话，同时回收该会话的兜底计数。
func (a *App) Logout(sessionID string) {
	a.Sessions.Delete(sessionID)
	a.Fallbacks.Forget(sessionID)
}

// RouteResult 是一次页面跳转的路由判定结果。
// Outcome 为命中时 Decision 为空；未匹配或拦截时 Decision 给出对应兜底。
type RouteResult struct {
	Index    int
	Params   []route.Param
	Outcome  route.Outcome
	Decision *FallbackDecision
}

// Resolve 在跳转前判定 path：命中返回路由信息，
// 未匹配落「失效」兜底，守卫拦截落「无权限」兜底，两类走向不同文案与不同目标。
// 网络错来自下游调用失败，由 DecideNetwork 单独判定。
func (a *App) Resolve(r *route.Router, sessionID, path string) (RouteResult, error) {
	idx, params, outcome := r.ResolveOutcome(path)
	res := RouteResult{Index: idx, Params: params, Outcome: outcome}
	if outcome == route.OutcomeHit {
		return res, nil
	}
	kind := KindExpired
	if outcome == route.OutcomeDenied {
		kind = KindForbidden
	}
	dec, err := a.Fallbacks.Decide(sessionID, path, kind)
	if err != nil {
		return res, err
	}
	res.Decision = &dec
	return res, nil
}

// DecideNetwork 为一次下游失败选兜底：走网络错文案与网络错的目标。
func (a *App) DecideNetwork(sessionID, link string) (FallbackDecision, error) {
	return a.Fallbacks.Decide(sessionID, link, KindNetwork)
}

// FallbackPage 把兜底判定转成可直接渲染的页面数据。
func (a *App) FallbackPage(dec FallbackDecision) Page {
	return Page{
		Name:  "fallback",
		Title: dec.Strategy.Title,
		Data: map[string]any{
			"kind":         string(dec.Kind),
			"message":      dec.Strategy.Message,
			"target":       dec.Target,
			"redirect":     dec.Redirect,
			"reason":       dec.Reason,
			"sessionJumps": dec.SessionRedirects,
			"linkHits":     dec.LinkHits,
		},
	}
}
