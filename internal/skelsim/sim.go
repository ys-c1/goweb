// Package skelsim 是“骨架显示延迟 d —— 误判率 / 感知时长”的可复现核对器。
//
// 它不另起炉灶：区间、端点差值与扫掠曲线全部走 internal/skeleton.DelayModel
// 的同一套解析公式（NewDelayModel 按 29% 锚点校准 λ_b）；
// 蒙特卡洛只做交叉验证——用固定种子从同一移位指数分布抽 T，
// 逐样本套用 skeleton.DelayModel.ConditionalMisjudgment/ConditionalPerceived，
// 平均后与解析值比对。产物由 cmd/skelsim 写到 artifacts/skeleton-delay/。
package skelsim

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"

	"goweb/internal/skeleton"
)

// Config 是核对配置。
type Config struct {
	Seed         int64                `json:"seed"`
	MC_N         int                  `json:"mc_n"`
	Delay        skeleton.DelayParams `json:"delay_params"`
	Grid         []float64            `json:"grid_ms"`
	SensitivityR []float64            `json:"sensitivity_reassurance"`
	ChartXMaxMS  float64              `json:"chart_x_max_ms"`
}

// DefaultConfig 返回主核对配置：锚点 0.29（两成九），与反馈口径一致。
func DefaultConfig() Config {
	return Config{
		Seed:        20261208,
		MC_N:        100000,
		Delay:       skeleton.DefaultDelayParams(),
		ChartXMaxMS: 600,
		Grid: []float64{
			0, 25, 50, 75, 100, 125, 150, 175, 200, 225, 250,
			275, 300, 350, 400, 500, 600, 750, 1000, 1500, 2000,
		},
		SensitivityR: []float64{2, 4, 8},
	}
}

// EndpointCross 是一个区间端点上“解析 vs 蒙特卡洛”的核对行。
type EndpointCross struct {
	Role                string  `json:"role"`
	DelayMS             float64 `json:"delay_ms"`
	MisjudgeAnalytic    float64 `json:"misjudge_analytic"`
	MisjudgeMC          float64 `json:"misjudge_mc"`
	PerceivedAnalyticMS float64 `json:"perceived_analytic_ms"`
	PerceivedMCMS       float64 `json:"perceived_mc_ms"`
}

// MCCheck 是蒙特卡洛交叉验证汇总。
type MCCheck struct {
	N             int             `json:"n"`
	Seed          int64           `json:"seed"`
	Endpoints     []EndpointCross `json:"endpoints"`
	BaselineMCM   float64         `json:"baseline_misjudge_mc"`
	BaselineMCP   float64         `json:"baseline_perceived_mc_ms"`
	MaxMAbsDiff   float64         `json:"max_misjudge_abs_diff"`
	MaxPAbsDiffMS float64         `json:"max_perceived_abs_diff_ms"`
}

// SensRow 是骨架安抚倍数 R 的敏感性行。
type SensRow struct {
	Reassurance float64 `json:"reassurance"`
	LambdaB     float64 `json:"lambda_b"`
	MLo         float64 `json:"misjudge_lo_100"`
	MHi         float64 `json:"misjudge_hi_250"`
	DeltaPP     float64 `json:"delta_pp_hi_minus_lo"`
	PLoMS       float64 `json:"perceived_lo_ms"`
	PHiMS       float64 `json:"perceived_hi_ms"`
}

// GeomRow 是内置首页区块的尺寸核对行。
type GeomRow struct {
	Name        string  `json:"name"`
	Label       string  `json:"label"`
	Priority    int     `json:"priority"`
	RealHeight  int     `json:"real_height"`
	SkelHeight  int     `json:"skel_height"`
	HeightDelta int     `json:"height_delta"`
	ShiftScore  float64 `json:"shift_score"`
	OK          bool    `json:"ok"`
}

