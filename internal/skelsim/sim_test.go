package skelsim

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testConfig() Config {
	c := DefaultConfig()
	c.MC_N = 20000
	return c
}

func TestSolveIntervalAndMCCrossCheck(t *testing.T) {
	m, err := Solve(testConfig())
	if err != nil {
		t.Fatal(err)
	}
	iv := m.Interval
	if iv.LoMS != 100 || iv.HiMS != 250 {
		t.Fatalf("区间端点错误：[%v,%v]", iv.LoMS, iv.HiMS)
	}
	if mathAbs(iv.DeltaMisjudgePP-6.77) > 0.05 {
		t.Fatalf("ΔM pp 异常：%v", iv.DeltaMisjudgePP)
	}
	if mathAbs(iv.DeltaPerceivedMS+15.63) > 0.5 {
		t.Fatalf("ΔP 异常：%v", iv.DeltaPerceivedMS)
	}
	// 蒙特卡洛与解析一致（N=20000 的抽样误差内）。
	if m.MC.MaxMAbsDiff > 0.01 {
		t.Fatalf("M 解析/MC 偏差过大：%.5f", m.MC.MaxMAbsDiff)
	}
	if m.MC.MaxPAbsDiffMS > 10 {
		t.Fatalf("P 解析/MC 偏差过大：%.2fms", m.MC.MaxPAbsDiffMS)
	}
	if mathAbs(m.MC.BaselineMCM-0.29) > 0.01 {
		t.Fatalf("MC 基线误判应≈0.29，实为 %.4f", m.MC.BaselineMCM)
	}
	// 内置 7 个区块尺寸全部同盒通过。
	if len(m.Geometry) != 7 {
		t.Fatalf("应有 7 个首页区块核对行，实为 %d", len(m.Geometry))
	}
	for _, g := range m.Geometry {
		if !g.OK || g.HeightDelta != 0 || g.ShiftScore != 0 {
			t.Fatalf("区块 %s 几何核对异常：%+v", g.Name, g)
		}
	}
	// 优先级顺序：nav 最先、footer 最后。
	if m.Geometry[0].Name != "nav" || m.Geometry[len(m.Geometry)-1].Name != "footer" {
		t.Fatalf("几何表应按优先级排序：%s ... %s", m.Geometry[0].Name, m.Geometry[len(m.Geometry)-1].Name)
	}
}

func TestMarkdownContainsAnswer(t *testing.T) {
	m, err := Solve(testConfig())
	if err != nil {
		t.Fatal(err)
	}
	md := RenderMarkdown(m)
	for _, want := range []string{
		"[100ms, 250ms]", "两成九", "29.00%", "+6.77", "-15.6",
		"16.86%", "23.63%", "411.0", "395.4", "蒙特卡洛", "复现",
		"delay-curve", "CLS",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("核对表缺少 %q\n--- 片段 ---\n%s", want, md)
		}
	}
}

func TestWriteOutputs(t *testing.T) {
	m, err := Solve(testConfig())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files, err := WriteOutputs(dir, m)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"metrics.json", "interval-table.md", "delay-curve.csv", "delay-curve.svg"}
	if len(files) != len(want) {
		t.Fatalf("应写 %d 个文件，实为 %d：%v", len(want), len(files), files)
	}
	for _, name := range want {
		p := filepath.Join(dir, name)
		info, err := os.Stat(p)
		if err != nil || info.Size() == 0 {
			t.Fatalf("产物 %s 缺失或为空：%v", name, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "metrics.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got Metrics
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("metrics.json 不是合法 JSON：%v", err)
	}
	if got.Interval.LoMS != 100 || len(got.Curve) == 0 {
		t.Fatal("metrics.json 内容不对")
	}
	csvRaw, _ := os.ReadFile(filepath.Join(dir, "delay-curve.csv"))
	if !strings.HasPrefix(string(csvRaw), "delay_ms,misjudge_rate,perceived_ms\n") {
		t.Fatalf("CSV 表头不对：%q", csvRaw[:60])
	}
}

func TestCurveSVGWellFormed(t *testing.T) {
	m, err := Solve(testConfig())
	if err != nil {
		t.Fatal(err)
	}
	svg := RenderCurveSVG(m)
	if !strings.HasPrefix(svg, `<svg`) || !strings.HasSuffix(strings.TrimSpace(svg), `</svg>`) {
		t.Fatal("SVG 根标签不完整")
	}
	if !strings.Contains(svg, "推荐区间 [100, 250] ms") || !strings.Contains(svg, "16.86%") {
		t.Fatal("SVG 缺少区间标注或端点值")
	}
	dec := xml.NewDecoder(strings.NewReader(svg))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("SVG 不是良构 XML：%v", err)
		}
	}
}

func mathAbs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
