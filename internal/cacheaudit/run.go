package cacheaudit

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"goweb/api"
	"goweb/internal/ssr"
)

// RolloutReport 是“失效 + 预热”发布演练的可序列化凭证。
type RolloutReport struct {
	FromBuild         string   `json:"from_build"`
	FromRouteVersion  string   `json:"from_route_version"`
	ToBuild           string   `json:"to_build"`
	ToRouteVersion    string   `json:"to_route_version"`
	OldTargetCount    int      `json:"old_target_count"`
	NewTargetCount    int      `json:"new_target_count"`
	OldWarmSucceeded  int      `json:"old_warm_succeeded"`
	WarmSucceeded     int      `json:"new_warm_succeeded"`
	WarmFailed        int      `json:"new_warm_failed"`
	WarmDurationMS    float64  `json:"new_warm_duration_ms"`
	WarmRenderMeanMS  float64  `json:"warm_render_mean_ms"`
	WarmRenderMaxMS   float64  `json:"warm_render_max_ms"`
	InvalidatedCount  int      `json:"invalidated_old_key_count"`
	InvalidatedKeys   []string `json:"invalidated_old_keys"`
	WarmedKeys        []string `json:"warmed_new_keys"`
	PostDeployNewHits int      `json:"post_deploy_new_keys_hit"`
	PostDeployOldGone int      `json:"post_deploy_old_keys_gone"`
	Sequence          string   `json:"recommended_sequence"`
}

// Report 是一次审计的全部结果（写入 metrics.json）。
type Report struct {
	GeneratedAt string             `json:"generated_at"`
	Title       string             `json:"title"`
	Config      Config             `json:"config"`
	Anchor      float64            `json:"anchor_stale_share"`
	Catalog     CatalogSummary     `json:"catalog"`
	Replay      *ReplayReport      `json:"replay"`
	Device      *DeviceProbeResult `json:"device_probe"`
	Route       *RouteProbeResult  `json:"route_probe"`
	Rollout     *RolloutReport     `json:"rollout"`
	Latency     *LatencyReport     `json:"latency"`
	OutputDir   string             `json:"output_dir"`
}

// CatalogSummary 记录目录的版本与规模。
type CatalogSummary struct {
	OldBuild       string `json:"old_build"`
	OldRoute       string `json:"old_route_version"`
	OldRoutes      int    `json:"old_route_count"`
	NewBuild       string `json:"new_build"`
	NewRoute       string `json:"new_route_version"`
	NewRoutes      int    `json:"new_route_count"`
	OldFingerprint string `json:"old_route_fingerprint"`
	NewFingerprint string `json:"new_route_fingerprint"`
}

// buildTargets 为某发布的全部 路由×档位 生成预热目标，渲染闭包捕获对应档位。
func buildTargets(rel Release, routes []RouteDef, r *ScreenRenderer) []ssr.WarmTarget {
	specs := AllTargets(rel, routes)
	out := make([]ssr.WarmTarget, 0, len(specs))
	for _, spec := range specs {
		spec := spec
		tier := spec.Tier()
		out = append(out, ssr.WarmTarget{
			Spec: spec,
			Render: func(trimmed ssr.Snapshot) (string, error) {
				return r.RenderTier(tier, trimmed)
			},
		})
	}
	return out
}

// RunRollout 演练完整发布：旧版 24 键已在缓存（模拟在跑的旧发布）→
// 对新版 27 键执行 Deploy（先预热、切指针、再失效旧 24 键）→ 逐项核对。
func RunRollout(cat *Catalog, newRenderer *ScreenRenderer) (*RolloutReport, *ssr.Cache, []ssr.KeySpec) {
	cache := ssr.NewCache()
	rollout := ssr.NewRollout(cache, cat.Old.Build)

	oldR, _ := NewScreenRenderer(cat.Old.Copy, nil)
	oldR.WithNav(cat.Old.Router)
	oldRoutes := cat.Routes
	newRoutes := append(append([]RouteDef{}, cat.Routes...), cat.NewRoute)

	oldTargets := buildTargets(cat.Old, oldRoutes, oldR)
	oldWarm := rollout.Warm(cat.Old.Build, oldTargets)
	rollout.SetCurrent(cat.Old.Build)

	newTargets := buildTargets(cat.New, newRoutes, newRenderer)
	res, err := rollout.Deploy(cat.New.Build, newTargets)
	if err != nil {
		panic(err)
	}

	newSpecs := AllTargets(cat.New, newRoutes)
	newHits := 0
	for _, spec := range newSpecs {
		if _, ok := cache.Get(ssr.Key(spec)); ok {
			newHits++
		}
	}
	oldGone := 0
	for _, spec := range AllTargets(cat.Old, oldRoutes) {
		if _, ok := cache.Get(ssr.Key(spec)); !ok {
			oldGone++
		}
	}

	var mean, max float64
	for _, d := range res.Warm.RenderDurations {
		ms := float64(d.Microseconds()) / 1000.0
		mean += ms
		if ms > max {
			max = ms
		}
	}
	if len(res.Warm.RenderDurations) > 0 {
		mean /= float64(len(res.Warm.RenderDurations))
	}

	return &RolloutReport{
		FromBuild: cat.Old.Build.Number, FromRouteVersion: cat.Old.Build.RouteVersion,
		ToBuild: cat.New.Build.Number, ToRouteVersion: cat.New.Build.RouteVersion,
		OldTargetCount: len(oldTargets), NewTargetCount: len(newTargets),
		OldWarmSucceeded: oldWarm.Succeeded,
		WarmSucceeded:    res.Warm.Succeeded, WarmFailed: len(res.Warm.Failed),
		WarmDurationMS:   roundN(float64(res.Warm.Duration.Microseconds())/1000.0, 2),
		WarmRenderMeanMS: roundN(mean, 3), WarmRenderMaxMS: roundN(max, 3),
		InvalidatedCount: len(res.Invalidated), InvalidatedKeys: res.Invalidated,
		WarmedKeys:        res.Warm.Keys,
		PostDeployNewHits: newHits, PostDeployOldGone: oldGone,
		Sequence: "warm-new-keys -> switch-current -> invalidate-old-keys（预热先于切流，旧键最后删）",
	}, cache, newSpecs
}

