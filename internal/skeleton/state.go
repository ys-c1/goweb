package skeleton

import (
	"html"
	"strings"
)

// ViewState 是一个首屏区块在某次渲染时的四态。
type ViewState int

const (
	// StateLoading 数据未就绪：渲染与真实内容同盒的骨架屏。
	StateLoading ViewState = iota
	// StateReady 数据就绪：渲染真实内容。
	StateReady
	// StateEmpty 数据就绪但结果为空：渲染空状态提示（不是骨架，也不是错误）。
	StateEmpty
	// StateError 加载失败/超时不可恢复：渲染带错误类型与重试入口的兜底片段。
	StateError
)

// String 返回状态的中文说法，用于日志、埋点与报告。
func (s ViewState) String() string {
	switch s {
	case StateLoading:
		return "加载中"
	case StateReady:
		return "已就绪"
	case StateEmpty:
		return "空内容"
	case StateError:
		return "加载失败"
	default:
		return "未知"
	}
}

// dataState 是写进 data-state 属性的稳定机器取值。
func (s ViewState) dataState() string {
	switch s {
	case StateLoading:
		return "loading"
	case StateReady:
		return "ready"
	case StateEmpty:
		return "empty"
	case StateError:
		return "error"
	default:
		return "unknown"
	}
}

// EmptySpec 描述一个空状态：图标（内置线性图标）、标题、说明与一个主动作。
// 空状态必须告诉用户“这里暂时没有内容”以及可以做什么，
// 避免把“空”误读成“页面坏了”。
type EmptySpec struct {
	// Icon 是图标键："inbox"（默认）或 "search"。未知值回退 inbox。
	Icon string
	// Title 是空状态标题，如“暂无进行中的活动”。
	Title string
	// Hint 是补充说明，可为空。
	Hint string
	// ActionLabel 是主动作按钮文案，如“去看看推荐”；为空则不渲染动作。
	ActionLabel string
	// ActionURL 是主动作链接；为空时渲染成 button（由前端绑定行为）。
	ActionURL string
	// ActionData 是无链接时按钮的 data-action 取值。
	ActionData string
}

// EmptyStateHTML 渲染空状态片段。所有动态文本都经 html.EscapeString。
func EmptyStateHTML(name string, e EmptySpec) string {
	title := strings.TrimSpace(e.Title)
	if title == "" {
		title = "暂无内容"
	}
	var b strings.Builder
	b.WriteString(`<section class="gw-empty" data-block="`)
	b.WriteString(html.EscapeString(name))
	b.WriteString(`" data-state="empty" role="status">`)
	b.WriteString(emptyIcon(e.Icon))
	b.WriteString(`<div class="gw-empty__body">`)
	b.WriteString(`<p class="gw-empty__title">`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</p>`)
	if hint := strings.TrimSpace(e.Hint); hint != "" {
		b.WriteString(`<p class="gw-empty__hint">`)
		b.WriteString(html.EscapeString(hint))
		b.WriteString(`</p>`)
	}
	if label := strings.TrimSpace(e.ActionLabel); label != "" {
		if url := strings.TrimSpace(e.ActionURL); url != "" {
			b.WriteString(`<a class="gw-btn gw-btn--primary gw-empty__action" href="`)
			b.WriteString(html.EscapeString(url))
			b.WriteString(`">`)
			b.WriteString(html.EscapeString(label))
			b.WriteString(`</a>`)
		} else {
			action := e.ActionData
			if action == "" {
				action = "empty-action"
			}
			b.WriteString(`<button type="button" class="gw-btn gw-btn--primary gw-empty__action" data-action="`)
			b.WriteString(html.EscapeString(action))
			b.WriteString(`" data-block="`)
			b.WriteString(html.EscapeString(name))
			b.WriteString(`">`)
			b.WriteString(html.EscapeString(label))
			b.WriteString(`</button>`)
		}
	}
	b.WriteString(`</div></section>`)
	return b.String()
}

// emptyIcon 返回内置的轻量内联 SVG（currentColor 跟随文字色）。
func emptyIcon(kind string) string {
	switch kind {
	case "search":
		return `<svg class="gw-empty__icon" viewBox="0 0 48 48" width="56" height="56" aria-hidden="true" focusable="false">` +
			`<circle cx="21" cy="21" r="13" fill="none" stroke="currentColor" stroke-width="3"/>` +
			`<path d="M31 31l10 10" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round"/></svg>`
	default: // inbox
		return `<svg class="gw-empty__icon" viewBox="0 0 48 48" width="56" height="56" aria-hidden="true" focusable="false">` +
			`<path d="M6 26l6-14h24l6 14v12a4 4 0 0 1-4 4H10a4 4 0 0 1-4-4V26z" fill="none" stroke="currentColor" stroke-width="3" stroke-linejoin="round"/>` +
			`<path d="M6 26h10l3 6h10l3-6h10" fill="none" stroke="currentColor" stroke-width="3" stroke-linejoin="round"/></svg>`
	}
}

// ErrorKind 是区块错误的稳定机器类型（与监控/重试策略对应）。
const (
	ErrorTimeout    = "timeout"
	ErrorDownstream = "downstream"
	ErrorNotFound   = "not_found"
	ErrorInternal   = "internal"
)

// ErrorLabel 返回错误类型的用户可见文案。
func ErrorLabel(kind string) string {
	switch kind {
	case ErrorTimeout:
		return "加载超时，请稍后重试"
	case ErrorNotFound:
		return "内容不存在或已下架"
	case ErrorInternal:
		return "模块开小差了，请稍后重试"
	case ErrorDownstream:
		fallthrough
	default:
		return "服务暂时不可用，请稍后重试"
	}
}

// ErrorRetryable 报告该错误类型是否给出重试入口。
func ErrorRetryable(kind string) bool {
	return kind != ErrorNotFound
}

// ErrorStateHTML 渲染区块级错误兜底：可见提示 + 错误类型 data 属性 + 重试按钮。
// 重试按钮带 data-retry-block，由 firstscreen.js 绑定重新拉取片段。
func ErrorStateHTML(name, title, kind string) string {
	if strings.TrimSpace(kind) == "" {
		kind = ErrorDownstream
	}
	if strings.TrimSpace(title) == "" {
		title = "该区块"
	}
	var b strings.Builder
	b.WriteString(`<section class="gw-error" data-block="`)
	b.WriteString(html.EscapeString(name))
	b.WriteString(`" data-state="error" data-error-kind="`)
	b.WriteString(html.EscapeString(kind))
	b.WriteString(`" role="alert">`)
	b.WriteString(`<p class="gw-error__msg"><strong>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</strong> `)
	b.WriteString(html.EscapeString(ErrorLabel(kind)))
	b.WriteString(`</p>`)
	if ErrorRetryable(kind) {
		b.WriteString(`<button type="button" class="gw-btn gw-btn--ghost gw-error__retry" data-retry-block="`)
		b.WriteString(html.EscapeString(name))
		b.WriteString(`">重试</button>`)
	}
	b.WriteString(`</section>`)
	return b.String()
}

// FragmentStatusHeader 是片段端点返回状态时用的响应头取值。
func FragmentStatusHeader(s ViewState) string {
	return "gw-block-state=" + s.dataState()
}
