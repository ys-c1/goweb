package cacheaudit

import (
	"math/rand"
	"sort"
	"time"

	"goweb/internal/ssr"
)

// deployBase 是回放的发布时刻（固定值，保证时间线可复现）。
var deployBase = time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)

// Config 控制审计回放规模与测量次数。零值不可直接用，请用 DefaultConfig。
type Config struct {
	Seed           int64   // 固定随机种子
	N              int     // 回放请求数
	WindowSec      int     // 发布后观测窗口（秒）
	TTLSec         int     // 旧缓存条目 TTL（秒）
	AnchorStale    float64 // 题给旧文案占比锚点（0.35）
	CalibSteps     int     // 驻留参数校准网格点数
	LatencySamples int     // 冷渲染耗时样本数
	BurstN         int     // 突发首屏请求数（耗时核对）
	RealDataCost   bool    // 延迟测量是否带真实 BFF sleep
	DeviceProbeN   int     // 设备污染回放请求数
	RouteProbeN    int     // 路由热更探针请求数
}

// DefaultConfig 是报告数字对应的配置（固定种子，可一键复现）。
func DefaultConfig() Config {
	return Config{
		Seed: 20261208, N: 20000, WindowSec: 1800, TTLSec: 720,
		AnchorStale: 0.35, CalibSteps: 51, LatencySamples: 31,
		BurstN: 60, RealDataCost: true, DeviceProbeN: 600, RouteProbeN: 100,
	}
}

// Request 是回放中的一个首屏请求。
type Request struct {
	Seq  int
	At   time.Duration // 相对发布时刻的到达偏移
	Path string
	Tier ssr.Tier
}

// Policy 标识一种缓存键方案（消融对照）。
type Policy string

const (
	PolicyLegacy     Policy = "legacy_no_build" // 旧键：ssr.CacheKey(path,state)，无版本维度
	PolicyBuildOnly  Policy = "key_build_only"  // 仅加构建号
	PolicyBuildRoute Policy = "key_build_route" // 构建号 + 路由版本
	PolicyFull       Policy = "full_versioned"  // 生产键：构建号+路由版本+设备档位+裁剪状态
)

// PolicyMeta 是策略的人类可读说明（写入 metrics）。
func PolicyMeta(p Policy) (formula string, dims []string) {
	switch p {
	case PolicyLegacy:
		return "ssr.CacheKey(path, Encode(全量Snapshot)) = sha1 前16位", []string{"path", "state"}
	case PolicyBuildOnly:
		return "CanonicalHash(schema, build, path, state)[:32]", []string{"build", "path", "state"}
	case PolicyBuildRoute:
		return "CanonicalHash(schema, build, route, path, state)[:32]", []string{"build", "route", "path", "state"}
	case PolicyFull:
		return "ssr.Key(KeySpec) = ssr:v2:b..:r..:d..:p<hash>:h<hash>", []string{"build", "route", "device", "path", "trimmed-state"}
	}
	return "", nil
}

// policyKey 计算某策略在某个发布身份下的键。
// PolicyFull 直接调用生产 ssr.Key；其余消融策略共用 ssr.CanonicalHash 编码。
func policyKey(p Policy, rel Release, req Request, state ssr.Snapshot) string {
	switch p {
	case PolicyLegacy:
		return ssr.CacheKey(req.Path, state)
	case PolicyBuildOnly:
		return "abl:build:" + ssr.CanonicalHash(
			ssr.Part{Name: "schema", Value: "ablation-v1"},
			ssr.Part{Name: "build", Value: rel.Build.Number},
			ssr.Part{Name: "path", Value: req.Path},
			ssr.Part{Name: "state", Value: ssr.Encode(state)},
		)[:32]
	case PolicyBuildRoute:
		return "abl:build-route:" + ssr.CanonicalHash(
			ssr.Part{Name: "schema", Value: "ablation-v1"},
			ssr.Part{Name: "build", Value: rel.Build.Number},
			ssr.Part{Name: "route", Value: rel.Build.RouteVersion},
			ssr.Part{Name: "path", Value: req.Path},
			ssr.Part{Name: "state", Value: ssr.Encode(state)},
		)[:32]
	case PolicyFull:
		return ssr.Key(ssr.KeySpec{
			Build:    rel.Build,
			Device:   ssr.Device{Tier: req.Tier},
			Path:     req.Path,
			Snapshot: state,
		})
	}
	return ""
}

type virtualClock struct{ t time.Time }

