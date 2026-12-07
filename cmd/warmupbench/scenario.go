package main

import (
	"fmt"
	"math"

	"goweb/internal/rendersim"
	"goweb/internal/route"
	"goweb/internal/warmup"
)

// 标定剖面：以事故实测“正常请求超时占比 19%”为锚点，
// 在固定种子下把不限量场景复现到 ~19%（见 baseline 核对）。
// 量纲均为秒/req·s⁻¹，参数取值对应一个小型 SSR 渲染服务的有效容量。
const (
	seedHeadline  = int64(20261208)
	workers       = 5    // W：渲染槽位数
	serviceMean   = 0.20 // s：单页平均渲染耗时（SSR+BFF）
	serviceCV     = 0.30 // 渲染耗时扰动
	onlineLambda  = 9.0  // λ：线上基线到达率 req/s
	horizonSec    = 60.0 // 观测窗口
	queueDeadline = 1.0  // D：线上请求排队起始截止
	warmPages     = 300  // N
	batchSize     = 20
	warmSLASec    = 30.0 // 预热完成时限 T_w
	sloTimeout    = 0.01 // 线上超时率 SLO = 1%

	yieldWatermark = 8 // 线上在途 ≥ 8 暂停预热派发
	yieldResume    = 4 // 回落到 < 4 恢复（滞回）

	artifactDir = "artifacts"
)

// robustnessSeeds 用于多种子稳健性核对。
var robustnessSeeds = []int64{1, 7, 42, seedHeadline, 99}

// manifestPage 是清单构造的中间规格。
type manifestPage struct {
	path  string
	group warmup.Group
	heat  float64
}

