// Command stateaudit 做首屏状态两版查验：白屏占比、兼容字段集合核对、
// 保留前后白屏次数与状态体积差值，产出 artifacts/state-version/。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"goweb/internal/ssr"
)

const demoSamples = 200

func main() {
	dir := "artifacts/state-version"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	state := demoState()
	if err := state.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "状态非法:", err)
		os.Exit(1)
	}
	rep, err := ssr.AuditTwoVersions(state, ssr.DefaultProfiles(), demoSamples)
	if err != nil {
		fmt.Fprintln(os.Stderr, "查验失败:", err)
		os.Exit(1)
	}
	if err := writeArtifacts(dir, state, rep); err != nil {
		fmt.Fprintln(os.Stderr, "写产物失败:", err)
		os.Exit(1)
	}
	printSummary(rep)
}

func demoState() ssr.State {
	return ssr.State{
		"route.path":            "/signup",
		"route.params":          "invite=ann",
		"session.authenticated": "true",
		"session.user":          "ann",
		"ui.theme":              "light",
		"ui.cta.variant":        "blue",
		"form.signup.values":    "email=ann%40example.com",
		"form.signup.errors":    "",
		"ui.locale":             "zh-CN",
		"ui.density":            "comfortable",
		"meta.build":            "b20261207",
	}
}

func writeArtifacts(dir string, state ssr.State, rep *ssr.TwoVersionReport) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	guess, err := ssr.AuditVersionGuess(nil, 100)
	if err != nil {
		return err
	}
	payload := struct {
		GeneratedAt  time.Time              `json:"generated_at"`
		State        ssr.State              `json:"state"`
		Report       *ssr.TwoVersionReport  `json:"report"`
		VersionGuess ssr.VersionGuessResult `json:"version_guess"`
	}{time.Now().UTC(), state, rep, guess}
	blob, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "two-versions.json"), blob, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "REPORT.md"), []byte(renderMarkdown(rep, guess)), 0o644)
}

func renderMarkdown(rep *ssr.TwoVersionReport, guess ssr.VersionGuessResult) string {
	var b []byte
	b = append(b, []byte("# 首屏状态两版查验\n\n")...)
	b = append(b, []byte(fmt.Sprintf("样本 %d，客户端分布见下表。白屏 = 解析失败且无法重取。\n\n", rep.Samples))...)
	b = append(b, []byte("## 白屏次数\n\n| 方案 | 白屏次数 | 占比 |\n|---|---:|---:|\n")...)
	for _, a := range rep.Arms {
		b = append(b, []byte(fmt.Sprintf("| %s | %d/%d | %.1f%% |\n", a.Name, a.WhiteScreens, rep.Samples, a.WhiteScreenRate*100))...)
	}
	b = append(b, []byte("\n## 必须兼容保留的字段集合\n\n| 字段 | 起始版本 | 必填 | 保留 | 缺失策略 |\n|---|---|---:|---:|---|\n")...)
	for _, f := range rep.FieldSet {
		b = append(b, []byte(fmt.Sprintf("| `%s` | v%d | %v | %v | %s |\n", f.Path, f.Since, f.Required, f.Preserve, f.Strategy))...)
	}
	b = append(b, []byte(fmt.Sprintf("\n字段集合核对：**%v**\n\n", rep.FieldSetOK))...)
	b = append(b, []byte("## 状态体积（字节）\n\n| 口径 | 事故载荷（无版本·新结构） | v1 扁平（带 __v） | v2 信封 data 单携 | v2 信封 data+legacy 双携 |\n|---|---:|---:|---:|---:|\n")...)
	b = append(b, []byte(fmt.Sprintf("| 原始 | %d | %d | %d | %d |\n", rep.IncidentBytes, rep.FlatBytes, rep.DataOnlyBytes, rep.EnvelopeBytes))...)
	b = append(b, []byte(fmt.Sprintf("| 压缩+base64 | %d | %d | %d | %d |\n", rep.IncidentCompressed, rep.FlatCompressed, rep.DataOnlyCompressed, rep.EnvelopeCompressed))...)
	b = append(b, []byte(fmt.Sprintf("\n保留上一版字段的代价：data+legacy 双携的信封比纯新结构多 **%d 字节（%.1f%%）**（压缩后 %+d 字节）。\n", rep.EnvelopeMinusIncident, rep.EnvelopeMinusIncidentPct*100, rep.EnvelopeMinusIncidentCompressed))...)
	b = append(b, []byte(fmt.Sprintf("data 单携的新端实收 %d 字节（%+d 字节，%.1f%%）；老端收 v1 扁平 %d 字节（比事故载荷 %+d 字节）。\n", rep.DataOnlyBytes, rep.DataOnlyBytes-rep.IncidentBytes, pctOf(rep.DataOnlyBytes-rep.IncidentBytes, rep.IncidentBytes)*100, rep.FlatBytes, rep.FlatBytes-rep.IncidentBytes))...)
	b = append(b, []byte(fmt.Sprintf("\n按能力位实际下发的体积区间：最小 %d 字节（老端 v1 扁平），最大 %d 字节（新端 v2 信封，只带嵌套 data、不带 legacy 重复视图）。\n", rep.ServedMinBytes, rep.ServedMaxBytes))...)
	b = append(b, []byte("\n## 降级判定：按版本号猜 vs 按能力位\n\n")...)
	b = append(b, []byte(fmt.Sprintf("同一批“自报 >= 2.x”的客户端（%d 样本，其中 40%% 实际只认扁平）：按版本号猜白屏 **%d（%.0f%%）**，按能力位判定白屏 **%d（%.0f%%）**。\n", guess.Samples, guess.WhiteByVersion, guess.RateByVersion*100, guess.WhiteByCapability, guess.RateByCapability*100))...)
	b = append(b, []byte("\n## 逐客户端\n\n| 客户端 | 占比 | 样本 | 事故白屏 | 仅带版本白屏 | 修复后白屏 | 下发形态 |\n|---|---:|---:|---:|---:|---:|---|\n")...)
	for _, c := range rep.Clients {
		b = append(b, []byte(fmt.Sprintf("| %s | %.0f%% | %d | %d | %d | %d | %s |\n", c.Name, c.Share*100, c.Samples, c.IncidentBad, c.VersionedBad, c.FixedBad, c.Shape))...)
	}
	return string(b)
}

func pctOf(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func printSummary(rep *ssr.TwoVersionReport) {
	fmt.Printf("样本 %d\n", rep.Samples)
	for _, a := range rep.Arms {
		fmt.Printf("  %-32s 白屏 %d/%d = %.1f%%\n", a.Name, a.WhiteScreens, rep.Samples, a.WhiteScreenRate*100)
	}
	fmt.Printf("字段集合核对: %v\n", rep.FieldSetOK)
	fmt.Printf("体积: 事故 %d / 扁平 %d / 信封 %d 字节；信封-事故 %+d (%.1f%%)\n",
		rep.IncidentBytes, rep.FlatBytes, rep.EnvelopeBytes, rep.EnvelopeMinusIncident, rep.EnvelopeMinusIncidentPct*100)
}
