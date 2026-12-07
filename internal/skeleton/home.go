package skeleton

// HomeBlocks 是 goweb 演示首页的首屏信息架构：7 个区块，按优先级分层。
// 每个区块的骨架根预留高度（Geom.Skel）与真实内容盒（Geom.Real）严格一致，
// 骨架内部条块按真实版式的行高/间距排布，替换时区块盒不动，CLS 代理为 0。
//
// 优先级（数值越大越先进入 HTML 流、越先绘制）：
//
//	nav 100(P0) > hero 90(P0) > stats 80(P1) > feed 70(P1)
//	> recommend 40(P2) > activity 30(P2 空状态演示) > footer 10(P3)
func HomeBlocks() []Block {
	navSkel := SkelRoot(64, "", "padding:0 20px",
		`<div class="sk-row" style="height:100%;gap:20px">`+
			SkBar(120, 28, "border-radius:8px;")+
			SkBar(56, 16, "border-radius:6px;")+
			SkBar(56, 16, "border-radius:6px;")+
			SkBar(56, 16, "border-radius:6px;")+
			SkBar(56, 16, "border-radius:6px;")+
			`<span class="sk-spacer"></span>`+
			SkBar(96, 34, "border-radius:8px;")+
			`</div>`)

	heroSkel := SkelRoot(260, "", "padding:36px 40px",
		`<div class="sk-col">`+
			SkBar(620, 38, "border-radius:8px;")+
			SkBar(640, 16, "border-radius:6px;margin-top:20px;")+
			SkBar(520, 16, "border-radius:6px;margin-top:12px;")+
			`<div class="sk-row" style="margin-top:28px;gap:12px">`+
			SkBar(128, 40, "border-radius:20px;")+
			SkBar(128, 40, "border-radius:20px;")+
			`</div>`+
			`</div>`)

	statCard := func(numW int) string {
		return `<div class="gw-skel" style="height:128px;border-radius:14px;padding:20px;box-sizing:border-box" role="img" aria-label="数据加载中">` +
			SkBar(numW, 30, "border-radius:6px;") +
			SkBar(88, 14, "border-radius:6px;margin-top:12px;") +
			`</div>`
	}
	statsSkel := `<div class="gw-grid-4" aria-label="数据概览加载中">` +
		statCard(64) + statCard(110) + statCard(40) + statCard(56) + `</div>`

	feedRow := func() string {
		return `<div class="gw-feed__row gw-skel" style="border-radius:12px">` +
			`<span class="sk-bar" style="width:48px;height:48px;border-radius:50%"></span>` +
			`<div class="sk-col" style="flex:1;min-width:0">` +
			SkBar(320, 16, "border-radius:6px;") +
			SkBar(460, 12, "border-radius:6px;margin-top:10px;") +
			`</div>` +
			SkBar(64, 12, "border-radius:6px;") +
			`</div>`
	}
	feedSkel := `<div class="gw-feed" aria-label="最新动态加载中">` +
		feedRow() + feedRow() + feedRow() + feedRow() + feedRow() + `</div>`

	recCard := func() string {
		return `<div class="gw-rec-card gw-skel" style="height:208px;border-radius:14px">` +
			`<span class="sk-bar" style="width:100%;height:140px;border-radius:0"></span>` +
			`<div style="padding:12px;flex:1">` +
			SkBar(80, 16, "border-radius:6px;") +
			SkBar(50, 12, "border-radius:6px;margin-top:8px;") +
			`</div></div>`
	}
	recommendSkel := `<div class="gw-grid-3" aria-label="推荐位加载中">` +
		recCard() + recCard() + recCard() + `</div>`

	activityEmpty := EmptyStateHTML("activity", EmptySpec{
		Icon:        "inbox",
		Title:       "暂无进行中的活动",
		Hint:        "运营活动下线后这里会展示空状态，而不是一片空白或报错。",
		ActionLabel: "去看看推荐内容",
		ActionURL:   "#recommend",
	})

	footerSkel := SkelRoot(88, "", "display:flex;align-items:center;justify-content:center",
		SkBar(280, 14, "border-radius:7px;"))

	return []Block{
		{
			Name: "nav", Label: "顶部导航", Priority: PriorityChrome,
			Geom:     Geom{Real: Box{Height: 64}, Skel: Box{Height: 64}},
			Skeleton: navSkel, DemoDelayMS: 15,
			Content: `<nav class="gw-nav" aria-label="主导航">` +
				`<span class="gw-logo">goweb</span>` +
				`<div class="gw-nav__links"><a href="/">首页</a><a href="/graph">图谱</a>` +
				`<a href="/audit">审计</a><a href="/docs">文档</a></div>` +
				`<span class="gw-nav__spacer"></span>` +
				`<a class="gw-btn gw-btn--primary gw-btn--sm" href="/signup">免费注册</a></nav>`,
		},
		{
			Name: "hero", Label: "首屏主视觉", Priority: PriorityHero,
			Geom:     Geom{Real: Box{Height: 260}, Skel: Box{Height: 260}},
			Skeleton: heroSkel, DemoDelayMS: 90,
			Content: `<section class="gw-hero">` +
				`<h1>首屏数据分批到达，用户不再对着白屏反复刷新</h1>` +
				`<p class="gw-hero__sub">骨架屏按真实区块尺寸预留同盒空间，渲染顺序按区块优先级排定：` +
				`导航与主视觉先画，核心列表随后，推荐与页脚最后；慢区块只降级为自己的骨架。</p>` +
				`<div class="gw-hero__cta"><a class="gw-btn gw-btn--primary" href="/signup">立即体验</a>` +
				`<a class="gw-btn gw-btn--ghost" href="/docs/skeleton">查看方案</a></div></section>`,
		},
		{
			Name: "stats", Label: "数据概览", Priority: PriorityCore,
			Geom:     Geom{Real: Box{Height: 128}, Skel: Box{Height: 128}},
			Skeleton: statsSkel, DemoDelayMS: 240,
			Content: `<section class="gw-grid-4" aria-label="数据概览">` +
				`<div class="gw-stat"><div class="gw-stat__num">29%</div>` +
				`<div class="gw-stat__label">无骨架版误判失败占比（锚点）</div></div>` +
				`<div class="gw-stat"><div class="gw-stat__num">100–250ms</div>` +
				`<div class="gw-stat__label">骨架显示延迟推荐区间</div></div>` +
				`<div class="gw-stat"><div class="gw-stat__num">0</div>` +
				`<div class="gw-stat__label">同盒替换跳动 CLS（目标）</div></div>` +
				`<div class="gw-stat"><div class="gw-stat__num">7</div>` +
				`<div class="gw-stat__label">首屏优先级区块数</div></div></section>`,
		},
		{
			Name: "feed", Label: "核心动态列表", Priority: PrioritySecondary,
			Geom:     Geom{Real: Box{Height: 408}, Skel: Box{Height: 408}},
			Skeleton: feedSkel, DemoDelayMS: 480,
			Content: `<ul class="gw-feed" aria-label="最新动态">` +
				feedRowContent("审", "审计模块上线：区块级错误边界与审计报告", "12 分钟前", "审计") +
				feedRowContent("图", "知识图谱模块支持层级同构校验", "38 分钟前", "图谱") +
				feedRowContent("SSR", "SSR 布局插槽支持首屏状态序列化与预热", "1 小时前", "SSR") +
				feedRowContent("离", "离线模块与数据版本回填完成对账", "2 小时前", "离线") +
				feedRowContent("版", "数据版本切换后旧文案缓存按构建号失效", "昨天 18:20", "版本") +
				`</ul>`,
		},
		{
			Name: "recommend", Label: "推荐位", Priority: PriorityRecommend,
			Geom:     Geom{Real: Box{Height: 208}, Skel: Box{Height: 208}},
			Skeleton: recommendSkel, DemoDelayMS: 700,
			Content: `<div class="gw-grid-3">` +
				recCardContent("图谱推荐", "区块优先级渲染实践", "阅读 3.2k") +
				recCardContent("离线方案", "弱网下的骨架与空状态", "阅读 1.8k") +
				recCardContent("数据版本", "首屏快照与缓存键", "阅读 960") +
				`</div>`,
		},
		{
			Name: "activity", Label: "运营活动位", Priority: 30,
			Geom:     Geom{Real: Box{Height: 160}, Skel: Box{Height: 160}},
			Skeleton: SkelRoot(160, "", "display:flex;align-items:center;justify-content:center", SkBar(200, 16, "border-radius:6px;")),
			Content:  activityEmpty,
			Empty: &EmptySpec{
				Icon: "inbox", Title: "暂无进行中的活动",
				Hint:        "运营活动下线后这里会展示空状态，而不是一片空白或报错。",
				ActionLabel: "去看看推荐内容", ActionURL: "#recommend",
			},
			DemoDelayMS: 60,
		},
		{
			Name: "footer", Label: "页脚", Priority: PriorityFooter,
			Geom:     Geom{Real: Box{Height: 88}, Skel: Box{Height: 88}},
			Skeleton: footerSkel, DemoDelayMS: 30,
			Content: `<footer class="gw-footer">© 2026 goweb · 骨架显示门延迟 150ms · 推荐区间 100–250ms · 按区块优先级渐进渲染</footer>`,
		},
	}
}

// HomeSpec 建立带校验的首页区块声明。
func HomeSpec() (*Spec, error) { return NewSpec(HomeBlocks()...) }

func feedRowContent(avatar, title, meta, tag string) string {
	return `<li class="gw-feed__row">` +
		`<span class="gw-avatar">` + avatar + `</span>` +
		`<div class="gw-feed__body"><div class="gw-feed__title">` + title + `</div>` +
		`<div class="gw-feed__meta">` + tag + ` · ` + meta + `</div></div>` +
		`<span class="gw-feed__time">` + meta + `</span></li>`
}

func recCardContent(cover, title, meta string) string {
	return `<article class="gw-rec-card"><div class="gw-rec__cover">` + cover + `</div>` +
		`<div class="gw-rec__body"><div class="gw-rec__title">` + title + `</div>` +
		`<div class="gw-rec__meta">` + meta + `</div></div></article>`
}
