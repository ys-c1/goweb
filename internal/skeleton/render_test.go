package skeleton

import (
	"strings"
	"testing"
)

func TestHomeSkeletonReservesExactHeight(t *testing.T) {
	spec, err := HomeSpec()
	if err != nil {
		t.Fatal(err)
	}
	// 文档里每个 Loading 区块的 section 都带 min-height=Geom.Skel.Height，
	// 这是替换前真正占据布局空间的预留盒（复合骨架如 feed/grid 由内部行高拼成同高）。
	for _, b := range spec.Blocks() {
		doc := RenderDocument(DocConfig{Mode: ModeSSR},
			[]PageView{{Block: b, State: StateLoading, HTML: SkeletonHTML(b)}})
		want := `data-block="` + b.Name + `"`
		pos := strings.Index(doc, want)
		if pos < 0 {
			t.Fatalf("文档缺少区块 %s", b.Name)
		}
		sectionHead := doc[pos:]
		if len(sectionHead) > 400 {
			sectionHead = sectionHead[:400]
		}
		if !strings.Contains(sectionHead, `min-height:`+itoa(b.Geom.Skel.Height)+`px`) {
			t.Fatalf("区块 %s 的 section 应预留 min-height:%dpx，section 头：%s",
				b.Name, b.Geom.Skel.Height, sectionHead)
		}
		if !strings.Contains(SkeletonHTML(b), "sk-bar") && !strings.Contains(SkeletonHTML(b), "gw-skel") {
			t.Fatalf("区块 %s 骨架缺少占位结构", b.Name)
		}
	}
	// 用 SkelRoot 构造的单根骨架自身也带固定高度。
	for _, name := range []string{"nav", "hero", "activity", "footer"} {
		b, _ := spec.Get(name)
		if !strings.Contains(SkeletonHTML(b), "height:"+itoa(b.Geom.Skel.Height)+"px") {
			t.Fatalf("区块 %s 单根骨架应内联 height:%dpx", name, b.Geom.Skel.Height)
		}
	}
	// feed 骨架应有 5 行（每行一个 gw-feed__row gw-skel）。
	feed, _ := spec.Get("feed")
	if n := strings.Count(SkeletonHTML(feed), "gw-feed__row gw-skel"); n != 5 {
		t.Fatalf("feed 骨架应有 5 行，实为 %d", n)
	}
}

func TestGenericBarsRenderer(t *testing.T) {
	b := Block{Name: "x", Label: "卡片", Geom: Geom{
		Real: Box{Height: 100}, Skel: Box{Height: 100},
		Bars: []Bar{{Y: 10, Width: 120, Height: 16, Radius: 6}, {Y: 40, WidthPct: 80, Height: 12}},
	}}
	h := SkeletonHTML(b)
	for _, want := range []string{`class="gw-skel"`, `height:100px`, `width:120px`, `width:80%`, `aria-label="卡片加载中"`} {
		if !strings.Contains(h, want) {
			t.Fatalf("通用骨架缺少 %q：%s", want, h)
		}
	}
}

func TestEmptyStateVisibleAndEscaped(t *testing.T) {
	h := EmptyStateHTML("activity", EmptySpec{
		Title:       "暂无活动",
		Hint:        "稍后再来",
		ActionLabel: "去逛逛",
		ActionURL:   "/recommend",
	})
	for _, want := range []string{
		`class="gw-empty"`, `data-block="activity"`, `data-state="empty"`, `role="status"`,
		"暂无活动", "稍后再来", `href="/recommend"`, "去逛逛", `gw-empty__icon`,
	} {
		if !strings.Contains(h, want) {
			t.Fatalf("空状态缺少 %q：%s", want, h)
		}
	}
	// 动态文本中的 HTML 必须被转义。
	evil := EmptyStateHTML("x", EmptySpec{Title: "<script>alert(1)</script>", ActionLabel: "<b>ok</b>"})
	if strings.Contains(evil, "<script>alert(1)</script>") || strings.Contains(evil, "<b>ok</b>") {
		t.Fatalf("空状态未转义动态内容：%s", evil)
	}
}

