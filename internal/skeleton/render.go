package skeleton

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

// Styles 是骨架屏/空状态/错误兜底与演示区块共用的样式。
// 关键约定：骨架根容器按 Geom.Skel 的固定高度预留盒空间，
// 真实区块使用同一套尺寸类，替换时盒模型不变 → 无二次跳动。
// 动画尊重 prefers-reduced-motion。
const Styles = `
:root{--gw-bg:#f4f6fa;--gw-line:#e5e7eb;--gw-ink:#1f2937;--gw-muted:#6b7280;--gw-blue:#2563eb;}
*{box-sizing:border-box;}
body{margin:0;background:var(--gw-bg);color:var(--gw-ink);
 font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Hiragino Sans GB","Microsoft YaHei",sans-serif;}
.gw-page{max-width:1120px;margin:0 auto;padding:24px;display:flex;flex-direction:column;gap:16px;}
.gw-block{width:100%;}
.gw-btn{display:inline-flex;align-items:center;justify-content:center;border-radius:10px;padding:0 18px;
 height:40px;font-size:15px;font-weight:600;text-decoration:none;border:1px solid transparent;cursor:pointer;}
.gw-btn--primary{background:var(--gw-blue);color:#fff;}
.gw-btn--primary:hover{background:#1d4ed8;}
.gw-btn--ghost{background:#fff;color:var(--gw-blue);border-color:#bfdbfe;}
.gw-btn--ghost:hover{background:#eff6ff;}
.gw-btn--sm{height:34px;padding:0 14px;font-size:14px;border-radius:8px;}
/* ---- 骨架 ---- */
.gw-skel{position:relative;overflow:hidden;background:#e9edf3;border-radius:10px;}
.gw-skel::after{content:"";position:absolute;inset:0;pointer-events:none;
 background:linear-gradient(90deg,rgba(255,255,255,0) 0%,rgba(255,255,255,.75) 50%,rgba(255,255,255,0) 100%);
 transform:translateX(-100%);animation:gw-shimmer 1.4s ease-in-out infinite;}
@keyframes gw-shimmer{100%{transform:translateX(100%);}}
@media (prefers-reduced-motion:reduce){.gw-skel::after{animation:none;display:none;}}
.sk-bar{display:inline-block;background:#dde3ec;border-radius:6px;flex:none;}
.sk-row{display:flex;align-items:center;gap:16px;}
.sk-col{display:flex;flex-direction:column;}
.sk-spacer{flex:1;}
.gw-grid-4{display:grid;grid-template-columns:repeat(4,1fr);gap:16px;}
.gw-grid-3{display:grid;grid-template-columns:repeat(3,1fr);gap:16px;}
.sk-card{background:transparent;}
/* ---- 真实区块（尺寸与骨架契约一致） ---- */
.gw-nav{height:64px;display:flex;align-items:center;gap:20px;background:#fff;border:1px solid var(--gw-line);
 border-radius:14px;padding:0 20px;}
.gw-logo{font-size:20px;font-weight:800;color:var(--gw-blue);letter-spacing:.5px;}
.gw-nav__links{display:flex;gap:20px;}
.gw-nav__links a{color:#4b5563;text-decoration:none;font-size:15px;}
.gw-nav__links a:hover{color:var(--gw-blue);}
.gw-nav__spacer{flex:1;}
.gw-hero{min-height:260px;background:#fff;border:1px solid var(--gw-line);border-radius:16px;
 padding:36px 40px;display:flex;flex-direction:column;justify-content:center;}
.gw-hero h1{margin:0;font-size:32px;line-height:1.35;font-weight:800;}
.gw-hero__sub{margin:14px 0 0;color:var(--gw-muted);font-size:16px;line-height:1.7;max-width:640px;}
.gw-hero__cta{margin-top:26px;display:flex;gap:12px;}
.gw-stat{height:128px;background:#fff;border:1px solid var(--gw-line);border-radius:14px;padding:20px;}
.gw-stat__num{font-size:30px;font-weight:800;line-height:1.2;color:#111827;}
.gw-stat__label{margin-top:8px;color:var(--gw-muted);font-size:14px;}
.gw-feed{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:12px;}
.gw-feed__row{display:flex;align-items:center;gap:14px;height:72px;background:#fff;
 border:1px solid #eef0f4;border-radius:12px;padding:0 16px;}
.gw-avatar{width:48px;height:48px;border-radius:50%;flex:none;display:flex;align-items:center;justify-content:center;
 color:#fff;font-weight:700;background:linear-gradient(135deg,#60a5fa,#2563eb);}
.gw-feed__body{flex:1;min-width:0;}
.gw-feed__title{font-size:15px;font-weight:600;color:#1f2937;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;}
.gw-feed__meta{font-size:13px;color:#9ca3af;margin-top:6px;}
.gw-feed__time{font-size:13px;color:#9ca3af;flex:none;}
.gw-rec-card{background:#fff;border:1px solid #eef0f4;border-radius:14px;overflow:hidden;display:flex;flex-direction:column;}
.gw-rec__cover{height:140px;display:flex;align-items:center;justify-content:center;
 background:linear-gradient(135deg,#dbeafe,#bfdbfe);color:#1d4ed8;font-weight:700;font-size:18px;}
.gw-rec__body{padding:12px;}
.gw-rec__title{font-size:15px;font-weight:600;height:20px;line-height:20px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;}
.gw-rec__meta{font-size:13px;color:#9ca3af;margin-top:6px;height:18px;line-height:18px;}
.gw-footer{height:88px;display:flex;align-items:center;justify-content:center;color:#9ca3af;font-size:13px;}
/* ---- 空状态 / 错误兜底 ---- */
.gw-empty{background:#fff;border:1px dashed #cbd5e1;border-radius:14px;min-height:160px;
 display:flex;flex-direction:column;align-items:center;justify-content:center;gap:6px;padding:32px;text-align:center;color:#94a3b8;}
.gw-empty__icon{color:#cbd5e1;}
.gw-empty__title{font-size:16px;font-weight:600;color:#475569;margin:0;}
.gw-empty__hint{font-size:14px;color:#94a3b8;margin:0;}
.gw-empty__action{margin-top:12px;}
.gw-error{background:#fef2f2;border:1px solid #fecaca;border-radius:12px;padding:20px 24px;
 display:flex;align-items:center;justify-content:space-between;gap:16px;flex-wrap:wrap;}
.gw-error__msg{margin:0;color:#991b1b;font-size:15px;}
.gw-error__retry{flex:none;}
`

