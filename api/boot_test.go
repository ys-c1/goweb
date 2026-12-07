package api

import (
	"strings"
	"testing"

	"goweb/internal/ssr"
)

func demoState() State {
	return State{
		"route.path":            "/signup",
		"route.params":          "",
		"session.authenticated": "true",
		"session.user":          "ann",
		"ui.theme":              "light",
		"ui.cta.variant":        "blue",
		"form.signup.values":    "",
		"form.signup.errors":    "",
	}
}

// 同一页面按不同能力位渲染：老端拿到 v1 扁平带 __v，新端拿到 v2 信封带 v。
func TestRenderPerClientShape(t *testing.T) {
	a := newApp(t)
	page := Page{Title: "注册", Data: map[string]any{"n": 1}}

	legacyHTML, legacyPL, err := a.RenderFor(FromHeader("v=1.9.0;bits=flat_v1"), page, nil, demoState())
	if err != nil {
		t.Fatal(err)
	}
	if legacyPL.Shape != ssr.ShapeFlatV1 || legacyPL.Version != ssr.VersionLegacy {
		t.Fatalf("老端应拿到 v1 扁平，实为 %v v=%d", legacyPL.Shape, legacyPL.Version)
	}
	if !strings.Contains(legacyHTML, `data-v="1"`) {
		t.Fatalf("老端页面应标注版本 1：%s", legacyHTML)
	}

	modernHTML, modernPL, err := a.RenderFor(FromHeader("v=2.6.0;bits=flat_v1,json_envelope,nested_data,refetch"), page, nil, demoState())
	if err != nil {
		t.Fatal(err)
	}
	if modernPL.Shape != ssr.ShapeEnvelopeV2 || modernPL.Version != ssr.VersionCurrent {
		t.Fatalf("新端应拿到 v2 信封，实为 %v v=%d", modernPL.Shape, modernPL.Version)
	}
	if !strings.Contains(modernHTML, `data-v="2"`) {
		t.Fatalf("新端页面应标注版本 2：%s", modernHTML)
	}
	if legacyHTML == modernHTML {
		t.Fatal("两版客户端不应收到同一份页面状态")
	}
}

// 连扁平都读不了的端：页面照常渲染，但不内联不可读状态。
func TestRenderWithoutCapabilityKeepsSSRDOM(t *testing.T) {
	a := newApp(t)
	html, pl, err := a.RenderFor(ClientInfo{Version: "0.9.0", Bits: map[ssr.Bit]bool{}}, Page{Title: "x"}, nil, demoState())
	if err != nil {
		t.Fatal(err)
	}
	if pl.Body != "" || pl.Version != 0 {
		t.Fatalf("无能力位不应下发状态：%+v", pl)
	}
	if !strings.Contains(html, "<t>x</t>") {
		t.Fatalf("服务端 DOM 应照常保留：%s", html)
	}
	if strings.Contains(html, ssr.TagID) {
		t.Fatal("无能力位时不应出现状态标签")
	}
}

func TestInjectBeforeBodyClose(t *testing.T) {
	a := newApp(t)
	pl := State{"route.path": "/", "route.params": "", "session.authenticated": "false",
		"session.user": "", "ui.theme": "light", "ui.cta.variant": "gray",
		"form.signup.values": "", "form.signup.errors": ""}
	html, _, err := a.RenderFor(FromHeader("bits=flat_v1"), Page{Title: "x"}, nil, pl)
	if err != nil {
		t.Fatal(err)
	}
	// newApp 的布局没有 </body>：标签应追加在末尾，而不是丢失。
	if !strings.Contains(html, ssr.TagID) {
		t.Fatalf("无 </body> 时状态标签应追加在末尾：%s", html)
	}
}
