// Package boundary 做首屏区块级错误隔离。
//
// 一个区块渲染失败（返回 error 或 panic）只让该区块降级为可见的兜底片段，
// 不再沿调用栈冒泡成整页 500 白屏；其余区块照常渲染。兜底片段必须带错误
// 类型与重试入口，不能整块静默消失。页面骨架（布局/会话/守卫）不在隔离
// 范围内，骨架失败仍是整页失败。
package boundary

import (
	"errors"
	"fmt"
	"html"
	"strings"

	"goweb/internal/model"
)

// 错误类型：机器可读的稳定取值，用于监控埋点与重试策略。
const (
	TypeTimeout    = "timeout"    // 聚合预算/下游超时，可重试
	TypeDownstream = "downstream" // 下游依赖报错，通常可重试
	TypeNotFound   = "not_found"  // 资源/会话不存在，重试无用
	TypeBadRequest = "bad_request"
	TypeInternal   = "internal" // 未分类错误或 panic
)

// 错误类型的中文提示，直接展示给用户。
var labels = map[string]string{
	TypeTimeout:    "加载超时",
	TypeDownstream: "服务暂时不可用",
	TypeNotFound:   "内容不存在",
	TypeBadRequest: "请求参数有误",
	TypeInternal:   "模块开小差了",
}

// Label 返回错误类型的用户可见文案。
func Label(kind string) string {
	if s, ok := labels[kind]; ok {
		return s
	}
	return labels[TypeInternal]
}

// Retryable 报告该错误类型是否值得让用户重试。
func Retryable(kind string) bool {
	switch kind {
	case TypeTimeout, TypeDownstream, TypeInternal:
		return true
	default:
		return false
	}
}

// ErrPanic 表示区块渲染函数发生 panic，被错误边界恢复后归为内部错误。
var ErrPanic = errors.New("区块渲染异常")

// Classify 把 error 归到一个稳定的错误类型。
func Classify(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrPanic):
		return TypeInternal
	case errors.Is(err, model.ErrBudget):
		return TypeTimeout
	case errors.Is(err, model.ErrNoSession):
		return TypeNotFound
	case errors.Is(err, model.ErrBadOption):
		return TypeBadRequest
	default:
		return TypeDownstream
	}
}

// Block 是一个可独立隔离渲染的首屏区块。
type Block struct {
	Name   string                 // 区块标识，对应插槽名
	Title  string                 // 区块中文名，用于兜底标题
	Render func() (string, error) // 区块渲染函数，panic 也会被捕获
}

// Report 是一个区块的渲染结果，供监控与降级统计使用。
type Report struct {
	Name     string
	OK       bool
	Kind     string // 失败时的错误类型，成功为空
	Err      error
	Retry    bool
	Fallback bool // 是否走了兜底
}

// RenderBlock 渲染单个区块，error/panic 都被边界兜住，永不向上抛。
// 返回最终要插进页面的 HTML（成功为正常内容，失败为可见兜底片段）与报告。
func RenderBlock(b Block) (htmlOut string, r Report) {
	r.Name = b.Name
	if b.Render == nil {
		return fail(b, model.ErrBadOption, &r)
	}
	defer func() {
		if rec := recover(); rec != nil {
			htmlOut, r = fail(b, fmt.Errorf("%w: %v", ErrPanic, rec), &r)
		}
	}()
	out, err := b.Render()
	if err != nil {
		return fail(b, err, &r)
	}
	r.OK = true
	return out, r
}

// fail 统一生成兜底片段与失败报告：可见、带错误类型、可重试。
func fail(b Block, err error, r *Report) (string, Report) {
	kind := Classify(err)
	r.OK = false
	r.Kind = kind
	r.Err = err
	r.Retry = Retryable(kind)
	r.Fallback = true
	return Fallback(b.Name, b.Title, kind), *r
}

// Fallback 生成兜底片段。错误类型同时以可见文案和 data 属性暴露：
// 用户看得到提示与重试按钮，监控能按 data-error-kind 聚合错误类型。
func Fallback(name, title, kind string) string {
	label := Label(kind)
	retry := Retryable(kind)
	title = strings.TrimSpace(title)
	if title == "" {
		title = "该模块"
	}
	var b strings.Builder
	b.WriteString(`<section class="boundary-fallback" data-block="`)
	b.WriteString(html.EscapeString(name))
	b.WriteString(`" data-error-kind="`)
	b.WriteString(html.EscapeString(kind))
	b.WriteString(`" role="alert">`)
	b.WriteString(`<p class="boundary-msg">`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(html.EscapeString(label))
	b.WriteString(`<span class="boundary-kind">（错误类型：`)
	b.WriteString(html.EscapeString(kind))
	b.WriteString(`）</span></p>`)
	if retry {
		b.WriteString(`<button type="button" class="boundary-retry" data-retry-block="`)
		b.WriteString(html.EscapeString(name))
		b.WriteString(`">重试</button>`)
	}
	b.WriteString(`</section>`)
	return b.String()
}

// RenderBlocks 依次在各自边界内渲染全部区块，返回 插槽名->HTML 与逐区块报告。
// 只要入参合法就不会返回 error：单个区块失败被隔离，整页仍可组装输出。
func RenderBlocks(blocks []Block) (map[string]string, []Report) {
	slots := make(map[string]string, len(blocks))
	reports := make([]Report, 0, len(blocks))
	for _, b := range blocks {
		out, rep := RenderBlock(b)
		slots[b.Name] = out
		reports = append(reports, rep)
	}
	return slots, reports
}

// Degraded 返回走了兜底的区块报告。
func Degraded(reports []Report) []Report {
	var out []Report
	for _, r := range reports {
		if r.Fallback {
			out = append(out, r)
		}
	}
	return out
}