func (c *virtualClock) Now() time.Time          { return c.t }
func (c *virtualClock) Set(t time.Time)         { c.t = t }
func (c *virtualClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

// StaleEvent 记录一条被旧文案命中的回放请求（出错表）。
type StaleEvent struct {
	Seq   int     `json:"seq" csv:"seq"`
	AtSec float64 `json:"at_sec" csv:"at_sec"`
	Path  string  `json:"path" csv:"path"`
	Tier  string  `json:"tier" csv:"tier"`
	Key   string  `json:"key" csv:"key"`
}

// PolicyResult 是一个键方案在同一回放场景下的结果。
type PolicyResult struct {
	Policy        string       `json:"policy"`
	KeyFormula    string       `json:"key_formula"`
	Dimensions    []string     `json:"dimensions"`
	SeededKeys    int          `json:"seeded_keys"`
	Requests      int          `json:"requests"`
	Hits          int64        `json:"cache_hits"`
	Misses        int64        `json:"cache_misses"`
	StaleRequests int          `json:"stale_requests"`
	StaleShare    float64      `json:"stale_share"`
	NewCopyServe  int          `json:"new_copy_served"`
	Note          string       `json:"note,omitempty"`
	StaleEvents   []StaleEvent `json:"-"`
}

// CalibPoint 是校准网格上的一个点。
type CalibPoint struct {
	QMean      float64 `json:"q_mean"`
	StaleShare float64 `json:"stale_share"`
}

// Stream 是固定种子生成并按到达时间排序的请求流。
func generateStream(cfg Config, cat *Catalog) []Request {
	rng := rand.New(rand.NewSource(cfg.Seed))
	weights := make([]float64, len(cat.Routes))
	total := 0.0
	for i, rt := range cat.Routes {
		weights[i] = rt.Weight
		total += rt.Weight
	}
	reqs := make([]Request, cfg.N)
	window := time.Duration(cfg.WindowSec) * time.Second
	for i := range reqs {
		// 按热度权重抽路由
		x := rng.Float64() * total
		idx := 0
		for j, w := range weights {
			x -= w
			if x <= 0 {
				idx = j
				break
			}
		}
		// 按档位占比抽设备
		ty := rng.Float64()
		tier := ssr.TierDesktop
		acc := 0.0
		for _, m := range TierMix {
			acc += m.Weight
			if ty <= acc {
				tier = m.Tier
				break
			}
		}
		reqs[i] = Request{
			Seq:  i,
			At:   time.Duration(rng.Int63n(int64(window))),
			Path: cat.Routes[idx].Path,
			Tier: tier,
		}
	}
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].At < reqs[j].At })
	return reqs
}

// residencyQs 给每条旧路由生成“发布时刻旧条目剩余 TTL 比例” q∈(0,1]。
// qMean 是校准参数：越大表示发布时旧缓存越热、存活越久。
func residencyQs(routes []RouteDef, qMean float64, seed int64) map[string]float64 {
	rng := rand.New(rand.NewSource(seed + 7))
	m := make(map[string]float64, len(routes))
	for _, rt := range routes {
		q := qMean + (rng.Float64()-0.5)*0.30
		if q < 0.05 {
			q = 0.05
		}
		if q > 1 {
			q = 1
		}
		m[rt.Path] = q
	}
	return m
}

func stateOf(cat *Catalog, path string) ssr.Snapshot {
	rt, ok := cat.RouteByPath(path)
	if !ok {
		return ssr.Snapshot{}
	}
	return rt.State
}

// fastRenderers 构造回放用的无数据等待渲染器（文案/路由真实，模板真实）。
func fastRenderers(cat *Catalog) (oldR, newR *ScreenRenderer) {
	oldR, _ = NewScreenRenderer(cat.Old.Copy, nil)
	oldR.WithNav(cat.Old.Router)
	newR, _ = NewScreenRenderer(cat.New.Copy, nil)
	newR.WithNav(cat.New.Router)
	return
}

