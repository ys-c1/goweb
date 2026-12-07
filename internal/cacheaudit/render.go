package cacheaudit

import (
	"html"
	"regexp"
	"sort"
	"strings"

	"goweb/api"
	"goweb/internal/ssr"
)

// Layout 是审计用的最小 SSR 布局：标题 + body 插槽 + foot 片段，
// 与 cmd/goweb demo 同构，渲染走生产 tmpl 引擎。
const auditLayout = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>{{title}}</title></head><body>{{slot:body}}{{partial:foot}}</body></html>`

// ScreenRenderer 用某个发布的文案集与路由表渲染首屏 HTML。
// 渲染链路是真实的 api.App.Render（internal/tmpl），不是另写的字符串公式。
type ScreenRenderer struct {
	App   *api.App
	Copy  CopySet
	Calls []api.Call // 非空时先跑真实 BFF 并发聚合，模拟首屏取数耗时
	nav   NavProvider
}

// NewScreenRenderer 构造渲染器；foot 片段携带该发布的页脚与版本标记。
func NewScreenRenderer(copy CopySet, calls []api.Call) (*ScreenRenderer, error) {
	foot := `<footer data-build="` + copy.BuildNumber + `" data-route="` + copy.RouteVersion + `">` +
		html.EscapeString(copy.Footer) + `</footer>`
	app, err := api.New(api.DefaultOptions(), auditLayout, map[string]string{"foot": foot})
	if err != nil {
		return nil, err
	}
	return &ScreenRenderer{App: app, Copy: copy, Calls: calls}, nil
}

// Render 按“调用方已裁剪好的快照”渲染（档位信息由 RenderTier 注入标记）。
func (r *ScreenRenderer) Render(trimmed ssr.Snapshot) (string, error) {
	return r.RenderTier(ssr.TierDesktop, trimmed)
}

// RenderTier 渲染指定档位的首屏；trimmed 必须是该档位 Profile.Trim 的结果。
func (r *ScreenRenderer) RenderTier(tier ssr.Tier, trimmed ssr.Snapshot) (string, error) {
	if len(r.Calls) > 0 {
		// 真实 BFF 预算内并发聚合；耗时计入冷首屏测量。
		r.App.Aggregate(r.Calls)
	}
	body := r.bodyHTML(tier, trimmed)
	return r.App.Render(api.Page{Title: r.Copy.Title}, map[string]string{"body": body})
}

// bodyHTML 直接构造插槽内容：路由导航（来自真实路由表 Rank）、
// 带构建/路由/档位标记的 CTA 按钮（事故文案载体）、以及裁剪后状态区块。
func (r *ScreenRenderer) bodyHTML(tier ssr.Tier, s ssr.Snapshot) string {
	var b strings.Builder
	b.WriteString(`<nav data-route-version="` + r.Copy.RouteVersion + `">`)
	// 导航项来自路由表排序，路由换版后新增路径会出现在这里（如 /activities）。
	ranked := r.navPatterns()
	for _, p := range ranked {
		b.WriteString(`<a href="` + html.EscapeString(p) + `">` + html.EscapeString(p) + `</a>`)
	}
	b.WriteString(`</nav>`)

	b.WriteString(`<button class="cta" data-build="` + r.Copy.BuildNumber +
		`" data-route="` + r.Copy.RouteVersion + `" data-tier="` + string(tier) + `">` +
		html.EscapeString(r.Copy.ButtonLabel) + `</button>`)

	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := s[k]
		if n := ssr.ListLen(v); n >= 0 {
			// 列表/图节点/边等 JSON 数组：输出条数标记，裁剪效果可被核对。
			b.WriteString(`<section data-list="` + html.EscapeString(k) + `" data-count="`)
			b.WriteString(itoa(n))
			b.WriteString(`"></section>`)
			continue
		}
		b.WriteString(`<span data-state="` + html.EscapeString(k) + `">` + html.EscapeString(v) + `</span>`)
	}
	return b.String()
}

// navPatterns 通过 App 无法拿到 Router（Router 在审计目录里），
// 因此由 Renderer 持有路由模式；这里用字段注入的方式见 WithNav。
func (r *ScreenRenderer) navPatterns() []string {
	if r.nav == nil {
		return nil
	}
	return r.nav.Rank()
}

// WithNav 注入路由表（返回自身便于链式）。
func (r *ScreenRenderer) WithNav(nav NavProvider) *ScreenRenderer {
	r.nav = nav
	return r
}

// NavProvider 是渲染导航所需的最小接口（*route.Router 天然满足）。
type NavProvider interface {
	Rank() []string
}

var reListCount = regexp.MustCompile(`data-list="([^"]+)"\s+data-count="(\d+)"`)

// ListCountIn 返回 HTML 中某个列表状态键的条数标记；不存在返回 -1。
func ListCountIn(body, key string) int {
	for _, m := range reListCount.FindAllStringSubmatch(body, -1) {
		if m[1] == key {
			return atoi(m[2])
		}
	}
	return -1
}

// HasMarker 判断 HTML 是否包含某子串标记。
func HasMarker(body, marker string) bool { return strings.Contains(body, marker) }

// ServedCopyVersion 依据按钮文案判断缓存体属于哪一版文案。
func ServedCopyVersion(body, oldLabel, newLabel string) string {
	switch {
	case strings.Contains(body, newLabel):
		return "new"
	case strings.Contains(body, oldLabel):
		return "old"
	default:
		return "unknown"
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}
