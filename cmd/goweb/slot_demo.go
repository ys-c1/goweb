package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"goweb/api"
	"goweb/internal/slot"
)

// 本文件用一个“首页”首屏信息架构把插槽契约完整演一遍：
// 事故现场（推荐位缺失）→ 必填报错带区块名；选填缺省 → 带名告警后留白；
// 声明与模板占位漂移 → 启动期报错；并复盘“缺省约四成落在必填插槽上”的统计。

// homeSlotDecls 是首页首屏 IA 的区块声明：必填与选填分开写。
// 前 6 个 Required=true，正是“首屏信息架构里不可缺的区块”，
// 因此必填插槽集合大小 = 6。
var homeSlotDecls = []api.Slot{
	{Name: "header", Label: "站点头部", Required: true},
	{Name: "nav", Label: "主导航", Required: true},
	{Name: "hero", Label: "首屏主视觉", Required: true},
	{Name: "recommend", Label: "推荐位", Required: true}, // 事故区块：设计说页面少了它
	{Name: "feed", Label: "最新信息流", Required: true},
	{Name: "footer", Label: "页脚", Required: true},
	{Name: "aside", Label: "侧边栏榜单", Required: false},
	{Name: "banner", Label: "活动横幅", Required: false},
}

// homeLayout 是带全部区块占位的首页布局；data-block 便于在输出里核对区块是否留白。
const homeLayout = `<!doctype html><html><head><meta charset="utf-8"><title>{{title}}</title></head><body>` +
	`<header data-block="header">{{slot:header}}</header>` +
	`<nav data-block="nav">{{slot:nav}}</nav>` +
	`<section data-block="hero">{{slot:hero}}</section>` +
	`<section data-block="recommend" class="recommend">{{slot:recommend}}</section>` +
	`<main data-block="feed">{{slot:feed}}</main>` +
	`<aside data-block="aside">{{slot:aside}}</aside>` +
	`<section data-block="banner">{{slot:banner}}</section>` +
	`<footer data-block="footer">{{slot:footer}}{{partial:foot}}</footer>` +
	`</body></html>`

func homePartials() map[string]string {
	return map[string]string{"foot": `<span class="copyright">© goweb</span>`}
}

// fullHomeSlots 是八个区块全部有可见内容时的供给表。
func fullHomeSlots() map[string]string {
	return map[string]string{
		"header":    `<a href="/" class="brand">Goweb</a>`,
		"nav":       `<a href="/">首页</a><a href="/orders">我的订单</a>`,
		"hero":      `<h1>早上好，ann</h1>`,
		"recommend": `<ul class="rec-list"><li>推荐商品 A</li><li>推荐商品 B</li></ul>`,
		"feed":      `<article>最新动态：路由守卫已上线</article>`,
		"footer":    `<p>关于我们 · 联系方式</p>`,
		"aside":     `<ol class="hot"><li>热榜一</li></ol>`,
		"banner":    `<div class="campaign">年终活动进行中</div>`,
	}
}

// slotScenario 是一个渲染现场的缺省构造：drop=整键不提供，blank=提供空白内容。
type slotScenario struct {
	name  string
	drop  []string
	blank []string
}

// slotScenarios 复盘一组真实感的渲染现场，刻意让缺省事件里
// 必填 4 起、选填 6 起，必填占比 4/10 = 约四成（与题目观测一致）。
var slotScenarios = []slotScenario{
	{name: "事故页·推荐位整块未供", drop: []string{"recommend"}},
	{name: "改版页·站点头部漏供", drop: []string{"header"}},
	{name: "活动页·横幅与侧栏都缺", drop: []string{"banner", "aside"}},
	{name: "灰度页·推荐位空内容+侧栏未供", drop: []string{"aside"}, blank: []string{"recommend"}},
	{name: "日常页·活动横幅缺", drop: []string{"banner"}},
	{name: "降级页·信息流漏供+侧栏横幅缺", drop: []string{"feed", "aside", "banner"}},
	{name: "完整页·八区块齐全"},
}

func mutateHomeSlots(sc slotScenario) map[string]string {
	m := fullHomeSlots()
	for _, n := range sc.drop {
		delete(m, n)
	}
	for _, n := range sc.blank {
		m[n] = "   " // 键在、内容是空白：与“没提供”区分
	}
	return m
}

func slotLabels(ds []api.Slot) string {
	labels := make([]string, 0, len(ds))
	for _, d := range ds {
		labels = append(labels, d.Label)
	}
	if len(labels) == 0 {
		return "无"
	}
	return strings.Join(labels, "、")
}

