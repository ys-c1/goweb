package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"goweb/internal/rendersim"
	"goweb/internal/warmup"
)

// SweepRow 是固定种子下单个并发档的扫描结果。
type SweepRow struct {
	C               int     `json:"c"` // 0 表示不限量
	Label           string  `json:"label"`
	OnlineArrived   int     `json:"online_arrived"`
	OnlineTimeout   int     `json:"online_timeout"`
	TimeoutRate     float64 `json:"online_timeout_rate"`
	P95WaitSec      float64 `json:"online_p95_queue_all_sec"`
	P99WaitSec      float64 `json:"online_p99_queue_all_sec"`
	WarmMakespanSec float64 `json:"warm_makespan_sec"`
	WarmTimeout     int     `json:"warm_timeout"`
	MaxOnlineActive int     `json:"max_online_active"`
	MaxWarmActive   int     `json:"max_warm_active"`
}

// RobustRow 是多种子稳健性汇总。
type RobustRow struct {
	C               int     `json:"c"`
	MeanTimeoutRate float64 `json:"mean_timeout_rate"`
	MaxTimeoutRate  float64 `json:"max_timeout_rate"`
	WorstTimeouts   int     `json:"worst_timeouts"`
	WorstArrived    int     `json:"worst_arrived"`
	MeanWarmMakeSec float64 `json:"mean_warm_makespan_sec"`
	MaxWarmMakeSec  float64 `json:"max_warm_makespan_sec"`
	AllSeedZeroTO   bool    `json:"all_seed_zero_timeout"`
	AllWithinSLO    bool    `json:"all_within_slo_1pct"`
}

// Metrics 是一组仿真指标的规整视图。
type Metrics struct {
	Seed            int64   `json:"seed,omitempty"`
	OnlineArrived   int     `json:"online_arrived"`
	OnlineTimeout   int     `json:"online_timeout"`
	TimeoutRate     float64 `json:"timeout_rate"`
	P95WaitSec      float64 `json:"p95_queue_all_sec"`
	P99WaitSec      float64 `json:"p99_queue_all_sec"`
	WarmMakespanSec float64 `json:"warm_makespan_sec"`
	WarmTimeout     int     `json:"warm_timeout"`
	MaxWarmActive   int     `json:"max_warm_active"`
	YieldPauses     int     `json:"yield_pauses"`
}

// RobustMetrics 是多种子汇总。
type RobustMetrics struct {
	Seeds           []int64   `json:"seeds"`
	MeanTimeoutRate float64   `json:"mean_timeout_rate"`
	MaxTimeoutRate  float64   `json:"max_timeout_rate"`
	MeanWarmMakeSec float64   `json:"mean_warm_makespan_sec"`
	MaxWarmMakeSec  float64   `json:"max_warm_makespan_sec"`
	AllWithinSLO    bool      `json:"all_within_slo"`
	PerSeed         []Metrics `json:"per_seed"`
}

// EndpointCheck 是一个并发端点在两种策略下的核对结果。
type EndpointCheck struct {
	Name        string        `json:"name"`
	C           int           `json:"c"`
	CapOnly     Metrics       `json:"cap_only_headline"`
	CapYield    Metrics       `json:"cap_yield_headline"`
	RobustOnly  RobustMetrics `json:"robust_cap_only"`
	RobustYield RobustMetrics `json:"robust_cap_yield"`
}

// SpikeRow 是流量突增 + 让路核对的一行。
type SpikeRow struct {
	Name          string  `json:"name"`
	Concurrency   int     `json:"concurrency"`
	YieldEnabled  bool    `json:"yield_enabled"`
	OnlineArrived int     `json:"online_arrived"`
	OnlineTimeout int     `json:"online_timeout"`
	TimeoutRate   float64 `json:"timeout_rate"`
	P95WaitSec    float64 `json:"p95_wait_sec"`
	WarmMakespan  float64 `json:"warm_makespan_sec"`
	YieldPauses   int     `json:"yield_pauses"`
}