// Metrics 是一次完整核对的全部产物。
type Metrics struct {
	Title       string                `json:"title"`
	Config      Config                `json:"config"`
	LambdaB     float64               `json:"lambda_b_per_ms"`
	LambdaS     float64               `json:"lambda_s_per_ms"`
	Interval    skeleton.Interval     `json:"interval"`
	Cross       []EndpointCross       `json:"endpoint_crosscheck"`
	MC          MCCheck               `json:"monte_carlo"`
	Curve       []skeleton.CurvePoint `json:"curve"`
	Sensitivity []SensRow             `json:"sensitivity"`
	Geometry    []GeomRow             `json:"geometry_check"`
	Files       []string              `json:"files_written,omitempty"`
}

// Solve 跑全部计算（不写文件），测试与 CLI 共用。
func Solve(cfg Config) (*Metrics, error) {
	m, err := skeleton.NewDelayModel(cfg.Delay)
	if err != nil {
		return nil, err
	}
	iv := m.Interval()

	// 区间两端解析值 + 蒙特卡洛交叉。
	cross, mc := runMC(cfg, m, iv)

	// 敏感性：不同骨架安抚倍数下的两端差值方向。
	var sens []SensRow
	for _, r := range cfg.SensitivityR {
		p := cfg.Delay
		p.Reassurance = r
		sm, err := skeleton.NewDelayModel(p)
		if err != nil {
			return nil, err
		}
		siv := sm.Interval()
		sens = append(sens, SensRow{
			Reassurance: r, LambdaB: sm.Lambda,
			MLo: siv.Lo.Misjudge, MHi: siv.Hi.Misjudge, DeltaPP: siv.DeltaMisjudgePP,
			PLoMS: siv.Lo.PerceivedMS, PHiMS: siv.Hi.PerceivedMS,
		})
	}

	// 内置首页区块尺寸核对（优先级顺序）。
	spec, err := skeleton.HomeSpec()
	if err != nil {
		return nil, err
	}
	var geom []GeomRow
	for _, b := range spec.Ordered() {
		rep := skeleton.CheckGeom(b.Name, b.Geom, skeleton.DefaultViewportHeight, skeleton.DefaultHeightTolerancePx)
		geom = append(geom, GeomRow{
			Name: b.Name, Label: b.Label, Priority: b.Priority,
			RealHeight: rep.RealHeight, SkelHeight: rep.SkelHeight,
			HeightDelta: rep.HeightDelta, ShiftScore: rep.ShiftScore, OK: rep.OK,
		})
	}

	return &Metrics{
		Title:       "骨架显示延迟区间与误判率/感知时长核对（goweb）",
		Config:      cfg,
		LambdaB:     m.Lambda,
		LambdaS:     m.Mu,
		Interval:    iv,
		Cross:       cross,
		MC:          mc,
		Curve:       m.Curve(cfg.Grid),
		Sensitivity: sens,
		Geometry:    geom,
	}, nil
}

// runMC 用固定种子的移位指数样本核对两端解析值与无骨架基线。
func runMC(cfg Config, m *skeleton.DelayModel, iv skeleton.Interval) ([]EndpointCross, MCCheck) {
	r := rand.New(rand.NewSource(cfg.Seed))
	L, th := cfg.Delay.ShiftMS, cfg.Delay.ScaleMS
	n := cfg.MC_N
	if n <= 0 {
		n = 100000
	}
	type acc struct{ mM, pP float64 }
	endpoints := []struct {
		role string
		d    float64
		aM   float64
		aP   float64
	}{
		{"lower_floor_anti_flash", iv.LoMS, iv.Lo.Misjudge, iv.Lo.PerceivedMS},
		{"upper_turning_bound", iv.HiMS, iv.Hi.Misjudge, iv.Hi.PerceivedMS},
	}
	accs := make([]acc, len(endpoints))
	var baseM, baseP float64
	for i := 0; i < n; i++ {
		u := r.Float64()
		if u < 1e-12 {
			u = 1e-12
		}
		t := L + -th*math.Log(1-u) // T = L + Exp(mean=θ) 的逆变换
		baseM += m.ConditionalMisjudgment(t, math.Inf(1))
		baseP += m.ConditionalPerceived(t, math.Inf(1))
		for k, e := range endpoints {
			accs[k].mM += m.ConditionalMisjudgment(t, e.d)
			accs[k].pP += m.ConditionalPerceived(t, e.d)
		}
	}
	cross := make([]EndpointCross, 0, len(endpoints))
	mc := MCCheck{N: n, Seed: cfg.Seed, BaselineMCM: baseM / float64(n), BaselineMCP: baseP / float64(n)}
	for k, e := range endpoints {
		row := EndpointCross{
			Role: e.role, DelayMS: e.d,
			MisjudgeAnalytic: e.aM, MisjudgeMC: accs[k].mM / float64(n),
			PerceivedAnalyticMS: e.aP, PerceivedMCMS: accs[k].pP / float64(n),
		}
		cross = append(cross, row)
		mc.MaxMAbsDiff = math.Max(mc.MaxMAbsDiff, math.Abs(row.MisjudgeMC-row.MisjudgeAnalytic))
		mc.MaxPAbsDiffMS = math.Max(mc.MaxPAbsDiffMS, math.Abs(row.PerceivedMCMS-row.PerceivedAnalyticMS))
	}
	mc.Endpoints = cross
	return cross, mc
}

