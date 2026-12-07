// Package commands 生成首屏状态裁剪的对照实验，供 cmd/goweb 与测试共用。
package commands

import (
	"fmt"
	"io"
	"strings"

	"goweb/internal/catalog"
	"goweb/internal/ssr"
	"goweb/internal/state"
	"goweb/internal/tier"
)

// Baseline 是全量（不裁剪）状态在各形态下的体积。
type Baseline struct {
	Raw      int // 序列化未压缩
	Comp     int // 压缩并 base64
	PageSize int // 首屏 HTML（状态串 + 行标记）的增量，近似用内联串
}

// Result 是单个档位的裁剪结果与并排对照。
type Result struct {
	Profile  tier.Profile
	Policy   tier.Policy
	Plan     state.Plan
	Snap     ssr.Snapshot
	Full     Baseline
	FullCost int64 // 全量未压缩首屏耗时（原始问题）
	TrimRaw  int64 // 裁剪后不压缩首屏耗时
	TrimCost int64 // 裁剪后压缩首屏耗时
	Interact int64 // 裁剪后首次展开下拉框的交互延迟
	NoFetch  int64 // 全量内联时展开下拉框的额外延迟（0）
}

// Run 对全部档位做裁剪与对照。
func Run(l catalog.List, reg state.Registry, cm state.CostModel) ([]Result, error) {
	data := state.ProductData(l)
	fullSnap := state.FullSnapshot(reg, data)
	fullRaw := len(ssr.Encode(fullSnap))
	fullComp := len(ssr.Inline(fullSnap))
	var out []Result
	for _, pol := range tier.Defaults() {
		plan, snap, err := state.Build(reg, pol.Profile, data)
		if err != nil {
			return nil, err
		}
		if err := state.Verify(plan, data); err != nil {
			return nil, err
		}
		onDemand := state.OnDemandSnapshot(plan, data)
		out = append(out, Result{
			Profile:  pol.Profile,
			Policy:   pol,
			Plan:     plan,
			Snap:     snap,
			Full:     Baseline{Raw: fullRaw, Comp: fullComp, PageSize: fullComp},
			FullCost: cm.Transfer(fullRaw),
			TrimRaw:  cm.Transfer(plan.RawBytes),
			TrimCost: cm.Transfer(plan.InlineBytes),
			Interact: cm.Transfer(plan.InlineBytes) + cm.Fetch(len(ssr.Inline(onDemand))),
			NoFetch:  cm.Transfer(plan.InlineBytes),
		})
	}
	return out, nil
}

// HTML 渲染首屏：内联压缩状态；下拉枚举不进首屏，展开时按需取。
func HTML(r Result, data state.Data) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><meta charset=utf-8>")
	b.WriteString("<title>" + data.Page["title"] + "</title></head><body>")
	b.WriteString("<h1>" + data.Page["title"] + "</h1>")
	b.WriteString("<p>共 " + data.Page["total"] + " 件，首屏展示 " + fmt.Sprint(r.Plan.Rows) + " 件</p><ul>")
	for i := 0; i < r.Plan.Rows; i++ {
		b.WriteString(`<li data-i="` + fmt.Sprint(i) + `">`)
		b.WriteString(data.Rows[i]["id"] + " " + data.Rows[i]["name"] + " ¥" + data.Rows[i]["price"])
		b.WriteString("</li>")
	}
	b.WriteString("</ul>")
	b.WriteString(`<select id=sel onfocus="fetch('/api/options?key=category').then(r=>r.json())">`)
	b.WriteString(`<option value="">请选择</option></select>`)
	b.WriteString(`<script type=application/octet-stream id=state>` + ssr.Inline(r.Snap) + `</script>`)
	b.WriteString("</body></html>")
	return b.String()
}

// WriteFields 写出每档"必须服务端取"与"按需取"的字段集合。
func WriteFields(w io.Writer, rs []Result) {
	for _, r := range rs {
		fmt.Fprintf(w, "%-12s 必须取: %-42s 按需取: %s\n",
			r.Profile.String(), strings.Join(r.Plan.MustFetch(), ","), strings.Join(r.Plan.OnDemand, ","))
	}
}

// WriteActions 写出各档首屏动作清单，用于核对按端分档。
func WriteActions(w io.Writer, rs []Result) {
	for _, r := range rs {
		acts := make([]string, 0, len(r.Plan.Actions))
		for _, a := range r.Plan.Actions {
			acts = append(acts, string(a))
		}
		fmt.Fprintf(w, "%-12s %s\n", r.Profile.String(), strings.Join(acts, ","))
	}
}

// WriteVolume 写出体积账：全量 vs 裁剪，未压缩 vs 压缩，预算。
func WriteVolume(w io.Writer, rs []Result) {
	fmt.Fprintf(w, "%-12s %6s %8s %11s %11s %11s %11s %11s\n",
		"档位", "行数", "行字段", "全量原始", "全量压缩", "裁剪原始", "裁剪内联", "内联预算")
	for _, r := range rs {
		fmt.Fprintf(w, "%-12s %6d %8d %11d %11d %11d %11d %11d\n",
			r.Profile.String(), r.Plan.Rows, len(r.Plan.RowFields),
			r.Full.Raw, r.Full.Comp, r.Plan.RawBytes, r.Plan.InlineBytes, r.Policy.MaxInlineBytes)
	}
}

// WriteLatency 写出确定性成本模型下的首屏与交互延迟。
func WriteLatency(w io.Writer, rs []Result) {
	fmt.Fprintf(w, "%-12s %11s %13s %11s %11s %11s %11s\n",
		"档位", "全量首屏", "裁剪未压缩", "裁剪首屏", "首屏缩短", "展开下拉", "全量展开")
	for _, r := range rs {
		fmt.Fprintf(w, "%-12s %11s %13s %11s %11s %11s %11s\n",
			r.Profile.String(), formatMS(r.FullCost), formatMS(r.TrimRaw), formatMS(r.TrimCost),
			fmt.Sprintf("%.0fx", speedup(r)), formatMS(r.Interact), formatMS(r.NoFetch))
	}
}

// CompressionNeeded 报告裁剪后不压缩是否已超预算。
func CompressionNeeded(r Result) bool { return r.Plan.RawBytes > r.Policy.MaxInlineBytes }

func speedup(r Result) float64 {
	if r.TrimCost == 0 {
		return 0
	}
	return float64(r.FullCost) / float64(r.TrimCost)
}

func formatMS(ns int64) string { return fmt.Sprintf("%.1fms", float64(ns)/1e6) }

// InteractionDelta 返回裁剪相比全量在展开下拉框时多付的延迟。
func InteractionDelta(r Result) int64 { return r.Interact - r.NoFetch }