// PlanSummary 是清单与规划的核对摘要。
type PlanSummary struct {
	Targets      int      `json:"targets"`
	PublicPages  int      `json:"public_pages"`
	AuthPages    int      `json:"auth_pages"`
	Batches      int      `json:"batches"`
	BatchSize    int      `json:"batch_size"`
	ProtectedRts []string `json:"protected_routes"`
	HottestFirst []string `json:"hottest_first_5"`
	ColdestLast  []string `json:"coldest_last_5"`
	GroupMixed   bool     `json:"any_batch_mixes_groups"`
}

// Decision 是最终结论数字。
type Decision struct {
	BaselineHeadlineRate float64 `json:"baseline_unlimited_headline_rate"`
	BaselineHeadlineTO   int     `json:"baseline_unlimited_headline_timeouts"`
	BaselineHeadlineN    int     `json:"baseline_unlimited_online_requests"`
	BaselineSeedMeanRate float64 `json:"baseline_seed_mean_rate"`
	CLowerVerified       int     `json:"c_lower_verified"`
	CUpperDesign         int     `json:"c_upper_design"`
	CSLOBoundary         int     `json:"c_slo_boundary_empirical"`
	CZeroBoundary        int     `json:"c_zero_timeout_boundary"`
	CRecommended         int     `json:"c_recommended"`
	EndpointsMeetSLA     bool    `json:"endpoints_meet_warm_sla"`
	EndpointsMeetSLO     bool    `json:"endpoints_meet_online_slo"`
	ResumeVerified       bool    `json:"resume_verified"`
}

// ReportData 是写入 JSON 与 Markdown 的全部结果。
type ReportData struct {
	GeneratedAt time.Time         `json:"generated_at"`
	Profile     Profile           `json:"profile"`
	Plan        PlanSummary       `json:"plan"`
	Baseline    SweepRow          `json:"baseline_unlimited"`
	BaselineRob RobustMetrics     `json:"baseline_unlimited_robust"`
	Bounds      warmup.Bounds     `json:"bounds"`
	Sweep       []SweepRow        `json:"sweep_headline"`
	Robust      []RobustRow       `json:"sweep_robust"`
	Endpoints   []EndpointCheck   `json:"endpoints"`
	Spike       []SpikeRow        `json:"spike_yield"`
	Resume      *ResumeDemoResult `json:"resume"`
	Decision    Decision          `json:"decision"`
}

// Profile 记录标定参数。
type Profile struct {
	SeedHeadline    int64   `json:"seed_headline"`
	Workers         int     `json:"render_workers_W"`
	ServiceMeanSec  float64 `json:"service_mean_s"`
	ServiceCV       float64 `json:"service_cv"`
	OnlineRate      float64 `json:"online_rate_lambda"`
	HorizonSec      float64 `json:"horizon_sec"`
	QueueDeadline   float64 `json:"online_queue_deadline_D"`
	WarmPages       int     `json:"warm_pages_N"`
	WarmSLASec      float64 `json:"warm_sla_Tw"`
	OnlineSLO       float64 `json:"online_slo_timeout_p"`
	BatchSize       int     `json:"batch_size"`
	YieldWatermark  int     `json:"yield_watermark"`
	YieldResume     int     `json:"yield_resume"`
	CalibrationNote string  `json:"calibration_note"`
}

func main() {
	outDir := flag.String("out", artifactDir, "报告与 JSON 输出目录")
	spikeOnly := flag.Bool("spike", false, "只跑突增/让路对照并打印")
	flag.Parse()

	if *spikeOnly {
		rows := runSpike(buildPages())
		for _, r := range rows {
			fmt.Printf("%-22s C=%-2d yield=%-5v n=%-4d to=%-3d rate=%.4f p95=%.3f warm=%.1fs yieldPauses=%d\n",
				r.Name, r.Concurrency, r.YieldEnabled, r.OnlineArrived, r.OnlineTimeout,
				r.TimeoutRate, r.P95WaitSec, r.WarmMakespan, r.YieldPauses)
		}
		return
	}

	data, err := runVerify()
	if err != nil {
		fmt.Fprintln(os.Stderr, "verify failed:", err)
		os.Exit(1)
	}
	if err := writeOutputs(*outDir, data); err != nil {
		fmt.Fprintln(os.Stderr, "write outputs failed:", err)
		os.Exit(1)
	}
	printSummary(data)
}

