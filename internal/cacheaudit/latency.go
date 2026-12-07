package cacheaudit

import (
	"sort"
	"time"

	"goweb/internal/ssr"
)

// LatencyReport 是失效后首屏耗时增加量的实测结果。
type LatencyReport struct {
	WarmHitSamples   int     `json:"warm_hit_samples"`
	WarmHitMeanUS    float64 `json:"warm_hit_mean_us"`
	WarmHitP50US     float64 `json:"warm_hit_p50_us"`
	WarmHitP95US     float64 `json:"warm_hit_p95_us"`
	KeyComputeMeanUS float64 `json:"key_compute_mean_us"`
	ColdRenderN      int     `json:"cold_render_n"`
	ColdRenderMeanMS float64 `json:"cold_render_mean_ms"`
	ColdRenderP50MS  float64 `json:"cold_render_p50_ms"`
	ColdRenderP95MS  float64 `json:"cold_render_p95_ms"`
	ColdRenderMaxMS  float64 `json:"cold_render_max_ms"`
	DeltaP50MS       float64 `json:"delta_cold_p50_minus_warm_ms"`
	BurstN           int     `json:"burst_n"`
	BurstColdTotalMS float64 `json:"burst_cold_total_ms"`
	BurstWarmTotalMS float64 `json:"burst_warm_total_ms"`
	BurstExtraMS     float64 `json:"burst_extra_cold_vs_warm_ms"`
	DataCallWallMS   int     `json:"data_call_slowest_ms"`
	Note             string  `json:"note"`
}

func percentileUS(ds []time.Duration, p float64) float64 {
	if len(ds) == 0 {
		return 0
	}
	cp := make([]time.Duration, len(ds))
	copy(cp, ds)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(float64(len(cp)-1) * p)
	return float64(cp[idx].Microseconds())
}

func percentileMS(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	cp := make([]float64, len(xs))
	copy(cp, xs)
	sort.Float64s(cp)
	idx := int(float64(len(cp)-1) * p)
	return cp[idx]
}

// MeasureLatency 实测三条路径：
//   - 热命中：版本化键计算 + 缓存读取（预热后的正式读路径）；
//   - 键计算：ssr.Key 本身的开销；
//   - 冷渲染：未命中时真实 api.App.Render + 四路 BFF 并发聚合（含确定性 sleep）。
//
// 突发段对比同一批 N 个首屏请求在“全部冷渲染（只失效不预热）”与
// “全部热命中（失效即预热）”下的总耗时差。
func MeasureLatency(cfg Config, warm *ssr.Cache, specs []ssr.KeySpec, heavy *ScreenRenderer, home ssr.Snapshot) *LatencyReport {
	const hitN = 300
	hitDurs := make([]time.Duration, 0, hitN)
	for i := 0; i < hitN; i++ {
		spec := specs[i%len(specs)]
		start := time.Now()
		_, _ = warm.GetSpec(spec)
		hitDurs = append(hitDurs, time.Since(start))
	}
	hitMean := time.Duration(0)
	for _, d := range hitDurs {
		hitMean += d
	}
	hitMeanUS := float64(hitMean.Microseconds()) / float64(len(hitDurs))

	const keyN = 2000
	keyTotal := time.Duration(0)
	for i := 0; i < keyN; i++ {
		start := time.Now()
		_ = ssr.Key(specs[0])
		keyTotal += time.Since(start)
	}
	keyMeanUS := float64(keyTotal.Microseconds()) / float64(keyN)

	cold := make([]float64, 0, cfg.LatencySamples)
	for i := 0; i < cfg.LatencySamples; i++ {
		start := time.Now()
		if _, err := heavy.RenderTier(ssr.TierDesktop, ssr.ProfileFor(ssr.TierDesktop).Trim(home)); err != nil {
			panic(err)
		}
		cold = append(cold, float64(time.Since(start).Microseconds())/1000.0)
	}
	coldMean := 0.0
	coldMax := 0.0
	for _, x := range cold {
		coldMean += x
		if x > coldMax {
			coldMax = x
		}
	}
	coldMean /= float64(len(cold))
	coldP50 := percentileMS(cold, 0.50)
	coldP95 := percentileMS(cold, 0.95)
	warmP50MS := percentileUS(hitDurs, 0.50) / 1000.0

	burstCold := 0.0
	for i := 0; i < cfg.BurstN; i++ {
		start := time.Now()
		if _, err := heavy.RenderTier(ssr.TierDesktop, ssr.ProfileFor(ssr.TierDesktop).Trim(home)); err != nil {
			panic(err)
		}
		burstCold += float64(time.Since(start).Microseconds()) / 1000.0
	}
	burstWarm := time.Duration(0)
	for i := 0; i < cfg.BurstN; i++ {
		spec := specs[i%len(specs)]
		start := time.Now()
		_, _ = warm.GetSpec(spec)
		burstWarm += time.Since(start)
	}
	burstWarmMS := float64(burstWarm.Microseconds()) / 1000.0

	return &LatencyReport{
		WarmHitSamples: hitN,
		WarmHitMeanUS:  roundN(hitMeanUS, 3), WarmHitP50US: roundN(percentileUS(hitDurs, 0.50), 3),
		WarmHitP95US:     roundN(percentileUS(hitDurs, 0.95), 3),
		KeyComputeMeanUS: roundN(keyMeanUS, 3),
		ColdRenderN:      cfg.LatencySamples,
		ColdRenderMeanMS: roundN(coldMean, 3), ColdRenderP50MS: roundN(coldP50, 3),
		ColdRenderP95MS: roundN(coldP95, 3), ColdRenderMaxMS: roundN(coldMax, 3),
		DeltaP50MS:       roundN(coldP50-warmP50MS, 3),
		BurstN:           cfg.BurstN,
		BurstColdTotalMS: roundN(burstCold, 2), BurstWarmTotalMS: roundN(burstWarmMS, 3),
		BurstExtraMS:   roundN(burstCold-burstWarmMS, 2),
		DataCallWallMS: 45,
		Note:           "冷渲染含 6/18/32/45ms 四路 BFF 并发聚合（预算 300ms，墙钟≈最慢路 45ms）与真实 tmpl 渲染；热命中含版本化键计算。数值为本机 WSL2 实测，随宿主负载波动，量级与 Δ 结论稳定",
	}
}

func roundN(x float64, n int) float64 {
	pow := 1.0
	for i := 0; i < n; i++ {
		pow *= 10
	}
	return float64(int64(x*pow+0.5)) / pow
}