// DocConfig 是整页文档渲染参数。
type DocConfig struct {
	Title   string
	Lang    string // 默认 zh-CN
	DelayMS int    // 注入给 firstscreen.js 的骨架显示门延迟
	Mode    string // "ssr"（默认，骨架随首屏直出）或 "csr"（空预留盒 + JS 门控注入骨架）
	JSPath  string // 运行时脚本路径，默认 /static/firstscreen.js
}

// NormalizeDocConfig 补全文档配置默认值。
func NormalizeDocConfig(cfg DocConfig) DocConfig {
	if strings.TrimSpace(cfg.Title) == "" {
		cfg.Title = "goweb 首屏"
	}
	if strings.TrimSpace(cfg.Lang) == "" {
		cfg.Lang = "zh-CN"
	}
	if cfg.DelayMS <= 0 {
		cfg.DelayMS = DefaultDelayMS
	}
	if cfg.Mode == "" {
		cfg.Mode = ModeSSR
	}
	if cfg.JSPath == "" {
		cfg.JSPath = "/static/firstscreen.js"
	}
	return cfg
}

func docConfigJSON(cfg DocConfig) string {
	cfgJSON, _ := json.Marshal(struct {
		DelayMS int    `json:"delayMS"`
		Mode    string `json:"mode"`
	}{DelayMS: cfg.DelayMS, Mode: cfg.Mode})
	return string(cfgJSON)
}

// RenderDocumentHead 输出文档头（样式、延迟门配置、defer 运行时）并打开 <main>。
// 流式渲染时先写它并 Flush，浏览器即可开始解析/绘制高优先级区块之前的骨架与样式。
// orderNames 是按优先级排好的区块名，写入 data-render-order 供调试与埋点。
func RenderDocumentHead(cfg DocConfig, orderNames []string) string {
	cfg = NormalizeDocConfig(cfg)
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"")
	b.WriteString(html.EscapeString(cfg.Lang))
	b.WriteString("\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	b.WriteString("<title>")
	b.WriteString(html.EscapeString(cfg.Title))
	b.WriteString("</title>\n<style>")
	b.WriteString(Styles)
	b.WriteString("</style>\n")
	b.WriteString("<script>window.__SKEL_CFG__=")
	b.WriteString(docConfigJSON(cfg))
	b.WriteString(";</script>\n")
	b.WriteString("<script src=\"")
	b.WriteString(html.EscapeString(cfg.JSPath))
	b.WriteString("\" defer></script>\n")
	b.WriteString("</head>\n<body>\n")
	b.WriteString("<main class=\"gw-page\" data-render-order=\"")
	b.WriteString(html.EscapeString(strings.Join(orderNames, ",")))
	b.WriteString("\">\n")
	return b.String()
}

// RenderDocumentTail 关闭 <main>/<body>/<html>。
func RenderDocumentTail() string { return "</main>\n</body>\n</html>\n" }

// RenderDocument 把按优先级排好的区块视图组装成完整 HTML 文档。
// 调用方应传入 OrderViews 排序后的视图（本函数也会再排一次保证顺序）。
// 需要边算边刷时改用 RenderDocumentHead + RenderSection + RenderDocumentTail。
func RenderDocument(cfg DocConfig, views []PageView) string {
	cfg = NormalizeDocConfig(cfg)
	ordered := OrderViews(views)
	orderNames := make([]string, 0, len(ordered))
	for _, v := range ordered {
		orderNames = append(orderNames, v.Block.Name)
	}
	var b strings.Builder
	b.WriteString(RenderDocumentHead(cfg, orderNames))
	for _, v := range ordered {
		b.WriteString(RenderSection(v, cfg.Mode))
		b.WriteString("\n")
	}
	b.WriteString(RenderDocumentTail())
	return b.String()
}