func buildPages() []rendersim.PageSpec {
	targets, _, err := BuildManifest()
	if err != nil {
		panic(err)
	}
	plan, err := warmup.BuildPlan(targets, warmup.PlanOptions{BatchSize: batchSize})
	if err != nil {
		panic(err)
	}
	return plannedPages(plan)
}

func runVerify() (*ReportData, error) {
	targets, router, err := BuildManifest()
	if err != nil {
		return nil, err
	}
	plan, err := warmup.BuildPlan(targets, warmup.PlanOptions{BatchSize: batchSize})
	if err != nil {
		return nil, err
	}
	pages := plannedPages(plan)

	d := &ReportData{GeneratedAt: time.Now(), Profile: Profile{
		SeedHeadline: seedHeadline, Workers: workers, ServiceMeanSec: serviceMean,
		ServiceCV: serviceCV, OnlineRate: onlineLambda, HorizonSec: horizonSec,
		QueueDeadline: queueDeadline, WarmPages: warmPages, WarmSLASec: warmSLASec,
		OnlineSLO: sloTimeout, BatchSize: batchSize,
		YieldWatermark: yieldWatermark, YieldResume: yieldResume,
		CalibrationNote: "以事故实测不限量超时率 19% 为锚点，固定种子 20261208 下复现 19.3%；参数为小型 SSR 渲染服务的典型量级。",
	}}

	// ---- 规划摘要 ----
	pub, auth := 0, 0
	for _, t := range targets {
		switch t.Group {
		case warmup.GroupPublic:
			pub++
		case warmup.GroupAuth:
			auth++
		}
	}
	mixed := false
	for _, b := range plan.Batches {
		for _, t := range b.Targets {
			if t.Group != b.Group {
				mixed = true
			}
		}
	}
	hot := []string{}
	cold := []string{}
	for i := 0; i < 5 && i < len(plan.Ordered); i++ {
		hot = append(hot, plan.Ordered[i].Path)
	}
	for i := len(plan.Ordered) - 5; i < len(plan.Ordered); i++ {
		cold = append(cold, plan.Ordered[i].Path)
	}
	d.Plan = PlanSummary{
		Targets: len(targets), PublicPages: pub, AuthPages: auth, Batches: len(plan.Batches),
		BatchSize: batchSize, ProtectedRts: router.ProtectedPatterns(),
		HottestFirst: hot, ColdestLast: cold, GroupMixed: mixed,
	}

	// ---- 事故版基线：不限量、不让路，headline 种子 + 多种子 ----
	d.Baseline = toSweepRow(0, simCfg(seedHeadline, 0, false, nil, pages))
	d.BaselineRob = robustMetricsFor(0, false, nil, pages)

	// ---- 解析上下限 ----
	d.Bounds = warmup.DeriveBounds(warmup.BoundsInput{
		Pages: warmPages, ServiceSec: serviceMean, Workers: workers, OnlineRate: onlineLambda,
		WarmDeadlineSec: warmSLASec, OnlineSLO: sloTimeout, OnlineQueueDeadlineSec: queueDeadline,
	})

	// ---- 并发扫描（headline 种子，C=1..24 + 32；0=不限量已在基线）----
	grid := make([]int, 0, 26)
	for c := 1; c <= 24; c++ {
		grid = append(grid, c)
	}
	grid = append(grid, 32)
	d.Sweep = make([]SweepRow, 0, len(grid)+1)
	d.Sweep = append(d.Sweep, d.Baseline)
	for _, c := range grid {
		d.Sweep = append(d.Sweep, toSweepRow(c, simCfg(seedHeadline, c, false, nil, pages)))
	}

	// ---- 多种子稳健扫描 ----
	d.Robust = make([]RobustRow, 0, len(grid))
	for _, c := range grid {
		rm := robustMetricsFor(c, false, nil, pages)
		row := RobustRow{C: c, MeanTimeoutRate: rm.MeanTimeoutRate, MaxTimeoutRate: rm.MaxTimeoutRate,
			MeanWarmMakeSec: rm.MeanWarmMakeSec, MaxWarmMakeSec: rm.MaxWarmMakeSec,
			AllWithinSLO: rm.AllWithinSLO}
		for _, m := range rm.PerSeed {
			if m.TimeoutRate > row.MaxTimeoutRate || m.OnlineTimeout > row.WorstTimeouts {
				row.WorstTimeouts = m.OnlineTimeout
				row.WorstArrived = m.OnlineArrived
			}
		}
		row.AllSeedZeroTO = row.MaxTimeoutRate == 0
		d.Robust = append(d.Robust, row)
	}

	// ---- 端点判定 ----
	cLo := 0
	for _, row := range d.Sweep {
		if row.C >= 1 && row.WarmMakespanSec <= warmSLASec {
			cLo = row.C
			break // 扫描按 C 升序，第一个达标即下限
		}
	}
	cSLO := 0
	cZero := 0
	for _, row := range d.Robust {
		if row.AllWithinSLO {
			cSLO = row.C
		}
		if row.AllSeedZeroTO {
			cZero = row.C
		}
	}
	cHi := d.Bounds.Upper // 解析安全上限（含 β 裕度），与扫描互校
	if cHi > cSLO && cSLO > 0 {
		cHi = cSLO // 不越过实证 SLO 边界
	}
	cRec := d.Bounds.Recommended
	if cRec < cLo {
		cRec = cLo
	}
	if cRec > cHi {
		cRec = cHi
	}

	// ---- 两端 + 推荐点核对（cap-only 与 cap+yield 两种策略）----
	endpointDefs := []struct {
		name string
		c    int
	}{
		{"下限 C_lo（时效端点）", cLo},
		{"推荐 C_rec", cRec},
		{"上限 C_hi（SLO 裕度端点）", cHi},
	}
	d.Endpoints = make([]EndpointCheck, 0, len(endpointDefs))
	for _, e := range endpointDefs {
		d.Endpoints = append(d.Endpoints, EndpointCheck{
			Name:        e.name,
			C:           e.c,
			CapOnly:     headlineMetrics(e.c, false, nil, pages),
			CapYield:    headlineMetrics(e.c, true, nil, pages),
			RobustOnly:  robustMetricsFor(e.c, false, nil, pages),
			RobustYield: robustMetricsFor(e.c, true, nil, pages),
		})
	}

	// ---- 突增 + 让路核对 ----
	d.Spike = runSpike(pages)

	// ---- 断点续做真实 Runner 演示 ----
	resume, err := RunResumeDemo(artifactDir)
	if err != nil {
		return nil, fmt.Errorf("resume demo: %w", err)
	}
	d.Resume = resume

	// ---- 结论 ----
	baseRob := d.BaselineRob
	endpointsMeetSLA := true
	endpointsMeetSLO := true
	for _, ec := range d.Endpoints {
		if ec.CapOnly.WarmMakespanSec > warmSLASec || ec.CapYield.WarmMakespanSec > warmSLASec {
			endpointsMeetSLA = false
		}
		if ec.RobustOnly.MaxTimeoutRate > sloTimeout || ec.RobustYield.MaxTimeoutRate > sloTimeout {
			endpointsMeetSLO = false
		}
	}
	d.Decision = Decision{
		BaselineHeadlineRate: d.Baseline.TimeoutRate,
		BaselineHeadlineTO:   d.Baseline.OnlineTimeout,
		BaselineHeadlineN:    d.Baseline.OnlineArrived,
		BaselineSeedMeanRate: baseRob.MeanTimeoutRate,
		CLowerVerified:       cLo,
		CUpperDesign:         cHi,
		CSLOBoundary:         cSLO,
		CZeroBoundary:        cZero,
		CRecommended:         cRec,
		EndpointsMeetSLA:     endpointsMeetSLA,
		EndpointsMeetSLO:     endpointsMeetSLO,
		ResumeVerified:       resume.NoRedoDone && resume.AllRecovered,
	}

	// ---- 硬性自检：标定锚点与关键不变量 ----
	if d.Baseline.TimeoutRate < 0.15 || d.Baseline.TimeoutRate > 0.23 {
		return nil, fmt.Errorf("基线未复现 ~19%%：headline rate=%.4f", d.Baseline.TimeoutRate)
	}
	if d.Plan.GroupMixed {
		return nil, fmt.Errorf("存在跨分组批次")
	}
	if cLo <= 0 || cHi <= 0 || cLo > cHi {
		return nil, fmt.Errorf("端点区间异常 cLo=%d cHi=%d", cLo, cHi)
	}
	if !d.Decision.ResumeVerified {
		return nil, fmt.Errorf("断点续做演示未通过")
	}
	return d, nil
}

