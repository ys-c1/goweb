package skelsim

import (
	"fmt"
	"strconv"
	"strings"

	"goweb/internal/skeleton"
)

// 图表色板取自 dataviz 参考调色板并通过 validate_palette 六项检查（light surface #fcfcfb）。
// 两个指标量纲不同，按“禁止双轴”规则拆成上下两个小多图（small multiples），共用 d 轴。
const (
	svgSurface  = "#fcfcfb"
	svgInk      = "#0b0b0b"
	svgSubInk   = "#52514e"
	svgMuted    = "#898781"
	svgGrid     = "#e1e0d9"
	svgAxis     = "#c3c2b7"
	svgBlue     = "#2a78d6" // 误判率序列（categorical slot 1）
	svgOrange   = "#eb6834" // 感知时长序列（categorical slot 2）
	svgBand     = "#e8f0fc" // 推荐区间底色（blue 浅阶）
	svgBlueDeep = "#184f95"
)

const (
	svgW   = 960.0
	svgH   = 660.0
	plotX0 = 76.0
	plotX1 = 884.0
	p1Y0   = 104.0 // 面板一（误判率）顶
	p1Y1   = 306.0 // 面板一底
	p2Y0   = 392.0 // 面板二（感知时长）顶
	p2Y1   = 594.0 // 面板二底
	xMax   = 600.0
	mYMax  = 0.30
	pYMin  = 385.0
	pYMax  = 460.0
)