const (
	// ModeSSR 骨架随首屏 HTML 直出（无 JS 也有骨架，最稳）。
	ModeSSR = "ssr"
	// ModeCSR 首屏只输出同盒预留容器与骨架模板，由客户端延迟门控注入。
	ModeCSR = "csr"
)

// RenderSection 渲染单个区块的 <section>（流式与整页组装共用）。
func RenderSection(v PageView, mode string) string {
	blk := v.Block
	var b strings.Builder
	b.WriteString(`<section class="gw-block gw-block--`)
	b.WriteString(v.State.dataState())
	b.WriteString(`" data-block="`)
	b.WriteString(html.EscapeString(blk.Name))
	b.WriteString(`" data-priority="`)
	b.WriteString(fmt.Sprintf("%d", blk.Priority))
	b.WriteString(`" data-state="`)
	b.WriteString(v.State.dataState())
	b.WriteString(`"`)
	if v.State == StateLoading {
		b.WriteString(` data-skel-host data-url="/blocks/`)
		b.WriteString(html.EscapeString(blk.Name))
		b.WriteString(`" style="min-height:`)
		b.WriteString(fmt.Sprintf("%d", blk.Geom.Skel.Height))
		b.WriteString(`px" aria-busy="true"`)
	}
	b.WriteString(`>`)
	switch v.State {
	case StateLoading:
		if mode == ModeCSR {
			b.WriteString(`<template data-skel-template>`)
			b.WriteString(SkeletonHTML(blk))
			b.WriteString(`</template>`)
		} else {
			b.WriteString(SkeletonHTML(blk))
		}
	case StateReady, StateEmpty, StateError:
		b.WriteString(v.HTML)
	}
	b.WriteString(`</section>`)
	return b.String()
}

// SkeletonHTML 返回区块的骨架片段：优先用 Block.Skeleton（按真实版式手工调优），
// 否则用 Geom.Bars 走通用绝对定位草图。
func SkeletonHTML(b Block) string {
	if strings.TrimSpace(b.Skeleton) != "" {
		return b.Skeleton
	}
	return SkeletonFromBars(b.Geom, b.Label)
}

// BarHTML 渲染单个占位条。
func BarHTML(bar Bar) string {
	style := "height:" + fmt.Sprintf("%dpx", bar.Height) + ";"
	if bar.Circle {
		style += "border-radius:50%;"
	} else if bar.Radius > 0 {
		style += "border-radius:" + fmt.Sprintf("%dpx", bar.Radius) + ";"
	}
	if bar.WidthPct > 0 {
		style += "width:" + fmt.Sprintf("%d%%", bar.WidthPct) + ";"
	} else {
		style += "width:" + fmt.Sprintf("%dpx", bar.Width) + ";"
	}
	if bar.X != 0 || bar.Y != 0 {
		style += "position:absolute;left:" + fmt.Sprintf("%dpx", bar.X) +
			";top:" + fmt.Sprintf("%dpx", bar.Y) + ";"
	}
	return `<span class="sk-bar" style="` + style + `"></span>`
}

// SkeletonFromBars 用几何草图生成骨架根：根容器严格预留 Skel.Height，
// 占位条按坐标落位且经 CheckGeom 保证不越界。
func SkeletonFromBars(g Geom, label string) string {
	var b strings.Builder
	b.WriteString(`<div class="gw-skel" role="img" aria-label="`)
	b.WriteString(html.EscapeString(label))
	b.WriteString(`加载中" style="height:`)
	b.WriteString(fmt.Sprintf("%d", g.Skel.Height))
	b.WriteString(`px">`)
	for _, bar := range g.Bars {
		b.WriteString(BarHTML(bar))
	}
	b.WriteString(`</div>`)
	return b.String()
}

// SkelRoot 是手工骨架片段的根容器辅助：固定预留高度 + 可选附加 class/style。
func SkelRoot(height int, class, extraStyle, inner string) string {
	var b strings.Builder
	b.WriteString(`<div class="gw-skel`)
	if class != "" {
		b.WriteString(" " + class)
	}
	b.WriteString(`" style="height:`)
	b.WriteString(fmt.Sprintf("%dpx", height))
	if extraStyle != "" {
		b.WriteString(";" + extraStyle)
	}
	b.WriteString(`" role="img" aria-label="加载中">`)
	b.WriteString(inner)
	b.WriteString(`</div>`)
	return b.String()
}

// SkBar 生成一个流式占位条（非绝对定位），供手工骨架版式使用。
func SkBar(width, height int, opts ...string) string {
	var b strings.Builder
	b.WriteString(`<span class="sk-bar" style="width:`)
	if width > 0 {
		b.WriteString(fmt.Sprintf("%dpx", width))
	} else {
		b.WriteString("100%")
	}
	b.WriteString(`;height:`)
	b.WriteString(fmt.Sprintf("%dpx", height))
	b.WriteString(`;`)
	for _, o := range opts {
		b.WriteString(o)
	}
	b.WriteString(`"></span>`)
	return b.String()
}
