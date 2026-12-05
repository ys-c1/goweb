// Package api 是 goweb 的对外入口。
package api

import (
	"fmt"
	"time"

	"goweb/internal/bff"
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
	FormError  = form.Error
	FormBatch  = form.Batch
	FormPlan   = form.Plan
	FormReport = form.Report
)

// Options 是所有可调参数的唯一入口。
type Options struct {
	SessionTTL int // 会话存活秒数，默认 1800
	BudgetMS   int // 聚合预算毫秒，默认 300

	// ErrorBatchSize 是一次表单提交返回的错误分片大小 B（每轮最多标红的错误数）。
	// 0 表示自动：按 ErrorMaxRounds 与 ErrorBudgetBytes 规划出的可行区间取下界；
	// 1 等价旧的遇错即返（E 个错误需要 E 次提交）；>=错误总数等价一次全收集全返。
	ErrorBatchSize   int
	ErrorMaxRounds   int // 提交次数目标 K（报错轮数上界），默认 2
	ErrorBudgetBytes int // 单个错误响应体预算 W（字节），默认 1024
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{
		SessionTTL:       1800,
		BudgetMS:         300,
		ErrorMaxRounds:   2,
		ErrorBudgetBytes: 1024,
	}
}

func (o Options) validate() error {
	if o.SessionTTL <= 0 || o.BudgetMS <= 0 {
		return fmt.Errorf("%w: SessionTTL=%d BudgetMS=%d", model.ErrBadOption, o.SessionTTL, o.BudgetMS)
	}
	if o.ErrorBatchSize < 0 {
		return fmt.Errorf("%w: ErrorBatchSize=%d 不能为负", model.ErrBadOption, o.ErrorBatchSize)
	}
	return nil
}

// normalize 给分片约束补默认值（零值表示未声明）。
func (o *Options) normalize() {
	if o.ErrorMaxRounds <= 0 {
		o.ErrorMaxRounds = 2
	}
	if o.ErrorBudgetBytes <= 0 {
		o.ErrorBudgetBytes = 1024
	}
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
	opt.normalize()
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
// 保持旧契约：错误表是 字段名 -> 该字段首条错误（跨字段全部收集，
// 但每字段至多一条）。需要同一次校验的全部结构化错误与分片，用 SubmitBatched。
func (a *App) Submit(page Page, in map[string]string, slots map[string]string) (map[string]string, string, error) {
	errs := form.Validate(page.Forms, in)
	page.Errs = errs
	html, err := tmpl.Render(a.Layout, a.Partials, slots, page)
	return errs, html, err
}

// SubmitBatched 是分片错误返回入口：
//  1. 校验层先用 ValidateAll 一次收集同一次校验里的全部错误（改返回结构，
//     而不是靠前端文案补救）；
//  2. 按批大小 B 交付一个分片：B 取 Opt.ErrorBatchSize（>0 显式指定，
//     1 即旧的遇错即返），为 0 时由 form.PlanBatch 依据提交次数目标
//     K=Opt.ErrorMaxRounds 与响应体预算 W=Opt.ErrorBudgetBytes 划出
//     可行区间并取下界作为推荐批；
//  3. 渲染页面只把本片错误写入 page.Errs，前端一次只标红这一片。
//
// 返回结构化报告（含全量错误、本片、区间规划与真实字节数）、
// 本片的 字段名->消息 表、渲染后的 HTML 与渲染错误。
func (a *App) SubmitBatched(page Page, in map[string]string, slots map[string]string) (form.Report, map[string]string, string, error) {
	all := form.ValidateAll(page.Forms, in)
	plan := form.PlanBatch(form.PlanConfig{
		TotalErrors: len(all),
		MaxRounds:   a.Opt.ErrorMaxRounds,
		BudgetBytes: a.Opt.ErrorBudgetBytes,
		Errors:      all,
	})

	batchSize := a.Opt.ErrorBatchSize
	if batchSize <= 0 {
		batchSize = plan.Preferred // 可行时 = ceil(E/K)：满足提交目标的最小批
	}
	if batchSize <= 0 {
		batchSize = len(all) // 无错误时为 0；极端空区间且未显式指定时兜底全量
	}
	batch := form.FirstBatch(all, batchSize)

	errs := map[string]string{}
	for _, e := range batch.Errors {
		if _, ok := errs[e.Field]; !ok {
			errs[e.Field] = e.Message
		}
	}
	page.Errs = errs
	html, err := tmpl.Render(a.Layout, a.Partials, slots, page)

	report := form.Report{
		Total:     len(all),
		BatchSize: batchSize,
		BodyBytes: batch.JSONBytes(),
		Batch:     batch,
		Plan:      plan,
		Errors:    all,
	}
	return report, errs, html, err
}

// Aggregate 聚合下游，返回结果与降级信息。
func (a *App) Aggregate(calls []Call) ([]Result, int, []string) {
	rs := bff.Aggregate(calls, time.Duration(a.Opt.BudgetMS)*time.Millisecond)
	ok, failed := bff.Degrade(rs)
	return rs, ok, failed
}

// Login 建会话。
func (a *App) Login(user string) string { return a.Sessions.Create(user) }