// toSweepRow 跑一次 headline 仿真并转成扫描行。
func toSweepRow(c int, cfg rendersim.Config) SweepRow {
	r := rendersim.Run(cfg)
	label := fmt.Sprintf("%d", c)
	if c == 0 {
		label = "∞(不限量)"
	}
	return SweepRow{
		C: c, Label: label, OnlineArrived: r.OnlineArrived, OnlineTimeout: r.OnlineTimeout,
		TimeoutRate: r.OnlineTimeoutRate, P95WaitSec: r.OnlineQueueP95All, P99WaitSec: r.OnlineQueueP99All,
		WarmMakespanSec: r.WarmMakespan, WarmTimeout: r.WarmTimeout,
		MaxOnlineActive: r.MaxOnlineActive, MaxWarmActive: r.MaxWarmActive,
	}
}

func toMetrics(seed int64, r *rendersim.Result) Metrics {
	return Metrics{
		Seed: seed, OnlineArrived: r.OnlineArrived, OnlineTimeout: r.OnlineTimeout,
		TimeoutRate: r.OnlineTimeoutRate, P95WaitSec: r.OnlineQueueP95All, P99WaitSec: r.OnlineQueueP99All,
		WarmMakespanSec: r.WarmMakespan, WarmTimeout: r.WarmTimeout,
		MaxWarmActive: r.MaxWarmActive, YieldPauses: r.YieldPauses,
	}
}

