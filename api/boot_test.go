package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"goweb/internal/boot"
)

func newBootApp(t *testing.T) *App {
	t.Helper()
	a, err := New(DefaultOptions(),
		`<!doctype html><html data-theme="{{theme}}"><head><title>{{title}}</title></head><body>{{slot:body}}{{partial:foot}}</body></html>`,
		map[string]string{"foot": "<footer>v1</footer>"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRenderWithBootStateAndButtonAgree(t *testing.T) {
	a := newBootApp(t)
	view := DefaultBootView() // blue
	page := Page{Title: "注册", Data: map[string]any{"user": view.User, "theme": view.Theme}}
	htmlOut, env, err := a.RenderWithBoot(page, map[string]string{"body": SignupBodyHTML(view)}, view)
	if err != nil {
		t.Fatal(err)
	}
	if env.V != boot.Version {
		t.Fatalf("信封版本应为 %d", boot.Version)
	}

	// 首屏按钮 class 必须是 blue 投影。
	if !strings.Contains(htmlOut, `id="cta"`) || !strings.Contains(htmlOut, `class="btn btn--blue"`) {
		t.Fatalf("首屏按钮应为 blue 投影：%s", htmlOut)
	}
	if strings.Contains(htmlOut, `class="btn btn--gray"`) {
		t.Fatal("blue 视图不应渲染 gray class")
	}
	// 内联状态标签存在且可提取、可解码。
	raw, err := boot.ExtractTag(htmlOut)
	if err != nil {
		t.Fatalf("页面缺少内联状态标签：%v", err)
	}
	dec, err := boot.Decode(raw)
	if err != nil {
		t.Fatalf("内联信封不可读：%v", err)
	}
	variant, _ := boot.GetPath(dec.Data, "ui.cta.variant")
	if variant != "blue" {
		t.Fatalf("信封 cta.variant=%v，期望 blue", variant)
	}
	// 不变量：HTML class 投影与信封值来自同一个 BootView，且经同一纯函数。
	if boot.CTAClass(variant.(string)) != "btn btn--blue" {
		t.Fatal("信封值与 class 投影不一致")
	}
	// MustShip 八个叶子都在信封里。
	for _, key := range boot.CriticalKeys() {
		if _, ok := boot.GetPath(dec.Data, key); !ok {
			t.Fatalf("必下发键 %s 缺失于内联信封", key)
		}
	}
	// 集合外的原始标志包不得进入信封。
	if _, ok := boot.GetPath(dec.Data, "flags.raw"); ok {
		t.Fatal("集合外 flags.raw 不应内联下发")
	}
	// 运行时引用已注入。
	if !strings.Contains(htmlOut, `src="`+boot.RuntimePath+`"`) {
		t.Fatal("页面应引用同源 boot.js")
	}
}

func TestRenderWithBootGrayViewConsistent(t *testing.T) {
	a := newBootApp(t)
	view := DefaultBootView()
	view.CTAVariant = "gray" // 复现事故首屏：服务端 gray
	page := Page{Title: "注册", Data: map[string]any{"user": view.User}}
	htmlOut, _, err := a.RenderWithBoot(page, map[string]string{"body": SignupBodyHTML(view)}, view)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(htmlOut, `class="btn btn--gray"`) {
		t.Fatal("gray 视图应渲染灰按钮")
	}
	dec, err := boot.Decode(boot.MustExtractTag(htmlOut))
	if err != nil {
		t.Fatal(err)
	}
	v, _ := boot.GetPath(dec.Data, "ui.cta.variant")
	if v != "gray" {
		t.Fatalf("gray 视图信封必须同为 gray，实为 %v", v)
	}
}

func TestBootFaultInjectionProducesUnreadableEnvelope(t *testing.T) {
	a := newBootApp(t)
	view := DefaultBootView()
	for _, fault := range []string{"parse", "version", "shape"} {
		htmlOut, _, err := a.RenderWithBootFault(Page{Title: "x"},
			map[string]string{"body": SignupBodyHTML(view)}, view, fault)
		if err != nil {
			t.Fatalf("%s: %v", fault, err)
		}
		raw, err := boot.ExtractTag(htmlOut)
		if err != nil {
			t.Fatalf("%s: 提取标签失败 %v", fault, err)
		}
		_, decErr := boot.Decode(raw)
		if decErr == nil {
			t.Fatalf("%s 故障信封应当不可读", fault)
		}
	}
}

func TestBootHTTPEndpoints(t *testing.T) {
	a := newBootApp(t)
	srv := NewServer(a)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 首页：200 + HTML + 内联版本化状态 + blue 按钮。
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("首页状态码 %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type 不对：%s", ct)
	}
	htmlOut := string(body)
	if !strings.Contains(htmlOut, `id="__BOOT_STATE__"`) || !strings.Contains(htmlOut, `"v":1`) {
		t.Fatal("首页缺少版本化内联状态")
	}
	if !strings.Contains(htmlOut, `class="btn btn--blue"`) {
		t.Fatal("默认首页按钮应为 blue 且与信封一致")
	}

	// ?variant=gray 让 HTML 与重取端点同步切到 gray。
	resp2, err := http.Get(ts.URL + "/?variant=gray")
	if err != nil {
		t.Fatal(err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if !strings.Contains(string(body2), `class="btn btn--gray"`) {
		t.Fatal("?variant=gray 应渲染灰按钮")
	}

	// 重取端点：合法 v1 信封，且与首页同值。
	resp3, err := http.Get(ts.URL + boot.RefetchPath)
	if err != nil {
		t.Fatal(err)
	}
	raw3, _ := io.ReadAll(resp3.Body)
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK || !strings.Contains(resp3.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("重取端点响应异常：%d %s", resp3.StatusCode, resp3.Header.Get("Content-Type"))
	}
	env3, err := boot.Decode(raw3)
	if err != nil {
		t.Fatalf("重取信封不可读：%v", err)
	}
	v, _ := boot.GetPath(env3.Data, "ui.cta.variant")
	if v != "blue" {
		t.Fatalf("重取状态应为默认 blue，实为 %v", v)
	}

	// 运行时脚本同源可达。
	resp4, err := http.Get(ts.URL + boot.RuntimePath)
	if err != nil {
		t.Fatal(err)
	}
	js, _ := io.ReadAll(resp4.Body)
	resp4.Body.Close()
	if resp4.StatusCode != http.StatusOK || !strings.Contains(resp4.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("boot.js 响应异常：%d", resp4.StatusCode)
	}
	if !strings.Contains(string(js), "SUPPORTED_VERSIONS") || !strings.Contains(string(js), boot.RefetchPath) {
		t.Fatal("boot.js 内容不对")
	}

	// 样式表同源可达，且包含变体 class→颜色投影。
	respCSS, err := http.Get(ts.URL + CSSPath)
	if err != nil {
		t.Fatal(err)
	}
	css, _ := io.ReadAll(respCSS.Body)
	respCSS.Body.Close()
	if respCSS.StatusCode != http.StatusOK || !strings.Contains(respCSS.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("app.css 响应异常：%d", respCSS.StatusCode)
	}
	if !strings.Contains(string(css), ".btn--gray") || !strings.Contains(string(css), ".btn--blue") {
		t.Fatal("app.css 缺少按钮变体颜色投影")
	}

	// 未知路径 404。
	resp5, err := http.Get(ts.URL + "/no-such-page")
	if err != nil {
		t.Fatal(err)
	}
	resp5.Body.Close()
	if resp5.StatusCode != http.StatusNotFound {
		t.Fatalf("未知路径应 404，实为 %d", resp5.StatusCode)
	}

	// 故障注入首页仍返回 200，且内联信封不可读（由 boot.js 触发重取）。
	resp6, err := http.Get(ts.URL + "/?bootfault=version")
	if err != nil {
		t.Fatal(err)
	}
	faultBody, _ := io.ReadAll(resp6.Body)
	resp6.Body.Close()
	if resp6.StatusCode != http.StatusOK {
		t.Fatalf("故障页应仍可渲染：%d", resp6.StatusCode)
	}
	rawFault, _ := boot.ExtractTag(string(faultBody))
	if _, err := boot.Decode(rawFault); err == nil {
		t.Fatal("version 故障页的内联信封应当版本不可读")
	}
}