func demoSlotContract() {
	fmt.Println("\n==== 插槽契约：必填/选填分开声明，缺省告警带区块名 ====")

	spec, err := api.NewSlotSpec(homeSlotDecls...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "插槽声明初始化失败:", err)
		return
	}
	required := spec.Required()
	optional := spec.Optional()
	fmt.Printf("首屏 IA 声明区块 %d 个：必填 %d 个（%s）；选填 %d 个（%s）\n",
		spec.Len(), len(required), slotLabels(required), len(optional), slotLabels(optional))
	fmt.Printf("必填插槽集合大小 = %d，等于首屏信息架构里不可缺的区块数\n", len(required))

	app, err := api.NewWithSlots(api.DefaultOptions(), homeLayout, homePartials(), spec)
	if err != nil {
		fmt.Fprintln(os.Stderr, "契约应用初始化失败:", err)
		return
	}

	// 缺省统计复盘：逐现场 Audit，再汇总计数与占比。
	fmt.Println("\n-- 缺省统计复盘（7 个渲染现场，逐插槽核对）--")
	reports := make([]slot.Report, 0, len(slotScenarios))
	for _, sc := range slotScenarios {
		rep := app.CheckSlots(mutateHomeSlots(sc))
		reports = append(reports, rep)
		fmt.Printf("  %-30s 缺省 %d 起：必填[%s] 选填[%s]\n",
			sc.name, len(rep.MissingRequired)+len(rep.MissingOptional),
			slotLabels(rep.MissingRequired), slotLabels(rep.MissingOptional))
	}
	total := slot.AggregateStats(reports...)
	missingTotal := total.ReqUnsatisfied + total.OptUnsatisfied
	fmt.Printf("汇总：缺省事件 %d 起（未提供 %d、空白内容 %d）；必填缺省 %d 起，占比 %.0f%%；选填缺省 %d 起，占比 %.0f%%\n",
		missingTotal, total.Absent, total.Empty,
		total.ReqUnsatisfied, total.RequiredMissingShare()*100,
		total.OptUnsatisfied, (1-total.RequiredMissingShare())*100)
	fmt.Println("旧引擎把以上缺省全部静默渲染成空白；新契约下：必填缺省必须报错，选填空白才是预期（仅带名告警）。")

	// 现场一：事故复现——推荐位没提供。
	incident := fullHomeSlots()
	delete(incident, "recommend")
	html, warns, err := app.RenderChecked(api.Page{Title: "Goweb 首页"}, incident)
	fmt.Println("\n-- 现场一：推荐位未提供（设计说页面少了一块）--")
	fmt.Printf("RenderChecked err = %v\n", err)
	fmt.Printf("errors.Is(err, api.ErrSlotMissing)=%v；HTML 长度=%d（失败不产出页面）；告警 %d 条\n",
		errors.Is(err, api.ErrSlotMissing), len(html), len(warns))
	for _, w := range warns {
		fmt.Println("  ", w.Message)
	}

	// 现场二：按 IA 补齐推荐位，全部必填满足。
	html, warns, err = app.RenderChecked(api.Page{Title: "Goweb 首页"}, fullHomeSlots())
	fmt.Println("\n-- 现场二：补齐推荐位、八个区块齐全 --")
	fmt.Printf("err=%v；告警 %d 条；HTML 含推荐位内容=%v；HTML 含推荐位区块标记=%v\n",
		err, len(warns), strings.Contains(html, "推荐商品 A"), strings.Contains(html, `data-block="recommend"`))

	// 现场三：只有选填区块缺省——不报错，留白但告警带区块名。
	optOnly := fullHomeSlots()
	delete(optOnly, "aside")
	delete(optOnly, "banner")
	html, warns, err = app.RenderChecked(api.Page{Title: "Goweb 首页"}, optOnly)
	fmt.Println("\n-- 现场三：仅选填区块缺省（侧边栏榜单/活动横幅，预期留白）--")
	fmt.Printf("err=%v；告警 %d 条：\n", err, len(warns))
	for _, w := range warns {
		fmt.Println("  ", w.Message)
	}
	fmt.Printf("侧栏留白标签=%v；横幅留白标签=%v；推荐位内容仍正常渲染=%v\n",
		strings.Contains(html, `<aside data-block="aside"></aside>`),
		strings.Contains(html, `<section data-block="banner"></section>`),
		strings.Contains(html, "推荐商品 A"))

	// 对照：旧的宽松入口对同一事故静默空白。
	legacy, err := api.New(api.DefaultOptions(), homeLayout, homePartials())
	if err != nil {
		fmt.Fprintln(os.Stderr, "对照应用初始化失败:", err)
		return
	}
	legacyHTML, legacyErr := legacy.Render(api.Page{Title: "Goweb 首页"}, incident)
	fmt.Println("\n-- 对照：旧的无契约 Render 对同一事故 --")
	fmt.Printf("err=%v；推荐位区段静默空白=%v（不报错、不告警，缺内容与空内容同形）\n",
		legacyErr, strings.Contains(legacyHTML, `<section data-block="recommend" class="recommend"></section>`))

	// 现场四：声明与模板占位漂移——“模板里没写”在启动期拦截。
	missingPlaceholderLayout := strings.Replace(homeLayout, "{{slot:recommend}}", "", 1)
	_, err = api.NewWithSlots(api.DefaultOptions(), missingPlaceholderLayout, homePartials(), spec)
	fmt.Println("\n-- 现场四：声明了「推荐位」但布局模板没写 {{slot:recommend}} --")
	fmt.Printf("NewWithSlots err = %v\n", err)
}