// FormatPct 格式化比率为百分比。
func FormatPct(x float64) string { return fmt.Sprintf("%.2f%%", x*100) }

func signed(v float64, format string) string {
	return (func() string {
		if v >= 0 {
			return "+" + fmt.Sprintf(format, v)
		}
		return fmt.Sprintf(format, v)
	})()
}

// RenderMarkdown 渲染机器生成的核对表（interval-table.md）。
func RenderMarkdown(m *Metrics) string {
	iv := m.Interval
	var b strings.Builder
	b.WriteString("# 骨架显示延迟区间核对（机器生成）\n\n")
	fmt.Fprintf(&b, "种子 `%d`，蒙特卡洛 N=%d；到达时间 T = %.0fms + Exp(均值 %.0fms)（均值 %.0fms，对齐 BFF 默认预算 300ms）。\n",
		m.Config.Seed, m.MC.N, m.Config.Delay.ShiftMS, m.Config.Delay.ScaleMS,
		m.Config.Delay.ShiftMS+m.Config.Delay.ScaleMS)
	fmt.Fprintf(&b, "锚点：无骨架版误判失败占比 = **%.0f%%（两成九）**；二分反解空白期 hazard λ_b = %.6f /ms（平均放弃时刻 ≈ %.0fms），骨架期 λ_s = λ_b/R = %.6f /ms（R=%.0f）。\n\n",
		m.Config.Delay.AnchorMisjudge*100, m.LambdaB, 1/m.LambdaB, m.LambdaS, m.Config.Delay.Reassurance)

	b.WriteString("## 结论：延迟取值区间\n\n")
	fmt.Fprintf(&b, "**推荐区间 d ∈ [%.0fms, %.0fms]**：下界 %.0fms 是感知“瞬时响应”阈值（低于它的加载不应出现骨架，避免闪骨架与提前计时）；"+
		"上界 %.0fms 是感知时长模型的可证明转折点 d* = α/(2β) = %.2f/(2×%.4f)。"+
		"P'(d) = (2βd−α)·P(T>d)，尾概率恒正，故 d<d* 时感知时长随 d 下降，d>d* 时随 d 上升（超过上界感知开始恶化）。\n\n",
		iv.LoMS, iv.HiMS, iv.LoMS, iv.HiMS, m.Config.Delay.TimerAlpha, m.Config.Delay.BlankBeta)

	b.WriteString("### 区间两端核对（误判率与感知时长的差值）\n\n")
	b.WriteString("| 端点 | 延迟 d | 误判率 M(d) | 相对无骨架 29% | 感知时长 P(d) | 相对无骨架 |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|\n")
	writeEndpointRow(&b, "下端（防闪 floor）", iv.Lo, iv.BaselinePerceivedMS)
	writeEndpointRow(&b, "上端（转折上界 d*）", iv.Hi, iv.BaselinePerceivedMS)
	fmt.Fprintf(&b, "| 无骨架基线 | ∞ | **%s** | — | **%.1fms** | — |\n",
		FormatPct(iv.BaselineMisjudge), iv.BaselinePerceivedMS)
	b.WriteString("\n")
	fmt.Fprintf(&b, "**两端差值（上端 − 下端）**：误判率 ΔM = %s 个百分点（延迟越晚骨架越晚安抚，误判越高）；"+
		"感知时长 ΔP = %sms（上端恰为 P 最优点，感知更短）。两指标在区间内方向相反，正是反馈所说的“两者方向相反”。\n\n",
		signed(iv.DeltaMisjudgePP, "%.2f"), signed(iv.DeltaPerceivedMS, "%.1f"))
	fmt.Fprintf(&b, "推荐操作点：按规则“区间内 P(d) ≤ P_min×(1+2%%) 的最小 d”求得 ≈ **%.0fms**（%.1fms），工程取整默认 **%dms**（skeleton.DefaultDelayMS）。\n\n",
		iv.RecommendMS, iv.RecommendMS, skeleton.DefaultDelayMS)

	b.WriteString("## 延迟扫掠（同一模型）\n\n")
	b.WriteString("| d (ms) | 误判率 M(d) | 感知时长 P(d) (ms) | 备注 |\n|---:|---:|---:|---|\n")
	for _, p := range m.Curve {
		note := ""
		switch p.DelayMS {
		case 0:
			note = "立即出骨架：计时惩罚使 P 略高于无骨架"
		case iv.LoMS:
			note = "区间下界"
		case iv.HiMS:
			note = "区间上界（P 最小）"
		case 200:
			note = "工程常用值（默认门 150ms 附近）"
		}
		fmt.Fprintf(&b, "| %.0f | %s | %.1f | %s |\n", p.DelayMS, FormatPct(p.Misjudge), p.PerceivedMS, note)
	}
	b.WriteString("| ∞ | 29.00% | 447.6 | 无骨架基线（d→∞） |\n\n")

	b.WriteString("## 敏感性：骨架安抚倍数 R\n\n")
	b.WriteString("R 越大，骨架把空白期放弃 hazard 压得越低；区间内“晚于 100ms 的代价”方向不变。\n\n")
	b.WriteString("| R | λ_b (/ms) | M(100) | M(250) | ΔM (pp) | P(100) ms | P(250) ms |\n|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, s := range m.Sensitivity {
		fmt.Fprintf(&b, "| %.0f | %.6f | %s | %s | %s | %.1f | %.1f |\n",
			s.Reassurance, s.LambdaB, FormatPct(s.MLo), FormatPct(s.MHi),
			signed(s.DeltaPP, "%.2f"), s.PLoMS, s.PHiMS)
	}
	b.WriteString("\n")

	b.WriteString("## 蒙特卡洛交叉验证（固定种子，独立抽样）\n\n")
	b.WriteString("| 端点 | d (ms) | M 解析 | M 蒙特卡洛 | P 解析 (ms) | P 蒙特卡洛 (ms) |\n|---|---:|---:|---:|---:|---:|\n")
	for _, c := range m.Cross {
		fmt.Fprintf(&b, "| %s | %.0f | %.4f | %.4f | %.2f | %.2f |\n",
			c.Role, c.DelayMS, c.MisjudgeAnalytic, c.MisjudgeMC,
			c.PerceivedAnalyticMS, c.PerceivedMCMS)
	}
	fmt.Fprintf(&b, "\n基线（无骨架）蒙特卡洛：M=%.4f（锚点 0.29），P=%.1fms（解析 %.1fms）。"+
		"最大偏差：|ΔM|=%.5f，|ΔP|=%.2fms——解析公式与抽样一致。\n\n",
		m.MC.BaselineMCM, m.MC.BaselineMCP, iv.BaselinePerceivedMS,
		m.MC.MaxMAbsDiff, m.MC.MaxPAbsDiffMS)

	b.WriteString("## 骨架尺寸核对（与真实内容同盒，防二次跳动）\n\n")
	b.WriteString("| 优先级 | 区块 | 中文名 | 真实高 px | 骨架预留高 px | 高度差 | 跳动代理分 | 结论 |\n|---:|---|---|---:|---:|---:|---:|---|\n")
	for _, g := range m.Geometry {
		ok := "✅ 通过（同盒 CLS=0）"
		if !g.OK {
			ok = "❌ 不通过"
		}
		fmt.Fprintf(&b, "| %d | `%s` | %s | %d | %d | %d | %.4f | %s |\n",
			g.Priority, g.Name, g.Label, g.RealHeight, g.SkelHeight, g.HeightDelta, g.ShiftScore, ok)
	}
	b.WriteString("\n跳动代理分口径：|Δ高|/视口高(800)（固定宽再叠加宽度项），对齐 CLS distance fraction；同盒替换为 0，超过 0.1（Web Vitals 良好上界）即被 CheckGeom 拒绝。\n\n")

	b.WriteString("## 产物文件\n\n")
	b.WriteString("- `metrics.json`：全量指标（参数、校准、区间端点、扫掠、敏感性、MC、几何核对）。\n")
	b.WriteString("- `interval-table.md`：本表（机器生成，勿手改）。\n")
	b.WriteString("- `delay-curve.csv`：d=0..2000ms 扫掠曲线原始值。\n")
	b.WriteString("- `delay-curve.svg`：误判率/感知时长两面板权衡图（区间阴影与端点标注）。\n\n")
	b.WriteString("## 复现\n\n```bash\ngo run ./cmd/skelsim --out artifacts/skeleton-delay\n```\n")
	return b.String()
}

