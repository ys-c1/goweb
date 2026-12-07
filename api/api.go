// Package api 是 goweb 的对外入口。
package api

import (
	"fmt"
	"strings"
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
	State  = ssr.State
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	SessionTTL int // 会话存活秒数，默认 1800
	BudgetMS   int // 聚合预算毫秒，默认 300
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options { return Options{SessionTTL: 1800, BudgetMS: 300} }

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

// Login 建会话。
func (a *App) Login(user string) string { return a.Sessions.Create(user) }

// ClientInfo 是请求侧客户端的能力声明（版本号仅日志，能力位参与判定）。
type ClientInfo = ssr.ClientInfo

// Shape 是本次下发的状态形态。
type Shape = ssr.Shape

// BootPayload 是一次首屏状态下发的产物。
type BootPayload = ssr.Payload

// FromHeader 解析客户端能力声明头。
func FromHeader(raw string) ClientInfo { return ssr.FromHeader(raw) }

// RenderFor 按客户端能力位渲染页面：状态以带版本号的扁平串/信封内联，
// 插在 </body> 前；客户端连扁平都读不了时不下发状态，保留纯 SSR DOM。
//
// 注意：内联不做压缩/编码。老端只认得 "k=v&k=v" 原文，任何额外封装都会
// 让它重新变成“不可读”，这正是事故的复发点。
func (a *App) RenderFor(client ClientInfo, page Page, slots map[string]string, state State) (string, BootPayload, error) {
	html, err := a.Render(page, slots)
	if err != nil {
		return "", BootPayload{}, err
	}
	pl, err := ssr.Serve(state, client)
	if err != nil {
		// 无可用形态：不内联任何状态，页面照常返回。
		return html, pl, nil
	}
	ctype := "application/json"
	if pl.Shape == ssr.ShapeFlatV1 {
		ctype = "text/plain"
	}
	tag := fmt.Sprintf(`<script id="%s" type="%s" data-shape="%s" data-v="%d">%s</script>`,
		ssr.TagID, ctype, pl.Shape, pl.Version, pl.Body)
	return injectBeforeBodyClose(html, tag), pl, nil
}

func injectBeforeBodyClose(html, tag string) string {
	const closeTag = "</body>"
	if i := strings.LastIndex(html, closeTag); i >= 0 {
		return html[:i] + tag + html[i:]
	}
	return html + tag
}
