// Package api 是 goweb 的对外入口。
package api

import (
	"fmt"
	"time"

	"goweb/internal/bff"
	"goweb/internal/form"
	"goweb/internal/model"
	"goweb/internal/session"
	"goweb/internal/slot"
	"goweb/internal/tmpl"
)

// 类型别名。
type (
	Page        = model.Page
	Field       = model.Field
	Call        = model.Call
	Result      = model.Result
	Store       = session.Store
	Slot        = slot.Slot
	SlotSpec    = slot.Spec
	SlotWarning = slot.Warning
	SlotReport  = slot.Report
	SlotStats   = slot.Stats
)

// ErrSlotMissing 是必填插槽缺省的哨兵错误，透传自 model，便于调用方 errors.Is 判定。
var ErrSlotMissing = model.ErrSlotMissing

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
	// SlotSpec 是首屏 IA 的插槽契约（必填/选填声明）；为 nil 时 Render/Submit
	// 保持旧的宽松行为（缺插槽渲染空白、不报错），便于未声明契约的场景与旧测试。
	SlotSpec *SlotSpec
}

// New 建应用（不带插槽契约：插槽缺省仍静默渲染空白，行为与基线一致）。
func New(opt Options, layout string, partials map[string]string) (*App, error) {
	if err := opt.validate(); err != nil {
		return nil, err
	}
	return &App{Opt: opt, Sessions: session.New(time.Duration(opt.SessionTTL) * time.Second),
		Layout: layout, Partials: partials}, nil
}

// NewSlotSpec 把首屏信息架构的区块逐个声明成插槽契约，必填与选填分开。
func NewSlotSpec(decls ...Slot) (*SlotSpec, error) { return slot.New(decls...) }

// NewWithSlots 建带插槽契约的应用。
// 构造期即把声明与布局里实际的 {{slot:name}} 占位双向核对：
// 声明了区块但模板没写占位、或布局有占位但没声明，都会返回带区块名的错误，
// 把“设计说少一块、开发说模板没写”的比对提前到启动期。
func NewWithSlots(opt Options, layout string, partials map[string]string, spec *SlotSpec) (*App, error) {
	if err := opt.validate(); err != nil {
		return nil, err
	}
	if spec == nil {
		return nil, fmt.Errorf("%w: 插槽契约不能为空；不需要契约请用 New", model.ErrBadOption)
	}
	if err := spec.BindLayout(tmpl.SlotNames(layout)); err != nil {
		return nil, err
	}
	return &App{Opt: opt, Sessions: session.New(time.Duration(opt.SessionTTL) * time.Second),
		Layout: layout, Partials: partials, SlotSpec: spec}, nil
}

// CheckSlots 按插槽契约核对一次供给，返回完整报告（状态分类、带区块名的告警、
// 必填/选填缺省名单、缺省统计入口）。未挂契约时返回空报告。
func (a *App) CheckSlots(slots map[string]string) SlotReport {
	if a.SlotSpec == nil {
		return SlotReport{}
	}
	return a.SlotSpec.Audit(slots)
}

// Render 渲染页面；表单错误写进 page.Errs 后一并渲染。
// 注意：这是底层宽松入口，不做必填校验；要让必填插槽缺失报错、选填缺省带名告警，
// 用 RenderChecked（或用 NewWithSlots 建契约应用后调用它）。
func (a *App) Render(page Page, slots map[string]string) (string, error) {
	if page.Errs == nil {
		page.Errs = map[string]string{}
	}
	return tmpl.Render(a.Layout, a.Partials, slots, page)
}

// RenderChecked 按插槽契约渲染页面，返回 HTML 与缺省告警。
//
//   - 存在必填插槽缺省（未提供或空白）：不产出 HTML，返回聚合错误
//     （errors.Is(err, ErrSlotMissing) 为 true），错误带全部缺失区块名；
//   - 只有选填插槽缺省：照常渲染（缺口为空白，属预期），warnings 逐条带区块名；
//   - 全部满足：warnings 可能仍含未声明供给的漂移告警。
func (a *App) RenderChecked(page Page, slots map[string]string) (string, []SlotWarning, error) {
	if page.Errs == nil {
		page.Errs = map[string]string{}
	}
	if a.SlotSpec == nil {
		html, err := tmpl.Render(a.Layout, a.Partials, slots, page)
		return html, nil, err
	}
	report := a.SlotSpec.Audit(slots)
	if report.HasRequiredMissing() {
		return "", report.Warnings, slot.NewMissingRequiredError(report.MissingRequired)
	}
	html, err := tmpl.Render(a.Layout, a.Partials, slots, page)
	return html, report.Warnings, err
}

// Submit 校验表单，返回错误表与渲染后的页面（宽松渲染，不做插槽契约校验）。
func (a *App) Submit(page Page, in map[string]string, slots map[string]string) (map[string]string, string, error) {
	errs := form.Validate(page.Forms, in)
	page.Errs = errs
	html, err := tmpl.Render(a.Layout, a.Partials, slots, page)
	return errs, html, err
}

// SubmitChecked 先做表单全量校验，再按插槽契约渲染；返回表单错误表、HTML、
// 插槽缺省告警与契约错误（必填插槽缺失时 html 为空）。
func (a *App) SubmitChecked(page Page, in map[string]string, slots map[string]string) (map[string]string, string, []SlotWarning, error) {
	errs := form.Validate(page.Forms, in)
	page.Errs = errs
	html, warnings, err := a.RenderChecked(page, slots)
	return errs, html, warnings, err
}

// Aggregate 聚合下游，返回结果与降级信息。
func (a *App) Aggregate(calls []Call) ([]Result, int, []string) {
	rs := bff.Aggregate(calls, time.Duration(a.Opt.BudgetMS)*time.Millisecond)
	ok, failed := bff.Degrade(rs)
	return rs, ok, failed
}

// Login 建会话。
func (a *App) Login(user string) string { return a.Sessions.Create(user) }