func headlineMetrics(c int, yieldOn bool, bursts []rendersim.Burst, pages []rendersim.PageSpec) Metrics {
	r := rendersim.Run(simCfg(seedHeadline, c, yieldOn, bursts, pages))
	return toMetrics(seedHeadline, r)
}

func robustMetricsFor(c int, yieldOn bool, bursts []rendersim.Burst, pages []rendersim.PageSpec) RobustMetrics {
	rm := RobustMetrics{Seeds: append([]int64(nil), robustnessSeeds...)}
	var sumRate, sumMake float64
	for _, sd := range robustnessSeeds {
		r := rendersim.Run(simCfg(sd, c, yieldOn, bursts, pages))
		m := toMetrics(sd, r)
		rm.PerSeed = append(rm.PerSeed, m)
		sumRate += m.TimeoutRate
		sumMake += m.WarmMakespanSec
		if m.TimeoutRate > rm.MaxTimeoutRate {
			rm.MaxTimeoutRate = m.TimeoutRate
		}
		if m.WarmMakespanSec > rm.MaxWarmMakeSec {
			rm.MaxWarmMakeSec = m.WarmMakespanSec
		}
	}
	rm.MeanTimeoutRate = sumRate / float64(len(robustnessSeeds))
	rm.MeanWarmMakeSec = sumMake / float64(len(robustnessSeeds))
	rm.AllWithinSLO = rm.MaxTimeoutRate <= sloTimeout
	return rm
}

