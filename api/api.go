// Package api 是 goweb 的对外入口。
package api

import (
	"fmt"
	"time"

	"goweb/internal/bff"
	"goweb/internal/form"
	"goweb/internal/model"
	"goweb/internal/session"
	"goweb/internal/ssr"
	"goweb/internal/tmpl"
)

// 类型别名。
type (
	Page   = model.Page
	Field  = model.Field
	Call   = model.Call
	Result = model.Result
	Store  = session.Store
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	SessionTTL int // 会话存活秒数，默认 1800
	BudgetMS   int // 聚合预算毫秒，默认 300
	// BuildNumber 是当前构建号，进入 SSR 缓存键；为空按 "dev" 处理。
	BuildNumber string
	// RouteVersion 是 SPA 路由表版本，进入 SSR 缓存键；为空按 "route-v1" 处理。
	RouteVersion string
	// SSRCacheTTLSeconds 是首屏缓存 TTL 秒数，默认 600。
	SSRCacheTTLSeconds int
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{
		SessionTTL:         1800,
		BudgetMS:           300,
		BuildNumber:        "dev",
		RouteVersion:       "route-v1",
		SSRCacheTTLSeconds: 600,
	}
}

func (o Options) validate() error {
	if o.SessionTTL <= 0 || o.BudgetMS <= 0 {
		return fmt.Errorf("%w: SessionTTL=%d BudgetMS=%d", model.ErrBadOption, o.SessionTTL, o.BudgetMS)
	}
	return nil
}

// App 组装渲染、表单、会话与聚合。
type App struct {
	Opt      Options
	Sessions *Store
	Layout   string
	Partials map[string]string

	// Build 是当前发布版本身份（构建号 + 路由版本），进入所有 SSR 缓存键。
	Build ssr.Build
	// SSR 是版本化首屏缓存；Release 编排“失效旧构建 + 预热新构建”。
	SSR     *ssr.Cache
	Release *ssr.Rollout
}

// New 建应用。
func New(opt Options, layout string, partials map[string]string) (*App, error) {
	if err := opt.validate(); err != nil {
		return nil, err
	}
	build := ssr.Build{Number: opt.BuildNumber, RouteVersion: opt.RouteVersion}
	if build.Number == "" {
		build.Number = "dev"
	}
	if build.RouteVersion == "" {
		build.RouteVersion = "route-v1"
	}
	ttl := time.Duration(opt.SSRCacheTTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	cache := ssr.NewCacheWithOptions(ssr.CacheOptions{TTL: ttl})
	return &App{
		Opt:      opt,
		Sessions: session.New(time.Duration(opt.SessionTTL) * time.Second),
		Layout:   layout,
		Partials: partials,
		Build:    build,
		SSR:      cache,
		Release:  ssr.NewRollout(cache, build),
	}, nil
}

// SSRKey 计算当前构建下某首屏请求的版本化缓存键（含设备档位与裁剪后状态摘要）。
func (a *App) SSRKey(path string, s ssr.Snapshot, dev ssr.Device) string {
	return ssr.Key(ssr.KeySpec{Build: a.Build, Device: dev, Path: path, Snapshot: s})
}

// CachedFirstScreen 走版本化 SSR 缓存：命中直接返回缓存 HTML；
// 未命中时 render 收到按设备档位裁剪后的状态，渲染结果写回缓存。
func (a *App) CachedFirstScreen(path string, s ssr.Snapshot, dev ssr.Device,
	render func(trimmed ssr.Snapshot) (string, error)) (string, bool, error) {
	spec := ssr.KeySpec{Build: a.Build, Device: dev, Path: path, Snapshot: s}
	return a.SSR.GetOrRender(spec, render)
}

// DeploySSR 在应用上执行一次发布编排：预热 next 的全部目标键、切换版本指针、
// 失效旧构建键集合。targets 里的 Spec 版本会被强制为 next。
func (a *App) DeploySSR(next ssr.Build, targets []ssr.WarmTarget) (*ssr.DeployResult, error) {
	return a.Release.Deploy(next, targets)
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
