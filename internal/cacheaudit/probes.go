package cacheaudit

import (
	"regexp"
	"time"

	"goweb/internal/ssr"
)

func mustRe(pattern string) *regexp.Regexp { return regexp.MustCompile(pattern) }

// DeviceRow 是单个档位的首屏裁剪/缓存核对行。
type DeviceRow struct {
	Tier        string `json:"tier"`
	Key         string `json:"key"`
	ButtonTier  string `json:"button_tier"`
	FeedCount   int    `json:"feed_items_count"`
	GraphCount  int    `json:"graph_nodes_count"`
	HasMapBlock bool   `json:"has_map_block"`
	HasGraph    bool   `json:"has_graph_block"`
	BodyBytes   int    `json:"body_bytes"`
}

// DeviceProbeResult 是设备档位裁剪与跨档污染的核对结果。
type DeviceProbeResult struct {
	Rows                        []DeviceRow `json:"rows"`
	DistinctKeys                int         `json:"distinct_keys"`
	FullSchemeWrongTier         int         `json:"full_scheme_wrong_tier"`
	ContaminationStreamN        int         `json:"contamination_stream_n"`
	LegacyCrossTierMismatches   int         `json:"legacy_cross_tier_mismatches"`
	LegacyCrossTierMismatchRate float64     `json:"legacy_cross_tier_mismatch_rate"`
	FullCrossTierMismatches     int         `json:"full_cross_tier_mismatches"`
	FullCrossTierMismatchRate   float64     `json:"full_cross_tier_mismatch_rate"`
	Note                        string      `json:"note"`
}

// RunDeviceProbe 核对：① 同一份全量状态经三档裁剪后内容与键都不同；
// ② 旧的无设备维度单键在档位交错流量下会把 A 档 HTML 发给 B 档；
// ③ 生产全键方案按档隔离，跨档错发为 0。
func RunDeviceProbe(cfg Config, cat *Catalog) *DeviceProbeResult {
	newR, _ := NewScreenRenderer(cat.New.Copy, nil)
	newR.WithNav(cat.New.Router)
	snap := cat.Routes[0].State // "/" 全量状态：20 条 feed、30 图节点、16 地图块、20 审计事件

	cache := ssr.NewCache()
	tiers := []ssr.Tier{ssr.TierMobile, ssr.TierTablet, ssr.TierDesktop}
	rows := make([]DeviceRow, 0, len(tiers))
	wrongFull := 0
	for _, t := range tiers {
		spec := ssr.KeySpec{Build: cat.New.Build, Device: ssr.Device{Tier: t}, Path: "/", Snapshot: snap}
		body, hit, err := cache.GetOrRender(spec, func(tr ssr.Snapshot) (string, error) {
			return newR.RenderTier(t, tr)
		})
		if err != nil {
			panic(err)
		}
		row := DeviceRow{
			Tier:        string(t),
			Key:         ssr.Key(spec),
			ButtonTier:  markerTier(body),
			FeedCount:   ListCountIn(body, "feed.items"),
			GraphCount:  ListCountIn(body, "graph.nodes"),
			HasMapBlock: ListCountIn(body, "map.tiles") >= 0,
			HasGraph:    ListCountIn(body, "graph.nodes") >= 0,
			BodyBytes:   len(body),
		}
		if hit && row.ButtonTier != string(t) {
			wrongFull++
		}
		rows = append(rows, row)
	}

	res := &DeviceProbeResult{
		Rows: rows, DistinctKeys: len(cache.Keys()), FullSchemeWrongTier: wrongFull,
		Note: "mobile 应无 graph/map/audit 区块且 feed 截断为 5；tablet 无 map 且 feed 为 12；desktop 全量 20。三档键必须互不相同",
	}

	// 跨档交错回放：虚拟时钟 + 5s TTL，每事件推进 2s，缓存过期后按当前请求档位重渲染。
	n := cfg.DeviceProbeN
	res.ContaminationStreamN = n
	res.LegacyCrossTierMismatches = crossTierReplay(false, cfg.Seed+99, n, cat, snap, newR)
	res.FullCrossTierMismatches = crossTierReplay(true, cfg.Seed+99, n, cat, snap, newR)
	res.LegacyCrossTierMismatchRate = float64(res.LegacyCrossTierMismatches) / float64(n)
	res.FullCrossTierMismatchRate = float64(res.FullCrossTierMismatches) / float64(n)
	return res
}