// runLegacyReplay 复现“无构建号键 + 不失效”的事故时间线：
// 旧条目按 q 表在发布后陆续过期；过期前的命中全部回放旧文案。
func runLegacyReplay(cfg Config, stream []Request, cat *Catalog, qMean float64) PolicyResult {
	oldR, newR := fastRenderers(cat)
	clock := &virtualClock{t: deployBase}
	cache := ssr.NewCacheWithOptions(ssr.CacheOptions{
		TTL: time.Duration(cfg.TTLSec) * time.Second, Now: clock.Now,
	})
	qs := residencyQs(cat.Routes, qMean, cfg.Seed)

	seeded := 0
	for _, rt := range cat.Routes {
		q := qs[rt.Path]
		exp := deployBase.Add(time.Duration(q*float64(cfg.TTLSec)) * time.Second)
		body, err := oldR.RenderTier(ssr.TierDesktop, rt.State)
		if err != nil {
			panic(err)
		}
		key := ssr.CacheKey(rt.Path, rt.State)
		cache.Seed(key, body, ssr.KeyMeta{Build: cat.Old.Build, Tier: ssr.TierDesktop, Path: rt.Path}, exp)
		seeded++
	}

	res := PolicyResult{Policy: string(PolicyLegacy), Requests: len(stream), SeededKeys: seeded, StaleEvents: []StaleEvent{}}
	formula, dims := PolicyMeta(PolicyLegacy)
	res.KeyFormula, res.Dimensions = formula, dims

	oldLabel, newLabel := cat.Old.Copy.ButtonLabel, cat.New.Copy.ButtonLabel
	for _, req := range stream {
		clock.Set(deployBase.Add(req.At))
		state := stateOf(cat, req.Path)
		key := ssr.CacheKey(req.Path, state)
		body, ok := cache.Get(key)
		if !ok {
			trimmed := ssr.ProfileFor(req.Tier).Trim(state)
			b, err := newR.RenderTier(req.Tier, trimmed)
			if err != nil {
				panic(err)
			}
			body = b
			cache.SetKey(key, body, ssr.KeyMeta{Build: cat.New.Build, Tier: req.Tier, Path: req.Path})
		}
		switch ServedCopyVersion(body, oldLabel, newLabel) {
		case "old":
			res.StaleRequests++
			res.StaleEvents = append(res.StaleEvents, StaleEvent{
				Seq: req.Seq, AtSec: req.At.Seconds(), Path: req.Path, Tier: string(req.Tier), Key: key,
			})
		case "new":
			res.NewCopyServe++
		}
	}
	st := cache.Stats()
	res.Hits, res.Misses = st.Hits, st.Misses
	res.StaleShare = float64(res.StaleRequests) / float64(res.Requests)
	res.Note = "旧键不含构建号：发布后旧条目未显式失效，TTL 内命中即旧文案；qMean 为发布时旧条目剩余 TTL 比例均值参数"
	return res
}

// runVersionedReplay 在同一请求流上跑版本化键方案：旧发布键空间被新维度隔离，
// 新键在无预热时全部未命中（量化“不预热的冷启动量”），渲染后即新文案。
func runVersionedReplay(p Policy, cfg Config, stream []Request, cat *Catalog) PolicyResult {
	oldR, newR := fastRenderers(cat)
	clock := &virtualClock{t: deployBase}
	cache := ssr.NewCacheWithOptions(ssr.CacheOptions{
		TTL: time.Duration(cfg.TTLSec) * time.Second, Now: clock.Now,
	})
	qs := residencyQs(cat.Routes, 0.87, cfg.Seed) // 与校准后的驻留结构同口径

	seeded := 0
	seedOne := func(rel Release, req Request, state ssr.Snapshot, tier ssr.Tier) {
		key := policyKey(p, rel, req, state)
		exp := deployBase.Add(time.Duration(qs[req.Path]*float64(cfg.TTLSec)) * time.Second)
		trimmed := ssr.ProfileFor(tier).Trim(state)
		body, err := oldR.RenderTier(tier, trimmed)
		if err != nil {
			panic(err)
		}
		cache.Seed(key, body, ssr.KeyMeta{Build: rel.Build, Tier: tier, Path: req.Path}, exp)
		seeded++
	}
	for _, rt := range cat.Routes {
		if p == PolicyFull {
			for _, t := range []ssr.Tier{ssr.TierMobile, ssr.TierTablet, ssr.TierDesktop} {
				seedOne(cat.Old, Request{Path: rt.Path, Tier: t}, rt.State, t)
			}
		} else {
			seedOne(cat.Old, Request{Path: rt.Path, Tier: ssr.TierDesktop}, rt.State, ssr.TierDesktop)
		}
	}

	res := PolicyResult{Policy: string(p), Requests: len(stream), SeededKeys: seeded, StaleEvents: []StaleEvent{}}
	formula, dims := PolicyMeta(p)
	res.KeyFormula, res.Dimensions = formula, dims

	oldLabel, newLabel := cat.Old.Copy.ButtonLabel, cat.New.Copy.ButtonLabel
	for _, req := range stream {
		clock.Set(deployBase.Add(req.At))
		state := stateOf(cat, req.Path)
		key := policyKey(p, cat.New, req, state)
		body, ok := cache.Get(key)
		if !ok {
			trimmed := ssr.ProfileFor(req.Tier).Trim(state)
			b, err := newR.RenderTier(req.Tier, trimmed)
			if err != nil {
				panic(err)
			}
			body = b
			cache.SetKey(key, body, ssr.KeyMeta{Build: cat.New.Build, Tier: req.Tier, Path: req.Path})
		}
		switch ServedCopyVersion(body, oldLabel, newLabel) {
		case "old":
			res.StaleRequests++
		case "new":
			res.NewCopyServe++
		}
	}
	st := cache.Stats()
	res.Hits, res.Misses = st.Hits, st.Misses
	res.StaleShare = float64(res.StaleRequests) / float64(res.Requests)
	switch p {
	case PolicyBuildOnly:
		res.Note = "构建号已入键：文案换版不再串旧；但键中无路由版本、无设备档位（见路由/设备探针的残余缺口）"
	case PolicyBuildRoute:
		res.Note = "构建号+路由版本入键：路由换版也隔离；但未按设备档位裁剪，跨档共享同一状态"
	case PolicyFull:
		res.Note = "生产键：构建号+路由版本+设备档位+裁剪后状态，旧命名空间完全不可命中；未预热时首波为冷miss，由 Rollout 预热消除"
	}
	return res
}

