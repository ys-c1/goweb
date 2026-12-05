// Package api 是 goweb 的对外入口。
package api

import (
	"fmt"
	"time"

	"goweb/internal/bff"
	"goweb/internal/form"
	"goweb/internal/frag"
	"goweb/internal/model"
	"goweb/internal/session"
	"goweb/internal/tmpl"
)

// 类型别名。
type (
	Page     = model.Page
	Field    = model.Field
	Call     = model.Call
	Result   = model.Result
	Store    = session.Store
	Fragment = frag.Fragment
)

// 片段数据隔离模式，透传自 internal/frag。
const (
	FragIsolated = frag.Isolated // 按次隔离，生产默认
	FragShared   = frag.Shared   // 共享字典，仅用于复现对照，并发写不安全
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	SessionTTL    int // 会话存活秒数，默认 1800
	BudgetMS      int // 聚合预算毫秒，默认 300
	FragThreshold int // 片段深拷贝节点阈值，<=0 取 frag.DefaultNodeThreshold；大数据降级为顶层浅拷贝
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{SessionTTL: 1800, BudgetMS: 300, FragThreshold: frag.DefaultNodeThreshold}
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

// RenderFragments 并发渲染片段，每个会写数据的片段按次拿到独立数据字典。
// base 是共享底表，渲染过程不会回灌；返回 片段名 -> 渲染结果，可作为 partials 交给 Render。
func (a *App) RenderFragments(fragments []Fragment, base map[string]any) (map[string]string, error) {
	return a.RenderFragmentsMode(FragIsolated, fragments, base)
}

// RenderFragmentsMode 显式选择隔离模式；FragShared 仅供复现对照，生产不要用。
func (a *App) RenderFragmentsMode(mode frag.Mode, fragments []Fragment, base map[string]any) (map[string]string, error) {
	r, err := frag.New(mode, a.Opt.FragThreshold, fragments)
	if err != nil {
		return nil, err
	}
	return r.Render(base)
}

// Login 建会话。
func (a *App) Login(user string) string { return a.Sessions.Create(user) }