// crossTierReplay 跑档位交错流；full=true 用 ssr.Key 按档隔离，false 用旧单键。
func crossTierReplay(full bool, seed int64, n int, cat *Catalog, snap ssr.Snapshot, newR *ScreenRenderer) int {
	clock := &virtualClock{t: deployBase}
	cache := ssr.NewCacheWithOptions(ssr.CacheOptions{TTL: 5 * time.Second, Now: clock.Now})
	rng := newRand(seed)
	mismatch := 0
	for i := 0; i < n; i++ {
		clock.Set(deployBase.Add(time.Duration(i) * 2 * time.Second))
		t := pickTierRng(rng)
		trimmed := ssr.ProfileFor(t).Trim(snap)
		if full {
			spec := ssr.KeySpec{Build: cat.New.Build, Device: ssr.Device{Tier: t}, Path: "/", Snapshot: snap}
			body, _, err := cache.GetOrRender(spec, func(tr ssr.Snapshot) (string, error) {
				return newR.RenderTier(t, tr)
			})
			if err != nil {
				panic(err)
			}
			if markerTier(body) != string(t) {
				mismatch++
			}
			continue
		}
		key := ssr.CacheKey("/", snap)
		body, ok := cache.Get(key)
		if !ok {
			b, err := newR.RenderTier(t, trimmed)
			if err != nil {
				panic(err)
			}
			body = b
			cache.SetKey(key, body, ssr.KeyMeta{Build: cat.New.Build, Tier: t, Path: "/"})
		}
		if markerTier(body) != string(t) {
			mismatch++
		}
	}
	return mismatch
}

// RouteProbeResult 是路由版本维度的核对结果。
type RouteProbeResult struct {
	OldVersion              string `json:"old_route_version"`
	NewVersion              string `json:"new_route_version"`
	V5Version               string `json:"v5_route_version"`
	OldFingerprint          string `json:"old_fingerprint"`
	NewFingerprint          string `json:"new_fingerprint"`
	V5Fingerprint           string `json:"v5_fingerprint"`
	OldRouteCount           int    `json:"old_route_count"`
	NewRouteCount           int    `json:"new_route_count"`
	V5RouteCount            int    `json:"v5_route_count"`
	KeyV3                   string `json:"key_v3"`
	KeyV4                   string `json:"key_v4"`
	KeyV5Full               string `json:"key_v5_full"`
	BuildOnlyKeyV4          string `json:"build_only_key_v4"`
	BuildOnlyKeyV5          string `json:"build_only_key_v5"`
	BuildOnlyIgnoresRoute   bool   `json:"build_only_ignores_route"`
	V4BodyHasActivities     bool   `json:"v4_body_has_activities"`
	V4BodyHasActivityDetail bool   `json:"v4_body_has_activity_detail"`
	V5BodyHasActivityDetail bool   `json:"v5_body_has_activity_detail"`
	RouteOnlyStaleBuildOnly int    `json:"route_only_stale_build_only"`
	RouteOnlyStaleFull      int    `json:"route_only_stale_full"`
	RouteProbeN             int    `json:"route_probe_n"`
	Note                    string `json:"note"`
}