// RenderCurveSVG 生成确定性的内联 SVG 权衡图（无外部依赖）。
func RenderCurveSVG(m *Metrics) string {
	iv := m.Interval
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="960" height="660" viewBox="0 0 960 660" font-family="system-ui,-apple-system,'Segoe UI','PingFang SC','Microsoft YaHei',sans-serif" role="img" aria-labelledby="svg-title svg-desc">`)
	b.WriteString(`<title id="svg-title">骨架显示延迟 d 对误判失败率与感知时长的权衡</title>`)
	b.WriteString(`<desc id="svg-desc">上方面板为误判失败率 M(d)，下方面板为感知时长 P(d)，横轴为骨架显示延迟 d（0–600ms）。蓝色阴影为推荐区间 [100,250]ms，圆点为区间两端核对值：d=100 时 M=16.86%、P=411.0ms；d=250 时 M=23.63%、P=395.4ms。</desc>`)
	fmt.Fprintf(&b, `<rect width="960" height="660" fill="%s"/>`, svgSurface)

	// 标题与副标题（文字用墨色，颜色只承载序列身份）。
	text(&b, 76, 36, 20, 700, svgInk, "骨架显示延迟 d 的权衡：误判率 vs 感知时长")
	text(&b, 76, 58, 12.5, 400, svgSubInk, "模型解析值（skelsim 机器生成）；阴影=推荐区间 [100,250]ms；虚线=无骨架基线（误判 29% / 感知 447.6ms）")

	x := func(d float64) float64 { return plotX0 + (d/xMax)*(plotX1-plotX0) }
	// 常规坐标：低值在底、高值在顶（屏幕 y 向下为正，故用底边反推）。
	yM := func(v float64) float64 { return p1Y1 - (v/mYMax)*(p1Y1-p1Y0) }
	yP := func(v float64) float64 { return p2Y1 - ((v-pYMin)/(pYMax-pYMin))*(p2Y1-p2Y0) }

	// 面板标题 + 彩色身份段。
	line(&b, plotX0, p1Y0-16, plotX0+26, p1Y0-16, svgBlue, 4)
	text(&b, plotX0+34, p1Y0-11, 14, 700, svgInk, "误判失败率 M(d)（越低越好）")
	line(&b, plotX0, p2Y0-16, plotX0+26, p2Y0-16, svgOrange, 4)
	text(&b, plotX0+34, p2Y0-11, 14, 700, svgInk, "感知时长 P(d)（越低越好，单位 ms）")

	// 两个面板的网格、坐标、区间带。
	drawMPanel(&b, m, x, yM, iv)
	drawPPanel(&b, m, x, yP, iv)

	// 共享 x 轴标题。
	text(&b, (plotX0+plotX1)/2, 640, 13, 600, svgSubInk, "骨架显示延迟 d (ms)")
	b.WriteString(`</svg>`)
	return b.String()
}

func drawMPanel(b *strings.Builder, m *Metrics, x func(float64) float64, y func(float64) float64, iv skeleton.Interval) {
	// 水平网格 + y 刻度（0%–30%，每 5pp）。
	for pct := 0; pct <= 30; pct += 5 {
		v := float64(pct) / 100
		yy := y(v)
		line(b, plotX0, yy, plotX1, yy, svgGrid, 1)
		text(b, plotX0-10, yy+4, 11.5, 400, svgMuted, fmt.Sprintf("%d%%", pct), `text-anchor="end"`)
	}
	line(b, plotX0, p1Y1, plotX1, p1Y1, svgAxis, 1.2)
	// x 刻度线（本面板不标数字，数字在下面板）。
	for _, d := range []float64{0, 100, 200, 300, 400, 500, 600} {
		xx := x(d)
		line(b, xx, p1Y1, xx, p1Y1+5, svgAxis, 1)
	}
	// 区间带 + 边界。
	band(b, x(iv.LoMS), x(iv.HiMS), p1Y0, p1Y1)
	vline(b, x(iv.LoMS), p1Y0, p1Y1)
	vline(b, x(iv.HiMS), p1Y0, p1Y1)
	haloText(b, (x(iv.LoMS)+x(iv.HiMS))/2, p1Y1-14, 12, 700, svgBlueDeep,
		fmt.Sprintf("推荐区间 [%.0f, %.0f] ms", iv.LoMS, iv.HiMS), `text-anchor="middle"`)
	// 无骨架基线 29%（右端标注，避开顶部面板标题）。
	by := y(iv.BaselineMisjudge)
	dashedH(b, plotX0, plotX1, by, svgMuted)
	haloText(b, plotX1-6, by-7, 11.5, 600, svgSubInk, "无骨架基线 29%", `text-anchor="end"`)
	// 曲线。
	path(b, m.Curve, x, y, true, svgBlue)
	// 端点标记 + 直接标注。
	marker(b, x(iv.LoMS), y(iv.Lo.Misjudge), svgBlue)
	marker(b, x(iv.HiMS), y(iv.Hi.Misjudge), svgBlue)
	haloText(b, x(iv.LoMS), y(iv.Lo.Misjudge)-12, 12.5, 700, svgInk, FormatPct(iv.Lo.Misjudge), `text-anchor="middle"`)
	haloText(b, x(iv.HiMS), y(iv.Hi.Misjudge)-12, 12.5, 700, svgInk, FormatPct(iv.Hi.Misjudge), `text-anchor="middle"`)
}

func drawPPanel(b *strings.Builder, m *Metrics, x func(float64) float64, y func(float64) float64, iv skeleton.Interval) {
	// 水平网格 + y 刻度（390–460ms，每 10ms）。
	for v := 390.0; v <= 460; v += 10 {
		yy := y(v)
		line(b, plotX0, yy, plotX1, yy, svgGrid, 1)
		text(b, plotX0-10, yy+4, 11.5, 400, svgMuted, fmt.Sprintf("%.0f", v), `text-anchor="end"`)
	}
	line(b, plotX0, p2Y1, plotX1, p2Y1, svgAxis, 1.2)
	// x 刻度 + 数字。
	for _, d := range []float64{0, 100, 200, 300, 400, 500, 600} {
		xx := x(d)
		line(b, xx, p2Y1, xx, p2Y1+5, svgAxis, 1)
		text(b, xx, p2Y1+22, 11.5, 400, svgMuted, fmt.Sprintf("%.0f", d), `text-anchor="middle"`)
	}
	band(b, x(iv.LoMS), x(iv.HiMS), p2Y0, p2Y1)
	vline(b, x(iv.LoMS), p2Y0, p2Y1)
	vline(b, x(iv.HiMS), p2Y0, p2Y1)
	// 无骨架基线（右端标注）。
	by := y(iv.BaselinePerceivedMS)
	dashedH(b, plotX0, plotX1, by, svgMuted)
	haloText(b, plotX1-6, by-7, 11.5, 600, svgSubInk,
		fmt.Sprintf("无骨架基线 %.1fms", iv.BaselinePerceivedMS), `text-anchor="end"`)
	// 曲线。
	path(b, m.Curve, x, y, false, svgOrange)
	// 端点标记 + 标注（下界标签在点上方，上界是最低点、标签放下方避免压线）。
	marker(b, x(iv.LoMS), y(iv.Lo.PerceivedMS), svgOrange)
	marker(b, x(iv.HiMS), y(iv.Hi.PerceivedMS), svgOrange)
	haloText(b, x(iv.LoMS), y(iv.Lo.PerceivedMS)-12, 12.5, 700, svgInk, fmt.Sprintf("%.1fms", iv.Lo.PerceivedMS), `text-anchor="middle"`)
	haloText(b, x(iv.HiMS)+12, y(iv.Hi.PerceivedMS)+4, 12.5, 700, svgInk, fmt.Sprintf("%.1fms（最优点）", iv.Hi.PerceivedMS), `text-anchor="start"`)
}

func band(b *strings.Builder, x0, x1, y0, y1 float64) {
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`,
		x0, y0, x1-x0, y1-y0, svgBand)
}

