// Package cacheaudit 用仓库内真实的 ssr 键/缓存/编排与 api 渲染链路，
// 复现“缓存键不含构建号导致旧文案残留”的事故，完成三件核对：
//
//  1. 有构建号 vs 无构建号两版键方案的同场景回放，校准复现题给 35% 旧文案占比；
//  2. 圈定随构建号/路由版本失效的键集合，并演练“失效 + 预热”发布编排；
//  3. 实测失效后冷首屏相对缓存命中的耗时增加，以及设备档位裁剪/路由版本维度的消融。
//
// 所有键计算、缓存读写、HTML 渲染都调用生产代码，仿真只负责场景与流量生成。
package cacheaudit

import (
	"encoding/json"
	"time"

	"goweb/api"
	"goweb/internal/route"
	"goweb/internal/ssr"
)

// CopySet 是一个发布构建携带的文案与页脚（按钮文案随构建换版）。
type CopySet struct {
	BuildNumber  string
	RouteVersion string
	Title        string
	ButtonLabel  string // CTA 按钮文案：事故中旧构建是“立即下单”，新构建改为“立即抢购”
	Footer       string
}

// Release 把一次发布的版本身份、文案集与路由表绑在一起。
type Release struct {
	Build  ssr.Build
	Copy   CopySet
	Router *route.Router
}

// RouteDef 是目录里的一条首屏路由及其全量状态（桌面档、裁剪前）。
type RouteDef struct {
	Path   string
	Weight float64 // 回放流量权重（热度）
	State  ssr.Snapshot
}

// TierMix 是回放流量的设备档位占比（显式假设，报告中注明）。
var TierMix = []struct {
	Tier   ssr.Tier
	Weight float64
}{
	{ssr.TierMobile, 0.45},
	{ssr.TierTablet, 0.25},
	{ssr.TierDesktop, 0.30},
}

func jsonList(items ...string) string {
	b, _ := json.Marshal(items)
	return string(b)
}

// Catalog 是固定的演示目录：旧版 8 条路由（route-v3），新版新增 /activities
// （route-v4，9 条），路由热更新再增 /activities/:id（route-v5，10 条）。
type Catalog struct {
	Old      Release    // 20261207.9 / route-v3，旧按钮文案
	New      Release    // 20261208.1 / route-v4，新按钮文案
	RouteV5  Release    // 同构建号、仅路由版本升到 route-v5（路由独立换版场景）
	Routes   []RouteDef // 旧版 8 条继承路由（35% 回放的键空间）
	NewRoute RouteDef   // 新版新增路由
}