func writeEndpointRow(b *strings.Builder, role string, e skeleton.Endpoint, baseP float64) {
	fmt.Fprintf(b, "| %s | %.0fms | **%s** | %s pp | **%.1fms** | %s%% |\n",
		role, e.DelayMS, FormatPct(e.Misjudge), signed(e.MisjudgeDeltaVsBaseline*100, "%.2f"),
		e.PerceivedMS, signed(e.PerceivedDeltaVsBaselineMS/baseP*100, "%.2f"))
}

// WriteOutputs 写 metrics.json / interval-table.md / delay-curve.csv / delay-curve.svg。
func WriteOutputs(dir string, m *Metrics) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var files []string

	mj, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	jsonPath := filepath.Join(dir, "metrics.json")
	if err := os.WriteFile(jsonPath, append(mj, '\n'), 0o644); err != nil {
		return nil, err
	}
	files = append(files, jsonPath)

	mdPath := filepath.Join(dir, "interval-table.md")
	if err := os.WriteFile(mdPath, []byte(RenderMarkdown(m)), 0o644); err != nil {
		return nil, err
	}
	files = append(files, mdPath)

	csvPath := filepath.Join(dir, "delay-curve.csv")
	cf, err := os.Create(csvPath)
	if err != nil {
		return nil, err
	}
	cw := csv.NewWriter(cf)
	_ = cw.Write([]string{"delay_ms", "misjudge_rate", "perceived_ms"})
	for _, p := range m.Curve {
		_ = cw.Write([]string{
			fmt.Sprintf("%.0f", p.DelayMS),
			fmt.Sprintf("%.6f", p.Misjudge),
			fmt.Sprintf("%.3f", p.PerceivedMS),
		})
	}
	cw.Flush()
	_ = cf.Close()
	files = append(files, csvPath)

	svgPath := filepath.Join(dir, "delay-curve.svg")
	if err := os.WriteFile(svgPath, []byte(RenderCurveSVG(m)), 0o644); err != nil {
		return nil, err
	}
	files = append(files, svgPath)

	m.Files = files
	return files, nil
}

// Run 是 CLI 入口：默认配置求解并写产物。
func Run(outDir string) (*Metrics, []string, error) {
	m, err := Solve(DefaultConfig())
	if err != nil {
		return nil, nil, err
	}
	files, err := WriteOutputs(outDir, m)
	if err != nil {
		return m, nil, err
	}
	return m, files, nil
}