func vline(b *strings.Builder, x, y0, y1 float64) {
	fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-opacity="0.55" stroke-width="1.2" stroke-dasharray="4 3"/>`,
		x, y0, x, y1, svgBlue)
}

func dashedH(b *strings.Builder, x0, x1, y float64, color string) {
	fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.4" stroke-dasharray="6 4"/>`,
		x0, y, x1, y, color)
}

func line(b *strings.Builder, x0, y0, x1, y1 float64, color string, width float64) {
	fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%.1f"/>`,
		x0, y0, x1, y1, color, width)
}

func marker(b *strings.Builder, cx, cy float64, color string) {
	fmt.Fprintf(b, `<circle cx="%.1f" cy="%.1f" r="4.5" fill="%s" stroke="%s" stroke-width="2"/>`,
		cx, cy, color, svgSurface)
}

func text(b *strings.Builder, x, y, size float64, weight int, color, content string, extra ...string) {
	attr := ""
	if len(extra) > 0 {
		attr = extra[0]
	}
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="%.1f" font-weight="%d" fill="%s" %s>%s</text>`,
		x, y, size, weight, color, attr, xmlEscape(content))
}

// haloText 给文字加与表面同色的描边光晕，保证压在曲线/网格上仍可读。
func haloText(b *strings.Builder, x, y, size float64, weight int, color, content, extra string) {
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-size="%.1f" font-weight="%d" fill="%s" stroke="%s" stroke-width="3.5" paint-order="stroke" stroke-linejoin="round" %s>%s</text>`,
		x, y, size, weight, color, svgSurface, extra, xmlEscape(content))
}

func path(b *strings.Builder, pts []skeleton.CurvePoint, x, y func(float64) float64, misjudge bool, color string) {
	var d strings.Builder
	started := false
	for _, p := range pts {
		if p.DelayMS > xMax {
			continue
		}
		yy := p.PerceivedMS
		if misjudge {
			yy = p.Misjudge
		}
		if !started {
			d.WriteString("M")
			started = true
		} else {
			d.WriteString("L")
		}
		d.WriteString(strconv.FormatFloat(x(p.DelayMS), 'f', 1, 64))
		d.WriteString(" ")
		d.WriteString(strconv.FormatFloat(y(yy), 'f', 1, 64))
	}
	fmt.Fprintf(b, `<path d="%s" fill="none" stroke="%s" stroke-width="2.4" stroke-linejoin="round" stroke-linecap="round"/>`,
		d.String(), color)
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(`&`, `&amp;`, `<`, `&lt;`, `>`, `&gt;`, `"`, `&quot;`)
	return r.Replace(s)
}