// Run 执行全部核对并把机器可读产物写入 outDir，返回报告。
func Run(outDir string, cfg Config) (*Report, error) {
	if outDir == "" {
		outDir = filepath.Join("artifacts", "cache-version")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	cat := NewCatalog()

	replay := RunReplay(cfg, cat)
	device := RunDeviceProbe(cfg, cat)
	route := RunRouteProbe(cfg, cat)

	heavy, err := NewScreenRenderer(cat.New.Copy, heavyCalls(cfg))
	if err != nil {
		return nil, err
	}
	heavy.WithNav(cat.New.Router)

	rollout, warmCache, newSpecs := RunRollout(cat, heavy)
	home := cat.Routes[0].State
	latency := MeasureLatency(cfg, warmCache, newSpecs, heavy, home)

	rep := &Report{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Title:       "SSR 缓存键构建号/路由版本/设备档位失效与预热核对（goweb）",
		Config:      cfg, Anchor: cfg.AnchorStale,
		Catalog: CatalogSummary{
			OldBuild: cat.Old.Build.Number, OldRoute: cat.Old.Build.RouteVersion,
			OldRoutes: cat.Old.Router.RouteCount(),
			NewBuild:  cat.New.Build.Number, NewRoute: cat.New.Build.RouteVersion,
			NewRoutes:      cat.New.Router.RouteCount(),
			OldFingerprint: cat.Old.Router.Fingerprint(), NewFingerprint: cat.New.Router.Fingerprint(),
		},
		Replay: replay, Device: device, Route: route, Rollout: rollout, Latency: latency,
		OutputDir: outDir,
	}

	if err := writeMetrics(filepath.Join(outDir, "metrics.json"), rep); err != nil {
		return nil, err
	}
	if err := writeStaleCSV(filepath.Join(outDir, "stale-events.csv"), replay.LegacyStale); err != nil {
		return nil, err
	}
	if err := writeTwoVersionsCSV(filepath.Join(outDir, "two-versions.csv"), cat); err != nil {
		return nil, err
	}
	if err := writeKeySetTXT(filepath.Join(outDir, "key-set.txt"), rollout); err != nil {
		return nil, err
	}
	return rep, nil
}

// heavyCalls 按配置决定延迟渲染器是否带真实下游等待。
func heavyCalls(cfg Config) []api.Call {
	if cfg.RealDataCost {
		return DataCalls()
	}
	return nil
}

func writeMetrics(path string, rep *Report) error {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func writeStaleCSV(path string, events []StaleEvent) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write([]string{"seq", "at_sec", "path", "tier", "key"}); err != nil {
		return err
	}
	for _, e := range events {
		if err := w.Write([]string{
			fmt.Sprintf("%d", e.Seq), fmt.Sprintf("%.3f", e.AtSec), e.Path, e.Tier, e.Key,
		}); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

// writeTwoVersionsCSV 摊开 8 条继承路由 × 3 档：旧无版本键 vs 新生产键。
func writeTwoVersionsCSV(path string, cat *Catalog) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"path", "tier", "legacy_key_no_build", "full_key_build_route_device", "legacy_would_serve_after_deploy", "full_serves_after_warm"})
	for _, rt := range cat.Routes {
		for _, t := range []ssr.Tier{ssr.TierMobile, ssr.TierTablet, ssr.TierDesktop} {
			legacyKey := ssr.CacheKey(rt.Path, rt.State)
			fullKey := ssr.Key(ssr.KeySpec{Build: cat.New.Build, Device: ssr.Device{Tier: t}, Path: rt.Path, Snapshot: rt.State})
			_ = w.Write([]string{rt.Path, string(t), legacyKey, fullKey, "旧构建缓存体（旧按钮文案）", "新构建预热体（新按钮文案）"})
		}
	}
	w.Flush()
	return w.Error()
}