// RunRouteProbe 核对路由版本必须入键：
//   - 路由表 8→9→10 条，指纹变化；
//   - 全维度键随 route-v3/v4/v5 变化；
//   - 仅含构建号的键在“同构建号、路由版本 v4→v5 热更”时不变，
//     旧导航（缺 /activities/:id）被持续回放；全键方案随路由版本隔离。
func RunRouteProbe(cfg Config, cat *Catalog) *RouteProbeResult {
	home := cat.Routes[0].State
	reqDesktop := Request{Path: "/", Tier: ssr.TierDesktop}
	specFor := (func(rel Release) ssr.KeySpec {
		return ssr.KeySpec{Build: rel.Build, Device: ssr.Device{Tier: ssr.TierDesktop}, Path: "/", Snapshot: home}
	})

	keyV3 := ssr.Key(specFor(cat.Old))
	keyV4 := ssr.Key(specFor(cat.New))
	keyV5 := ssr.Key(specFor(cat.RouteV5))

	boV4 := policyKey(PolicyBuildOnly, cat.New, reqDesktop, home)
	boV5 := policyKey(PolicyBuildOnly, cat.RouteV5, reqDesktop, home)

	v4R, _ := NewScreenRenderer(cat.New.Copy, nil)
	v4R.WithNav(cat.New.Router)
	v5R, _ := NewScreenRenderer(cat.RouteV5.Copy, nil)
	v5R.WithNav(cat.RouteV5.Router)
	v4Body, _ := v4R.RenderTier(ssr.TierDesktop, ssr.ProfileFor(ssr.TierDesktop).Trim(home))
	v5Body, _ := v5R.RenderTier(ssr.TierDesktop, ssr.ProfileFor(ssr.TierDesktop).Trim(home))

	n := cfg.RouteProbeN
	// 反例：build-only 键在路由热更前后相同 → 播种 v4 导航体，v5 请求全部命中旧体。
	boCache := ssr.NewCache()
	boCache.SetKey(boV4, v4Body, ssr.KeyMeta{Build: cat.New.Build, Tier: ssr.TierDesktop, Path: "/"})
	boStale := 0
	for i := 0; i < n; i++ {
		body, ok := boCache.Get(boV5) // boV5 == boV4
		if !ok || !HasMarker(body, `href="/activities/:id"`) {
			boStale++
		}
	}

	// 正例：全键含路由版本 → v5 键不同，未预热首 miss 渲染 v5 导航，之后全新。
	fullCache := ssr.NewCache()
	fullStale := 0
	specV5 := specFor(cat.RouteV5)
	for i := 0; i < n; i++ {
		body, _, err := fullCache.GetOrRender(specV5, func(tr ssr.Snapshot) (string, error) {
			return v5R.RenderTier(ssr.TierDesktop, tr)
		})
		if err != nil {
			panic(err)
		}
		if !HasMarker(body, `href="/activities/:id"`) {
			fullStale++
		}
	}

	return &RouteProbeResult{
		OldVersion: cat.Old.Build.RouteVersion, NewVersion: cat.New.Build.RouteVersion, V5Version: cat.RouteV5.Build.RouteVersion,
		OldFingerprint: cat.Old.Router.Fingerprint(), NewFingerprint: cat.New.Router.Fingerprint(), V5Fingerprint: cat.RouteV5.Router.Fingerprint(),
		OldRouteCount: cat.Old.Router.RouteCount(), NewRouteCount: cat.New.Router.RouteCount(), V5RouteCount: cat.RouteV5.Router.RouteCount(),
		KeyV3: keyV3, KeyV4: keyV4, KeyV5Full: keyV5,
		BuildOnlyKeyV4: boV4, BuildOnlyKeyV5: boV5, BuildOnlyIgnoresRoute: boV4 == boV5,
		V4BodyHasActivities:     HasMarker(v4Body, `href="/activities"`),
		V4BodyHasActivityDetail: HasMarker(v4Body, `href="/activities/:id"`),
		V5BodyHasActivityDetail: HasMarker(v5Body, `href="/activities/:id"`),
		RouteOnlyStaleBuildOnly: boStale, RouteOnlyStaleFull: fullStale, RouteProbeN: n,
		Note: "路由表 8→9→10 条且指纹逐版变化；键必须同时绑定构建号与路由版本，否则路由独立热更时旧导航会被缓存回放",
	}
}
