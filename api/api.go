// Package api 是 goweb 的对外入口。
package api

import (
	"fmt"
	"time"

	"goweb/internal/bff"
	"goweb/internal/boundary"
	"goweb/internal/form"
	"goweb/internal/model"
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
	Block  = boundary.Block
	Report = boundary.Report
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

// RenderBlocks 是首屏按区块隔离的渲染入口。每个区块在独立错误边界内渲染：
// 某区块返回 error 或 panic 只降级该区块为可见兜底（带错误类型与重试），
// 其余区块与整页骨架照常输出，因此区块失败不会再放大成整页 500 白屏。
// 仅当布局本身无法渲染（页面骨架失败）时才返回 error，由上层决定整页降级页。
func (a *App) RenderBlocks(page Page, blocks []Block) (htmlOut string, reports []Report, err error) {
	if page.Errs == nil {
		page.Errs = map[string]string{}
	}
	slots, reports := boundary.RenderBlocks(blocks)
	htmlOut, err = tmpl.Render(a.Layout, a.Partials, slots, page)
	return htmlOut, reports, err
}

// BlocksFromResults 把 BFF 聚合结果转成可隔离渲染的区块。
// 失败路（含超时）不再让整页失败，而是带着错误类型进入边界兜底；
// render 把成功结果渲染成区块 HTML，title 用于兜底标题。
func (a *App) BlocksFromResults(rs []Result, titleOf func(Result) string, render func(Result) (string, error)) []Block {
	blocks := make([]Block, 0, len(rs))
	for _, r := range rs {
		r := r
		blocks = append(blocks, Block{
			Name:  r.Name,
			Title: titleOf(r),
			Render: func() (string, error) {
				if r.Err != nil {
					return "", r.Err // 边界据此分类并兜底，错误类型不再被吞
				}
				return render(r)
			},
		})
	}
	return blocks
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