// Calibration 结果：校准参数、网格与最终各策略结果。
type ReplayReport struct {
	AnchorStale float64        `json:"anchor_stale_share"`
	ChosenQMean float64        `json:"chosen_q_mean"`
	CalibGrid   []CalibPoint   `json:"calibration_grid"`
	StreamN     int            `json:"stream_n"`
	WindowSec   int            `json:"window_sec"`
	TTLSec      int            `json:"ttl_sec"`
	Seed        int64          `json:"seed"`
	Policies    []PolicyResult `json:"policies"`
	LegacyStale []StaleEvent   `json:"-"`
}

// RunReplay 生成固定流、校准 35% 锚点并跑完四个策略。
func RunReplay(cfg Config, cat *Catalog) *ReplayReport {
	stream := generateStream(cfg, cat)

	grid := make([]CalibPoint, 0, cfg.CalibSteps)
	bestQ, bestDiff := 0.87, 1.0
	for i := 0; i < cfg.CalibSteps; i++ {
		q := 0.50 + float64(i)/float64(cfg.CalibSteps-1)*0.49
		r := runLegacyReplay(cfg, stream, cat, q)
		grid = append(grid, CalibPoint{QMean: round4(q), StaleShare: round4(r.StaleShare)})
		if d := absF(r.StaleShare - cfg.AnchorStale); d < bestDiff {
			bestDiff, bestQ = d, q
		}
	}
	// 用最优参数固化 legacy 结果与完整出错事件表。
	legacy := runLegacyReplay(cfg, stream, cat, bestQ)

	policies := []PolicyResult{
		legacy,
		runVersionedReplay(PolicyBuildOnly, cfg, stream, cat),
		runVersionedReplay(PolicyBuildRoute, cfg, stream, cat),
		runVersionedReplay(PolicyFull, cfg, stream, cat),
	}
	return &ReplayReport{
		AnchorStale: cfg.AnchorStale, ChosenQMean: round4(bestQ), CalibGrid: grid,
		StreamN: cfg.N, WindowSec: cfg.WindowSec, TTLSec: cfg.TTLSec, Seed: cfg.Seed,
		Policies: policies, LegacyStale: legacy.StaleEvents,
	}
}

func absF(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

func round4(x float64) float64 {
	return float64(int64(x*10000+0.5)) / 10000
}

func pickTierRng(rng *rand.Rand) ssr.Tier {
	x := rng.Float64()
	acc := 0.0
	for _, m := range TierMix {
		acc += m.Weight
		if x <= acc {
			return m.Tier
		}
	}
	return ssr.TierDesktop
}

var tierMarkerRe = mustRe(`data-tier="([a-z]+)"`)

func markerTier(body string) string {
	m := tierMarkerRe.FindStringSubmatch(body)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}
