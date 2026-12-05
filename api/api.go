// Package api 是 goweb 的对外入口。
package api

import (
	"fmt"
	"time"

	"goweb/internal/bff"
	"goweb/internal/draft"
	"goweb/internal/form"
	"goweb/internal/model"
	"goweb/internal/session"
	"goweb/internal/tmpl"
)

// 类型别名。
type (
	Page       = model.Page
	Field      = model.Field
	Call       = model.Call
	Result     = model.Result
	Store      = session.Store
	DraftStore = draft.Store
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

// App 组装渲染、表单、会话、草稿与聚合。
type App struct {
	Opt      Options
	Sessions *Store
	Drafts   *DraftStore
	Layout   string
	Partials map[string]string
}

// New 建应用。
func New(opt Options, layout string, partials map[string]string) (*App, error) {
	if err := opt.validate(); err != nil {
		return nil, err
	}
	return &App{Opt: opt, Sessions: session.New(time.Duration(opt.SessionTTL) * time.Second),
		Drafts: draft.New(), Layout: layout, Partials: partials}, nil
}

// Render 渲染页面；表单错误写进 page.Errs 后一并渲染。
func (a *App) Render(page Page, slots map[string]string) (string, error) {
	if page.Errs == nil {
		page.Errs = map[string]string{}
	}
	return tmpl.Render(a.Layout, a.Partials, slots, page)
}

// Submit 校验表单，返回错误表与渲染后的页面。
// 提交路径无条件跑全量校验（单字段 + 跨字段），是最后一道闸。
func (a *App) Submit(page Page, in map[string]string, slots map[string]string) (map[string]string, string, error) {
	errs := form.Validate(page.Forms, in)
	page.Errs = errs
	html, err := tmpl.Render(a.Layout, a.Partials, slots, page)
	return errs, html, err
}

// SaveDraft 暂存用户填了一半的表单。
func (a *App) SaveDraft(key string, vals map[string]string) {
	a.Drafts.Save(key, vals)
}

// RestoreDraft 恢复草稿并强制重跑跨字段校验。
//
// server 是服务端当前持有的权威值（用户离开期间可能被改写）。合并顺序为
// 服务端值打底、草稿值覆盖，这样被引用字段取到的是最新值而不是草稿里的旧值。
//
// 恢复只重跑跨字段规则：单字段规则是只依赖自身值的纯函数，原样回填的值结论不变；
// 跨字段规则依赖其他字段，服务端改写会让旧结论翻转，必须重跑才能暴露冲突。
// 没有草稿时返回 ok=false，调用方按全新表单处理。
func (a *App) RestoreDraft(page Page, key string, server map[string]string) (map[string]string, map[string]string, bool) {
	d, exists := a.Drafts.Get(key)
	if !exists {
		return nil, nil, false
	}
	merged := map[string]string{}
	for k, v := range server {
		merged[k] = v
	}
	for k, v := range d {
		merged[k] = v
	}
	return merged, form.ValidateCross(page.Forms, merged), true
}

// DropDraft 提交成功后清掉对应草稿。
func (a *App) DropDraft(key string) {
	a.Drafts.Drop(key)
}

// Aggregate 聚合下游，返回结果与降级信息。
func (a *App) Aggregate(calls []Call) ([]Result, int, []string) {
	rs := bff.Aggregate(calls, time.Duration(a.Opt.BudgetMS)*time.Millisecond)
	ok, failed := bff.Degrade(rs)
	return rs, ok, failed
}

// Login 建会话。
func (a *App) Login(user string) string { return a.Sessions.Create(user) }
