package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"goweb/internal/skeleton"
)

// skelTestSpec 构造一个声明顺序故意与优先级不一致的小规格，
// 用于验证输出顺序按优先级而非声明顺序。
func skelTestSpec(t *testing.T) *skeleton.Spec {
	t.Helper()
	mk := func(name, label string, prio, h int, skelHTML string) skeleton.Block {
		return skeleton.Block{
			Name: name, Label: label, Priority: prio,
			Geom:     skeleton.Geom{Real: skeleton.Box{Height: h}, Skel: skeleton.Box{Height: h}},
			Skeleton: skelHTML,
		}
	}
	spec, err := skeleton.NewSpec(
		mk("zeta", "末尾块", 10, 40, `<div class="gw-skel" style="height:40px">z</div>`),
		mk("alpha", "高优先块", 100, 60, `<div class="gw-skel" style="height:60px">a-sk</div>`),
		mk("slow", "慢块", 80, 50, `<div class="gw-skel" style="height:50px">slow-sk</div>`),
	)
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func startSkel(t *testing.T, h *SkelHandler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h.Handler())
	t.Cleanup(srv.Close)
	return srv
}

func getBody(t *testing.T, srv *httptest.Server, path string) (int, string, http.Header) {
	t.Helper()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), resp.Header
}

func TestSkelIndexPriorityOrderAndSkeleton(t *testing.T) {
	spec := skelTestSpec(t)
	src := func(name string, _ url.Values) (string, error) {
		if name == "slow" {
			time.Sleep(80 * time.Millisecond) // 超过 30ms 预算 → 降级骨架
			return "slow-content", nil
		}
		return "<p>" + name + "-content</p>", nil
	}
	h := NewSkelHandler(spec, src, 150, 30)
	srv := startSkel(t, h)

	code, body, _ := getBody(t, srv, "/")
	if code != 200 {
		t.Fatalf("首页状态码 %d", code)
	}
	pos := func(marker string) int { return strings.Index(body, marker) }
	if !(pos(`data-block="alpha"`) < pos(`data-block="slow"`) &&
		pos(`data-block="slow"`) < pos(`data-block="zeta"`)) {
		t.Fatalf("区块顺序应按优先级 alpha>slow>zeta：\n%s", body)
	}
	if !strings.Contains(body, "alpha-content") || !strings.Contains(body, "zeta-content") {
		t.Fatal("高/低优先且即时返回的区块应直出真实内容")
	}
	if !strings.Contains(body, `data-block="slow"`) || !strings.Contains(body, `data-state="loading"`) {
		t.Fatal("超时区块应标记 loading")
	}
	if !strings.Contains(body, `min-height:50px`) || !strings.Contains(body, "slow-sk") {
		t.Fatal("慢区块应直出与真实同盒的骨架（含预留高度与骨架片段）")
	}
	if !strings.Contains(body, `window.__SKEL_CFG__={"delayMS":150,"mode":"ssr"}`) {
		t.Fatal("应注入 delay=150 的客户端配置")
	}
	if !strings.Contains(body, `src="/static/firstscreen.js"`) {
		t.Fatal("应引用运行时脚本")
	}
}

func TestSkelIndexEmptyAndErrorStates(t *testing.T) {
	spec, err := skeleton.NewSpec(
		skeleton.Block{Name: "emptyb", Label: "空块", Priority: 50,
			Geom: skeleton.Geom{Real: skeleton.Box{Height: 160}, Skel: skeleton.Box{Height: 160}}},
		skeleton.Block{Name: "errb", Label: "错块", Priority: 40,
			Geom: skeleton.Geom{Real: skeleton.Box{Height: 120}, Skel: skeleton.Box{Height: 120}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	src := func(name string, _ url.Values) (string, error) {
		switch name {
		case "emptyb":
			return skeleton.EmptyStateHTML(name, skeleton.EmptySpec{Title: "没有内容", ActionLabel: "刷新"}), nil
		case "errb":
			return "", errDemoDownstream
		default:
			return "<p>ok</p>", nil
		}
	}
	h := NewSkelHandler(spec, src, 150, 500)
	srv := startSkel(t, h)
	_, body, _ := getBody(t, srv, "/")
	if !strings.Contains(body, `class="gw-empty"`) || !strings.Contains(body, "没有内容") {
		t.Fatal("空数据区块应渲染空状态提示")
	}
	if !strings.Contains(body, `role="alert"`) || !strings.Contains(body, `data-error-kind="downstream"`) ||
		!strings.Contains(body, `data-retry-block="errb"`) {
		t.Fatal("出错区块应渲染带错误类型与重试的兜底")
	}
}

var errDemoDownstream = &demoErr{msg: "downstream boom"}

type demoErr struct{ msg string }

func (e *demoErr) Error() string { return e.msg }

func TestSkelFragmentEndpoint(t *testing.T) {
	spec := skelTestSpec(t)
	src := func(name string, q url.Values) (string, error) {
		if q.Get("fail") == "1" {
			return "", errDemoDownstream
		}
		return "<b>frag-" + name + "</b>", nil
	}
	h := NewSkelHandler(spec, src, 150, 300)
	srv := startSkel(t, h)

	code, body, hdr := getBody(t, srv, "/blocks/alpha")
	if code != 200 || !strings.Contains(body, "frag-alpha") {
		t.Fatalf("片段应 200 返回内容：code=%d body=%s", code, body)
	}
	if ct := hdr.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("片段 Content-Type 不对：%s", ct)
	}

	code, body, _ = getBody(t, srv, "/blocks/alpha?fail=1")
	if code != 200 || !strings.Contains(body, `role="alert"`) || !strings.Contains(body, `data-retry-block="alpha"`) {
		t.Fatalf("片段失败应返回 200 错误兜底以便原地替换：code=%d body=%s", code, body)
	}

	if code, _, _ := getBody(t, srv, "/blocks/does-not-exist"); code != http.StatusNotFound {
		t.Fatalf("未知区块应 404，实为 %d", code)
	}
	if code, _, _ := getBody(t, srv, "/nope"); code != http.StatusNotFound {
		t.Fatalf("未知路径应 404，实为 %d", code)
	}
}

func TestSkelJSAsset(t *testing.T) {
	spec := skelTestSpec(t)
	h := NewSkelHandler(spec, func(string, url.Values) (string, error) { return "x", nil }, 150, 300)
	srv := startSkel(t, h)
	code, body, hdr := getBody(t, srv, "/static/firstscreen.js")
	if code != 200 {
		t.Fatalf("JS 应 200：%d", code)
	}
	if ct := hdr.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("JS Content-Type 不对：%s", ct)
	}
	if !strings.Contains(body, "shouldShowSkeleton") || !strings.Contains(body, "orderHosts") {
		t.Fatal("分发的运行时缺少关键决策函数")
	}
}

func TestSkelCSRModeGateTemplate(t *testing.T) {
	spec := skelTestSpec(t)
	src := func(name string, _ url.Values) (string, error) {
		if name == "slow" {
			time.Sleep(60 * time.Millisecond)
		}
		return "x", nil
	}
	h := NewSkelHandler(spec, src, 200, 20)
	srv := startSkel(t, h)
	_, body, _ := getBody(t, srv, "/?mode=csr")
	if !strings.Contains(body, `<template data-skel-template>`) {
		t.Fatal("CSR 模式应把骨架放进 template 由 JS 门控注入")
	}
	if !strings.Contains(body, `"delayMS":200,"mode":"csr"`) {
		t.Fatal("CSR 配置应注入 delay=200/mode=csr")
	}
}