// NewCatalog 构造固定目录（无随机，保证可复现）。
func NewCatalog() *Catalog {
	oldRouter := route.New().SetVersion("route-v3")
	for _, p := range []string{"/", "/signup", "/products", "/product/42", "/orders", "/order/SO-2026-0001", "/search", "/account"} {
		_, _ = oldRouter.Add(p)
	}

	newRouter := route.New().SetVersion("route-v4")
	for _, p := range []string{"/", "/signup", "/products", "/product/42", "/orders", "/order/SO-2026-0001", "/search", "/account", "/activities"} {
		_, _ = newRouter.Add(p)
	}

	v5Router := route.New().SetVersion("route-v5")
	for _, p := range []string{"/", "/signup", "/products", "/product/42", "/orders", "/order/SO-2026-0001", "/search", "/account", "/activities", "/activities/:id"} {
		_, _ = v5Router.Add(p)
	}

	routes := []RouteDef{
		{Path: "/", Weight: 28, State: ssr.Snapshot{
			"hero.title":      "首页主视觉",
			"feed.items":      jsonList("f01", "f02", "f03", "f04", "f05", "f06", "f07", "f08", "f09", "f10", "f11", "f12", "f13", "f14", "f15", "f16", "f17", "f18", "f19", "f20"),
			"recommend.items": jsonList("r01", "r02", "r03", "r04", "r05", "r06", "r07", "r08", "r09", "r10", "r11", "r12"),
			"graph.nodes":     jsonList("n1", "n2", "n3", "n4", "n5", "n6", "n7", "n8", "n9", "n10", "n11", "n12", "n13", "n14", "n15", "n16", "n17", "n18", "n19", "n20", "n21", "n22", "n23", "n24", "n25", "n26", "n27", "n28", "n29", "n30"),
			"graph.edges":     jsonList("e1", "e2", "e3", "e4", "e5", "e6", "e7", "e8", "e9", "e10", "e11", "e12", "e13", "e14", "e15", "e16", "e17", "e18", "e19", "e20", "e21", "e22", "e23", "e24", "e25", "e26", "e27", "e28", "e29", "e30", "e31", "e32", "e33", "e34", "e35", "e36", "e37", "e38", "e39", "e40"),
			"map.tiles":       jsonList("t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10", "t11", "t12", "t13", "t14", "t15", "t16"),
			"audit.events":    jsonList("a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8", "a9", "a10", "a11", "a12", "a13", "a14", "a15", "a16", "a17", "a18", "a19", "a20"),
		}},
		{Path: "/signup", Weight: 18, State: ssr.Snapshot{
			"page.title":  "注册",
			"plans.items": jsonList("free", "pro", "team", "enterprise", "edu", "nonprofit"),
		}},
		{Path: "/products", Weight: 15, State: ssr.Snapshot{
			"products.items": jsonList("p01", "p02", "p03", "p04", "p05", "p06", "p07", "p08", "p09", "p10", "p11", "p12", "p13", "p14", "p15", "p16", "p17", "p18", "p19", "p20", "p21", "p22", "p23", "p24"),
		}},
		{Path: "/product/42", Weight: 12, State: ssr.Snapshot{
			"product.name":  "机械键盘 K87",
			"reviews.items": jsonList("v1", "v2", "v3", "v4", "v5", "v6", "v7", "v8", "v9", "v10", "v11", "v12", "v13", "v14", "v15", "v16", "v17", "v18", "v19", "v20", "v21", "v22", "v23", "v24", "v25", "v26", "v27", "v28", "v29", "v30"),
			"graph.nodes":   jsonList("rel1", "rel2", "rel3", "rel4", "rel5", "rel6"),
		}},
		{Path: "/orders", Weight: 10, State: ssr.Snapshot{
			"orders.items": jsonList("o1", "o2", "o3", "o4", "o5", "o6", "o7", "o8", "o9", "o10", "o11", "o12", "o13", "o14", "o15", "o16", "o17", "o18"),
			"audit.events": jsonList("ao1", "ao2", "ao3", "ao4", "ao5", "ao6", "ao7", "ao8"),
		}},
		{Path: "/order/SO-2026-0001", Weight: 7, State: ssr.Snapshot{
			"order.id":     "SO-2026-0001",
			"order.items":  jsonList("keyboard", "switch-pack", "cable"),
			"audit.events": jsonList("created", "paid", "shipped"),
		}},
		{Path: "/search", Weight: 6, State: ssr.Snapshot{
			"results.items":     jsonList("s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10", "s11", "s12", "s13", "s14", "s15", "s16", "s17", "s18", "s19", "s20"),
			"suggestions.items": jsonList("q1", "q2", "q3", "q4", "q5", "q6", "q7", "q8", "q9", "q10"),
		}},
		{Path: "/account", Weight: 4, State: ssr.Snapshot{
			"account.name": "ann",
			"orders.items": jsonList("o1", "o2", "o3", "o4", "o5", "o6", "o7", "o8"),
			"audit.events": jsonList("login", "renew", "profile-update"),
		}},
	}

	newRoute := RouteDef{Path: "/activities", Weight: 0, State: ssr.Snapshot{
		"activities.items": jsonList("act1", "act2", "act3", "act4", "act5", "act6", "act7", "act8", "act9", "act10"),
	}}

	oldCopy := CopySet{
		BuildNumber: "20261207.9", RouteVersion: "route-v3", Title: "goweb 首页（上一版）",
		ButtonLabel: "立即下单", Footer: "goweb · 旧版页脚 v1",
	}
	newCopy := CopySet{
		BuildNumber: "20261208.1", RouteVersion: "route-v4", Title: "goweb 首页（新版）",
		ButtonLabel: "立即抢购", Footer: "goweb · 新版页脚 v2",
	}
	v5Copy := CopySet{
		BuildNumber: "20261208.1", RouteVersion: "route-v5", Title: "goweb 首页（路由热更）",
		ButtonLabel: "立即抢购", Footer: "goweb · 新版页脚 v2",
	}

	return &Catalog{
		Old:      Release{Build: ssr.Build{Number: oldCopy.BuildNumber, RouteVersion: oldCopy.RouteVersion}, Copy: oldCopy, Router: oldRouter},
		New:      Release{Build: ssr.Build{Number: newCopy.BuildNumber, RouteVersion: newCopy.RouteVersion}, Copy: newCopy, Router: newRouter},
		RouteV5:  Release{Build: ssr.Build{Number: v5Copy.BuildNumber, RouteVersion: v5Copy.RouteVersion}, Copy: v5Copy, Router: v5Router},
		Routes:   routes,
		NewRoute: newRoute,
	}
}

// RouteByPath 按路径取目录路由。
func (c *Catalog) RouteByPath(p string) (RouteDef, bool) {
	for _, r := range c.Routes {
		if r.Path == p {
			return r, true
		}
	}
	if c.NewRoute.Path == p {
		return c.NewRoute, true
	}
	return RouteDef{}, false
}

// AllTargets 生成某发布在全部路由 × 三档设备下的预热目标材料（不含渲染函数）。
func AllTargets(rel Release, routes []RouteDef) []ssr.KeySpec {
	tiers := []ssr.Tier{ssr.TierMobile, ssr.TierTablet, ssr.TierDesktop}
	var out []ssr.KeySpec
	for _, rt := range routes {
		for _, t := range tiers {
			out = append(out, ssr.KeySpec{
				Build:    rel.Build,
				Device:   ssr.Device{Tier: t},
				Path:     rt.Path,
				Snapshot: rt.State,
			})
		}
	}
	return out
}

// DataCalls 是首屏依赖的下游聚合调用（确定性耗时，用于延迟核对）。
// 与 internal/bff 的并发聚合一并使用：整体墙钟约等于最慢一路。
func DataCalls() []api.Call {
	return []api.Call{
		{Name: "profile", Fn: func() (string, error) { sleepMS(6); return "ann", nil }},
		{Name: "feed", Fn: func() (string, error) { sleepMS(18); return "feed", nil }},
		{Name: "recommend", Fn: func() (string, error) { sleepMS(32); return "rec", nil }},
		{Name: "graph", Fn: func() (string, error) { sleepMS(45); return "graph", nil }},
	}
}

func sleepMS(ms int) {
	time.Sleep(time.Duration(ms) * time.Millisecond)
}