// BuildManifest 构造与事故同规模的 300 个预热页面：
// 240 公开页 + 60 登录后页；热度呈 Zipf 式长尾（少数热页、大量冷页）。
// 路由模式同时注册进 route.Router，登录后模式挂守卫，分组与真实路由/守卫对齐。
func BuildManifest() ([]warmup.Target, *route.Router, error) {
	r := route.New()

	// ---- 公开路由（不挂守卫）----
	publicPatterns := []string{
		"/", "/products", "/search", "/about", "/pricing", "/help", "/contact",
		"/blog", "/blog/:slug", "/campaign/:slug", "/category/:name",
	}
	for _, p := range publicPatterns {
		if _, err := r.Add(p); err != nil {
			return nil, nil, err
		}
	}
	// ---- 登录后路由（挂鉴权守卫）----
	authPatterns := []string{
		"/account", "/account/profile", "/account/orders", "/account/orders/:id",
		"/account/addresses", "/account/wallet", "/account/messages",
		"/cart", "/wishlist", "/checkout", "/checkout/result",
		"/dashboard", "/dashboard/analytics", "/settings", "/notifications",
		"/admin", "/admin/users", "/admin/orders", "/admin/audit",
	}
	for _, p := range authPatterns {
		if _, err := r.Add(p); err != nil {
			return nil, nil, err
		}
		r.Guard(func(string) bool { return true }) // 定义层面的登录守卫
	}

	pages := make([]manifestPage, 0, warmPages)

	// 公开头部热页（高热度）。
	pages = append(pages,
		manifestPage{"/", warmup.GroupPublic, 1000},
		manifestPage{"/products", warmup.GroupPublic, 980},
		manifestPage{"/search", warmup.GroupPublic, 720},
		manifestPage{"/pricing", warmup.GroupPublic, 260},
		manifestPage{"/blog", warmup.GroupPublic, 200},
		manifestPage{"/about", warmup.GroupPublic, 120},
		manifestPage{"/help", warmup.GroupPublic, 150},
		manifestPage{"/contact", warmup.GroupPublic, 90},
	)
	blogSlugs := []string{"release-3", "ssr-perf", "edge-cache", "bff-agg", "audit", "graph", "offline", "data-version"}
	for i, slug := range blogSlugs {
		pages = append(pages, manifestPage{fmt.Sprintf("/blog/%s", slug), warmup.GroupPublic,
			180 - float64(i)*12})
	}
	campaigns := []string{"spring", "anniv", "newuser", "flash", "member", "clearance", "brand", "collab"}
	for i, c := range campaigns {
		pages = append(pages, manifestPage{fmt.Sprintf("/campaign/%s", c), warmup.GroupPublic,
			320 - float64(i)*22})
	}
	cats := []string{"electronics", "home", "books", "sports", "beauty", "food", "clothes", "toys"}
	for i, c := range cats {
		pages = append(pages, manifestPage{fmt.Sprintf("/category/%s", c), warmup.GroupPublic,
			240 - float64(i)*18})
	}

	// 208 个商品详情页：热度按 Zipf 长尾，id 越小越热（冷页面在尾部）。
	// 公开页合计 8 头部 + 24 内容/活动/分类 + 208 商品 = 240。
	for i := 1; i <= 208; i++ {
		heat := 900 * math.Pow(float64(i), -0.55)
		pages = append(pages, manifestPage{fmt.Sprintf("/product/%d", i), warmup.GroupPublic, heat})
	}

	// ---- 登录后 60 页 ----
	authFixed := []struct {
		path string
		heat float64
	}{
		{"/checkout", 550}, {"/cart", 600}, {"/account/orders", 480}, {"/account", 500},
		{"/account/profile", 420}, {"/dashboard", 380}, {"/wishlist", 240},
		{"/notifications", 200}, {"/account/wallet", 210}, {"/account/addresses", 260},
		{"/settings", 150}, {"/account/messages", 130}, {"/dashboard/analytics", 160},
		{"/checkout/result", 180}, {"/admin", 90}, {"/admin/orders", 110},
		{"/admin/users", 80}, {"/admin/audit", 70},
	}
	for _, p := range authFixed {
		pages = append(pages, manifestPage{p.path, warmup.GroupAuth, p.heat})
	}
	// 42 个订单详情页，长尾热度；登录后页合计 18 固定 + 42 详情 = 60。
	for i := 1; i <= 42; i++ {
		heat := 300 * math.Pow(float64(i), -0.5)
		pages = append(pages, manifestPage{fmt.Sprintf("/account/orders/%d", i), warmup.GroupAuth, heat})
	}

	if len(pages) != warmPages {
		return nil, nil, fmt.Errorf("清单页数应为 %d，实际 %d", warmPages, len(pages))
	}

	targets := make([]warmup.Target, 0, len(pages))
	for _, p := range pages {
		t, err := (warmup.Target{Path: p.path, Group: p.group, Heat: p.heat}).Normalize()
		if err != nil {
			return nil, nil, err
		}
		targets = append(targets, t)
	}

	// 路由分组核对：每个 auth 具体路径必须命中某个受保护模式；
	// 每个 public 路径不得命中任何受保护模式。
	protected := r.ProtectedPatterns()
	for _, t := range targets {
		hitProtected := false
		for _, pat := range protected {
			if _, ok := route.MatchPattern(pat, t.Path); ok {
				hitProtected = true
				break
			}
		}
		if t.Group == warmup.GroupAuth && !hitProtected {
			return nil, nil, fmt.Errorf("登录后页面 %s 未命中任何受保护路由 %v", t.Path, protected)
		}
		if t.Group == warmup.GroupPublic && hitProtected {
			return nil, nil, fmt.Errorf("公开页面 %s 命中了受保护路由，分组错误", t.Path)
		}
	}
	return targets, r, nil
}

// plannedPages 把规划后的有序目标转成仿真页规格。
func plannedPages(plan *warmup.Plan) []rendersim.PageSpec {
	out := make([]rendersim.PageSpec, 0, len(plan.Ordered))
	for _, t := range plan.Ordered {
		cost := t.Cost
		if cost <= 0 {
			cost = 1
		}
		out = append(out, rendersim.PageSpec{Path: t.Path, Group: string(t.Group), Cost: cost})
	}
	return out
}

// simCfg 构造标准仿真配置。C<=0 表示不限量；yieldOn 时挂让路水位。
func simCfg(seed int64, c int, yieldOn bool, bursts []rendersim.Burst, pages []rendersim.PageSpec) rendersim.Config {
	cfg := rendersim.Config{
		Seed: seed, Workers: workers, ServiceMean: serviceMean, ServiceCV: serviceCV,
		OnlineRate: onlineLambda, Horizon: horizonSec, OnlineDeadline: queueDeadline,
		WarmN: warmPages, Concurrency: c, Pages: pages,
		Bursts: bursts,
	}
	if yieldOn {
		cfg.Yield = &rendersim.YieldConfig{Watermark: yieldWatermark, Resume: yieldResume}
	}
	return cfg
}