func writeKeySetTXT(path string, r *RolloutReport) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# 必须随构建号失效的键集合核对（生成于审计运行）\n")
	fmt.Fprintf(&b, "# 旧发布: build=%s route=%s  新发布: build=%s route=%s\n", r.FromBuild, r.FromRouteVersion, r.ToBuild, r.ToRouteVersion)
	fmt.Fprintf(&b, "#\n")
	fmt.Fprintf(&b, "# [1] 发布切换时实际失效（删除）的旧键：%d 个（8 路由 × 3 设备档）\n", r.InvalidatedCount)
	for _, k := range r.InvalidatedKeys {
		b.WriteString("DEL " + k + "\n")
	}
	fmt.Fprintf(&b, "#\n")
	fmt.Fprintf(&b, "# [2] 同一次发布紧随其后预热的新键：%d 个（9 路由 × 3 设备档，成功 %d）\n", len(r.WarmedKeys), r.WarmSucceeded)
	for _, k := range r.WarmedKeys {
		b.WriteString("WARM " + k + "\n")
	}
	fmt.Fprintf(&b, "#\n")
	fmt.Fprintf(&b, "# [3] 共享缓存后端（Redis/CDN）的前缀匹配模式：\n")
	fmt.Fprintf(&b, "#   失效旧构建 : SCAN MATCH %s*  -> DEL（构建号明文前缀，覆盖该构建全部路由版本/档位/路径）\n", ssr.BuildKeyPrefix(r.FromBuild))
	fmt.Fprintf(&b, "#   新构建命名空间: %s*\n", ssr.BuildKeyPrefix(r.ToBuild))
	fmt.Fprintf(&b, "#   路由版本维度在键的 :r<route> 段；路由独立热更时按 route 索引/前缀同样隔离\n")
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// Summary 返回打印到 stdout 的人读摘要。
func Summary(r *Report) string {
	var b strings.Builder
	b.WriteString("=== SSR 缓存版本化审计 ===\n")
	b.WriteString(fmt.Sprintf("产物目录: %s\n", r.OutputDir))
	for _, p := range r.Replay.Policies {
		b.WriteString(fmt.Sprintf("  策略 %-20s 旧文案占比 %.2f%%  stale=%d/%d  hits=%d misses=%d\n",
			p.Policy, p.StaleShare*100, p.StaleRequests, p.Requests, p.Hits, p.Misses))
	}
	b.WriteString(fmt.Sprintf("校准参数 q_mean=%.2f（网格 %d 点，锚点 %.0f%%）\n", r.Replay.ChosenQMean, len(r.Replay.CalibGrid), r.Anchor*100))
	d := r.Device
	b.WriteString(fmt.Sprintf("设备探针: 三档键数=%d；旧单键跨档错发 %d/%d (%.1f%%)，全键方案错发 %d\n",
		d.DistinctKeys, d.LegacyCrossTierMismatches, d.ContaminationStreamN, d.LegacyCrossTierMismatchRate*100, d.FullCrossTierMismatches))
	for _, row := range d.Rows {
		b.WriteString(fmt.Sprintf("  %-7s feed=%d graph=%d map=%v key=%s\n", row.Tier, row.FeedCount, row.GraphCount, row.HasMapBlock, row.Key))
	}
	rt := r.Route
	b.WriteString(fmt.Sprintf("路由探针: 指纹 %s(%d条)->%s(%d条)->%s(%d条)；build-only 路由热更残留 %d/%d，全键残留 %d/%d\n",
		rt.OldFingerprint, rt.OldRouteCount, rt.NewFingerprint, rt.NewRouteCount, rt.V5Fingerprint, rt.V5RouteCount,
		rt.RouteOnlyStaleBuildOnly, rt.RouteProbeN, rt.RouteOnlyStaleFull, rt.RouteProbeN))
	ro := r.Rollout
	b.WriteString(fmt.Sprintf("发布编排: 失效旧键 %d（删除后确认消失 %d/%d）；预热新键 %d 成功 %d，耗时 %.1fms；部署后新键命中 %d/%d\n",
		ro.InvalidatedCount, ro.PostDeployOldGone, ro.OldTargetCount, ro.NewTargetCount, ro.WarmSucceeded, ro.WarmDurationMS, ro.PostDeployNewHits, ro.NewTargetCount))
	l := r.Latency
	b.WriteString(fmt.Sprintf("耗时核对: 热命中 p50=%.3fus 均值=%.3fus；冷渲染 p50=%.2fms p95=%.2fms；Δp50=%.2fms\n",
		l.WarmHitP50US, l.WarmHitMeanUS, l.ColdRenderP50MS, l.ColdRenderP95MS, l.DeltaP50MS))
	b.WriteString(fmt.Sprintf("突发 %d 请求: 只失效不预热累计冷渲染 %.1fms；失效+预热后热命中累计 %.3fms；增加量 %.1fms\n",
		l.BurstN, l.BurstColdTotalMS, l.BurstWarmTotalMS, l.BurstExtraMS))
	b.WriteString("产物: metrics.json / stale-events.csv / two-versions.csv / key-set.txt\n")
	return b.String()
}
