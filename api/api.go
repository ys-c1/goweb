// Package api 是 goweb 的对外入口。
package api

import (
	"fmt"
	"net/http"
	"time"

	"goweb/internal/bff"
	"goweb/internal/cookiex"
	"goweb/internal/domain"
	"goweb/internal/form"
	"goweb/internal/model"
	"goweb/internal/session"
	"goweb/internal/tmpl"
)

// 类型别名。
type (
	Page    = model.Page
	Field   = model.Field
	Call    = model.Call
	Result  = model.Result
	Store   = session.Store
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	SessionTTL int   // 会话存活秒数，默认 1800
	BudgetMS   int   // 聚合预算毫秒，默认 300
	// CookieScope 控制会话 cookie 作用域：cookiex.HostOnly（默认，仅主站）
	// 或 cookiex.Domain（父域共享，覆盖清单内全部业务子域）。
	CookieScope cookiex.Scope
	// SameSite 默认 Lax；确有跨站回跳需求时显式传 None（库会强制 Secure）。
	SameSite http.SameSite
	// Registry 是热更子域清单；Scope=Domain 时必填，父域从这里取，禁止在代码里写死域名。
	Registry *domain.Registry
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options { return Options{SessionTTL: 1800, BudgetMS: 300} }

func (o Options) validate() error {
	if o.SessionTTL <= 0 || o.BudgetMS <= 0 {
		return fmt.Errorf("%w: SessionTTL=%d BudgetMS=%d", model.ErrBadOption, o.SessionTTL, o.BudgetMS)
	}
	if o.CookieScope != cookiex.HostOnly && o.CookieScope != cookiex.Domain {
		return fmt.Errorf("%w: CookieScope 非法 %d", model.ErrBadOption, o.CookieScope)
	}
	if o.CookieScope == cookiex.Domain && o.Registry == nil {
		return fmt.Errorf("%w: 父域共享必须提供子域清单 Registry，域名不得硬编码", model.ErrBadOption)
	}
	return nil
}

// App 组装渲染、表单、会话与聚合。
type App struct {
	Opt      Options
	Sessions *Store
	Layout   string
	Partials map[string]string
}

// New 建应用。
func New(opt Options, layout string, partials map[string]string) (*App, error) {
	if err := opt.validate(); err != nil {
		return nil, err
	}
	return &App{Opt: opt, Sessions: session.New(time.Duration(opt.SessionTTL) * time.Second),
		Layout: layout, Partials: partials}, nil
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

// Login 建会话并返回会话 ID（保持原有无 HTTP 依赖的用法）。
func (a *App) Login(user string) string { return a.Sessions.Create(user) }

// CookieOptions 按当前配置生成 cookie 参数；Domain 模式的父域始终取自热更清单。
func (a *App) CookieOptions() cookiex.Options {
	opt := cookiex.Options{
		Scope:    a.Opt.CookieScope,
		TTL:      time.Duration(a.Opt.SessionTTL) * time.Second,
		SameSite: a.Opt.SameSite,
	}
	if a.Opt.CookieScope == cookiex.Domain {
		opt.ParentDomain = a.Opt.Registry.ParentDomain()
	}
	return opt
}

// LoginCookie 建会话并返回应下发的 Set-Cookie，作用域由配置决定。
func (a *App) LoginCookie(user string) *http.Cookie {
	return cookiex.New(a.Login(user), a.CookieOptions())
}

// LogoutCookie 返回注销用的过期 cookie，作用域与签发一致。
func (a *App) LogoutCookie() *http.Cookie { return cookiex.Clear(a.CookieOptions()) }