// runSpike 构造发布后流量突增窗口，对照 C=6 下不让路/让路（以及不限量参照）。
// 突增剖面经过网格标定：线上自身负载在容量内，但与预热争抢时纯限量会破 1% SLO，
// 让路后可归零且预热仍在 T_w 内完成（见 cmd/explore spikegrid 的选参过程）。
func runSpike(pages []rendersim.PageSpec) []SpikeRow {
	bursts := []rendersim.Burst{{Start: 6, End: 18, Rate: 10}} // t=6..18s 额外 +10 req/s
	defs := []struct {
		name    string
		c       int
		yieldOn bool
		bursts  []rendersim.Burst
	}{
		{"C=6 常规流量(无突增)", 6, false, nil},
		{"C=6 突增 不让路", 6, false, bursts},
		{"C=6 突增 让路(watermark=8)", 6, true, bursts},
		{"C=∞ 突增 不限量(事故再现)", 0, false, bursts},
	}
	rows := make([]SpikeRow, 0, len(defs))
	for _, df := range defs {
		r := rendersim.Run(simCfg(seedHeadline, df.c, df.yieldOn, df.bursts, pages))
		rows = append(rows, SpikeRow{
			Name: df.name, Concurrency: df.c, YieldEnabled: df.yieldOn,
			OnlineArrived: r.OnlineArrived, OnlineTimeout: r.OnlineTimeout,
			TimeoutRate: r.OnlineTimeoutRate, P95WaitSec: r.OnlineQueueP95All,
			WarmMakespan: r.WarmMakespan, YieldPauses: r.YieldPauses,
		})
	}
	return rows
}

func writeOutputs(outDir string, d *ReportData) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	jsonRaw, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	jsonPath := filepath.Join(outDir, "warmup-results.json")
	if err := os.WriteFile(jsonPath, jsonRaw, 0o644); err != nil {
		return err
	}
	md := renderMarkdown(d)
	mdPath := filepath.Join(outDir, "warmup-report.md")
	if err := os.WriteFile(mdPath, []byte(md), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s\nwrote %s\n", jsonPath, mdPath)
	return nil
}

func printSummary(d *ReportData) {
	dec := d.Decision
	fmt.Println(strings.Repeat("=", 72))
	fmt.Printf("事故版不限量 C=∞：线上超时 %d/%d = %.2f%%（多种子均值 %.2f%%，事故实测锚点 19%%）\n",
		dec.BaselineHeadlineTO, dec.BaselineHeadlineN, dec.BaselineHeadlineRate*100, dec.BaselineSeedMeanRate*100)
	fmt.Printf("解析区间：C_min=%d  C_max=%d  C_rec=%d（可行=%v）\n",
		d.Bounds.Lower, d.Bounds.Upper, d.Bounds.Recommended, d.Bounds.Feasible)
	fmt.Printf("实证端点：C_lo=%d（预热≤%.0fs）  SLO 边界 C≈%d（1%%）  零超时边界 C=%d  设计上限 C_hi=%d  推荐 C=%d\n",
		dec.CLowerVerified, warmSLASec, dec.CSLOBoundary, dec.CZeroBoundary, dec.CUpperDesign, dec.CRecommended)
	for _, ec := range d.Endpoints {
		fmt.Printf("  核对 %-16s C=%-2d | cap-only 预热 %5.1fs 超时 %.2f%% | cap+yield 预热 %5.1fs 超时 %.2f%% | 多种子最大超时 %.2f%%\n",
			ec.Name, ec.C, ec.CapOnly.WarmMakespanSec, ec.CapOnly.TimeoutRate*100,
			ec.CapYield.WarmMakespanSec, ec.CapYield.TimeoutRate*100,
			ec.RobustYield.MaxTimeoutRate*100)
	}
	fmt.Printf("断点续做：noRedo=%v allRecovered=%v\n", d.Resume.NoRedoDone, d.Resume.AllRecovered)
	fmt.Println(strings.Repeat("=", 72))
}