func TestEmptyStateButtonWithoutURL(t *testing.T) {
	h := EmptyStateHTML("coupon", EmptySpec{Title: "暂无优惠券", ActionLabel: "刷新", ActionData: "refresh-coupon"})
	if !strings.Contains(h, `data-action="refresh-coupon"`) || !strings.Contains(h, `<button`) {
		t.Fatalf("无 URL 时应渲染带 data-action 的按钮：%s", h)
	}
}

func TestErrorStateHasAlertAndRetry(t *testing.T) {
	h := ErrorStateHTML("feed", "核心动态", ErrorTimeout)
	for _, want := range []string{
		`class="gw-error"`, `role="alert"`, `data-error-kind="timeout"`,
		"核心动态", "加载超时", `data-retry-block="feed"`, "重试",
	} {
		if !strings.Contains(h, want) {
			t.Fatalf("错误兜底缺少 %q：%s", want, h)
		}
	}
	// not_found 不给出重试（重试无意义）。
	h2 := ErrorStateHTML("old", "旧活动", ErrorNotFound)
	if strings.Contains(h2, "data-retry-block") {
		t.Fatalf("not_found 不应给重试入口：%s", h2)
	}
}

func TestRenderDocumentPriorityOrderAndConfig(t *testing.T) {
	spec, err := HomeSpec()
	if err != nil {
		t.Fatal(err)
	}
	var views []PageView
	for _, b := range spec.Ordered() {
		views = append(views, PageView{Block: b, State: StateReady, HTML: b.Content})
	}
	doc := RenderDocument(DocConfig{Title: "首页", DelayMS: 150}, views)

	// 渲染顺序标记与区块 section 顺序都按优先级。
	orderIdx := func(name string) int { return strings.Index(doc, `data-block="`+name) }
	if !(orderIdx("nav") < orderIdx("hero") && orderIdx("hero") < orderIdx("stats") &&
		orderIdx("stats") < orderIdx("feed") && orderIdx("feed") < orderIdx("recommend") &&
		orderIdx("recommend") < orderIdx("activity") && orderIdx("activity") < orderIdx("footer")) {
		t.Fatalf("文档区块顺序不符合优先级：nav=%d hero=%d stats=%d feed=%d rec=%d act=%d foot=%d",
			orderIdx("nav"), orderIdx("hero"), orderIdx("stats"), orderIdx("feed"),
			orderIdx("recommend"), orderIdx("activity"), orderIdx("footer"))
	}
	for _, want := range []string{
		`<!doctype html>`, `<title>首页</title>`, `.gw-skel`, `prefers-reduced-motion`,
		`window.__SKEL_CFG__={"delayMS":150,"mode":"ssr"}`,
		`src="/static/firstscreen.js" defer`, `data-render-order="nav,hero,stats,feed,recommend,activity,footer"`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("文档缺少 %q", want)
		}
	}
}

func TestRenderDocumentCSRModeUsesTemplateGate(t *testing.T) {
	b := Block{Name: "feed", Label: "列表", Priority: 70,
		Geom:     Geom{Real: Box{Height: 408}, Skel: Box{Height: 408}},
		Skeleton: `<div class="gw-skel" style="height:408px">sk</div>`}
	doc := RenderDocument(DocConfig{Mode: ModeCSR, DelayMS: 200},
		[]PageView{{Block: b, State: StateLoading}})
	for _, want := range []string{
		`<template data-skel-template>`, `data-skel-host`, `data-url="/blocks/feed"`,
		`style="min-height:408px"`, `aria-busy="true"`,
		`window.__SKEL_CFG__={"delayMS":200,"mode":"csr"}`,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("CSR 文档缺少 %q：%s", want, doc)
		}
	}
	// CSR 模式下骨架不应直接出现在 section 正文（应在 template 内）。
	tpl := strings.Index(doc, `<template data-skel-template>`)
	secEnd := strings.Index(doc[tpl:], `</section>`)
	if strings.Contains(doc[tpl:tpl+secEnd], `<div class="gw-skel"`) == false {
		t.Fatal("模板内应包含骨架")
	}
}

func TestRuntimeJSEmbedded(t *testing.T) {
	if !strings.Contains(RuntimeJS, "shouldShowSkeleton") {
		t.Fatal("embed 的 firstscreen.js 应包含决策函数")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
