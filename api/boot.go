package api

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"

	"goweb/internal/boot"
)

// BootView 是一次首屏渲染时服务端掌握的权威关键状态投影。
// 同一个视图同时驱动两处产物，保证“首屏 DOM/CSS”与“内联信封”同源：
//   - SignupBodyHTML / CTAButtonHTML 生成服务端 HTML 绑定节点；
//   - BootView.Data 生成信封 data（键路径与 boot.Catalog 的 MustShip 叶子一致）。
type BootView struct {
	Path          string
	Params        map[string]string
	Authenticated bool
	User          string
	Theme         string
	// CTAVariant 只取 "gray" | "blue"；空值按 gray 安全降级。
	CTAVariant string
	FormValues map[string]string
	FormErrs   map[string]string
}

// DefaultBootView 返回修复后演示用的权威视图：服务端已解析为蓝色主按钮，
// HTML class 与内联信封都是 blue，水合零差异。
func DefaultBootView() BootView {
	return BootView{
		Path:          "/signup",
		Params:        map[string]string{},
		Authenticated: true,
		User:          "ann",
		Theme:         "light",
		CTAVariant:    "blue",
		FormValues:    map[string]string{"email": "ann@example.com"},
		FormErrs:      map[string]string{},
	}
}

// Data 投影为信封状态树，路径严格对应 boot.Catalog 中的 MustShip 键。
func (v BootView) Data() map[string]any {
	params := map[string]any{}
	for k, val := range v.Params {
		params[k] = val
	}
	values := map[string]any{}
	for k, val := range v.FormValues {
		values[k] = val
	}
	errs := map[string]any{}
	for k, val := range v.FormErrs {
		errs[k] = val
	}
	theme := v.Theme
	if strings.TrimSpace(theme) == "" {
		theme = "light"
	}
	variant := v.CTAVariant
	if variant != "blue" {
		variant = "gray"
	}
	user := v.User
	if user == "" {
		user = "匿名"
	}
	return map[string]any{
		"route":   map[string]any{"path": v.Path, "params": params},
		"session": map[string]any{"authenticated": v.Authenticated, "user": user},
		"ui":      map[string]any{"theme": theme, "cta": map[string]any{"variant": variant}},
		"form":    map[string]any{"signup": map[string]any{"values": values, "errors": errs}},
	}
}

// CTAButtonHTML 生成事故按钮的服务端标记：class 由 boot.CTAClass 纯投影，
// 并带上 boot.js 的 class 绑定约定，水合时按信封同值幂等收敛。
func CTAButtonHTML(v BootView) string {
	cls := boot.CTAClass(v.CTAVariant)
	label := "立即注册"
	if !v.Authenticated {
		label = "登录后注册"
	}
	bindMap, _ := json.Marshal(boot.CTABindMap())
	return fmt.Sprintf(
		`<button id="cta" type="submit" class="%s" data-bind="ui.cta.variant" `+
			`data-bind-mode="class" data-bind-map='%s'>%s</button>`,
		cls, string(bindMap), html.EscapeString(label),
	)
}

// SignupBodyHTML 构造演示首屏 body 插槽：导航、会话用户、主题锚点、
// 注册表单（回填/错误）、CTA 按钮，以及集合外的异步订单区域。
func SignupBodyHTML(v BootView) string {
	var b strings.Builder
	b.WriteString(`<main class="page">`)
	fmt.Fprintf(&b,
		`<nav class="nav"><a data-route="/signup" href="%s" aria-current="page">注册</a></nav>`,
		html.EscapeString(v.Path))

	if v.Authenticated {
		fmt.Fprintf(&b, `<span class="user" data-bind="session.user">%s</span>`,
			html.EscapeString(v.User))
	} else {
		b.WriteString(`<span class="user" data-bind="session.user"></span>`)
	}

	b.WriteString(`<form data-form="signup" method="post" action="/signup" novalidate>`)
	fmt.Fprintf(&b,
		`<label class="field">邮箱<input name="email" type="email" autocomplete="email" value="%s"></label>`,
		html.EscapeString(v.FormValues["email"]))
	if msg := v.FormErrs["email"]; msg != "" {
		fmt.Fprintf(&b, `<p class="field-error" data-bind="form.signup.errors.email">%s</p>`,
			html.EscapeString(msg))
	} else {
		b.WriteString(`<p class="field-error" data-bind="form.signup.errors.email" hidden></p>`)
	}
	b.WriteString(CTAButtonHTML(v))
	b.WriteString(`</form>`)

	// 集合外状态对应的异步区域：首屏只放加载态，水合后由 BFF 聚合填充。
	b.WriteString(`<section id="orders" class="orders" aria-label="订单"><p class="loading">订单加载中…</p></section>`)
	b.WriteString(`</main>`)
	return b.String()
}

// RenderWithBoot 渲染页面并把版本化首屏状态信封 + 水合运行时注入最终 HTML。
func (a *App) RenderWithBoot(page Page, slots map[string]string, view BootView) (string, *boot.Envelope, error) {
	return a.RenderWithBootFault(page, slots, view, "")
}

// RenderWithBootFault 同 RenderWithBoot，但可注入故意读不懂的内联故障，
// 用于演示/测试“版本或结构不可读 -> 客户端重取一次”的降级链路。
// fault 取值："" 正常；"parse" JSON 损坏；"version" 未知新版本；"shape" 缺 data。
func (a *App) RenderWithBootFault(page Page, slots map[string]string, view BootView, fault string) (string, *boot.Envelope, error) {
	if page.Errs == nil {
		page.Errs = map[string]string{}
	}
	if page.Data == nil {
		page.Data = map[string]any{}
	}
	if _, ok := page.Data["user"]; !ok && view.User != "" {
		page.Data["user"] = view.User
	}
	if _, ok := page.Data["theme"]; !ok {
		page.Data["theme"] = view.Theme
	}

	rendered, err := a.Render(page, slots)
	if err != nil {
		return "", nil, err
	}

	env := boot.NewEnvelope(view.Data())
	var tag string
	switch fault {
	case "parse":
		tag = `<script id="` + boot.TagID + `" type="application/json">{损坏的JSON</script>`
	case "version":
		raw, _ := json.Marshal(map[string]any{
			"v":      99,
			"schema": "goweb.boot/v2",
			"data":   view.Data(),
		})
		tag = `<script id="` + boot.TagID + `" type="application/json">` + string(raw) + `</script>`
	case "shape":
		tag = `<script id="` + boot.TagID + `" type="application/json">{"v":1,"schema":"` + boot.Schema + `"}</script>`
	default:
		tag, err = boot.ScriptTag(env)
		if err != nil {
			return "", nil, err
		}
	}

	htmlOut := boot.InjectBeforeBody(rendered, tag, boot.RuntimeScriptTag())
	return htmlOut, env, nil
}
