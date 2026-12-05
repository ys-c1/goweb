// Package route 做前端路由：路径匹配、参数解析与守卫链。
package route

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"goweb/internal/model"
)

// Param 是路径参数。
type Param struct{ Key, Value string }

// Guard 返回 false 表示拦截跳转。
type Guard func(path string) bool

// GuardSpec 是一个守卫及其分类信息。
// Remote 表示守卫依赖远程校验；Cost 是该守卫的最长校验耗时。
// 零值表示同步、本地、无耗时。
type GuardSpec struct {
	Fn     Guard
	Remote bool
	Cost   time.Duration
}

// Route 是一条路由规则。
type Route struct {
	Pattern string
	// Guards 是未分类的守卫，一律按硬层处理（与历史 API 兼容）。
	Guards []Guard
	// GuardSpecs 是带远程标记与耗时的守卫。
	GuardSpecs []GuardSpec
}

// Router 是路由表。
type Router struct {
	routes []Route
}

// New 建路由表。
func New() *Router { return &Router{} }

// Add 注册路由，路径里的 :name 视为参数。
func (r *Router) Add(pattern string) (*Router, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || !strings.HasPrefix(pattern, "/") {
		return nil, fmt.Errorf("%w: 路由需以斜杠开头", model.ErrBadOption)
	}
	r.routes = append(r.routes, Route{Pattern: pattern})
	return r, nil
}

// Guard 给最近注册的路由挂一个硬层（本地、前置）守卫。
func (r *Router) Guard(g Guard) *Router {
	if len(r.routes) == 0 {
		return r
	}
	i := len(r.routes) - 1
	r.routes[i].Guards = append(r.routes[i].Guards, g)
	return r
}

// GuardRemote 给最近注册的路由挂一个软层守卫：依赖远程校验。
// cost 是该守卫的最长校验耗时，用于判定能否落进首屏预算。
func (r *Router) GuardRemote(g Guard, cost time.Duration) *Router {
	if len(r.routes) == 0 {
		return r
	}
	i := len(r.routes) - 1
	r.routes[i].GuardSpecs = append(r.routes[i].GuardSpecs, GuardSpec{Fn: g, Remote: true, Cost: cost})
	return r
}

// GuardLocal 给最近注册的路由挂一个带耗时的硬层（本地）守卫。
func (r *Router) GuardLocal(g Guard, cost time.Duration) *Router {
	if len(r.routes) == 0 {
		return r
	}
	i := len(r.routes) - 1
	r.routes[i].GuardSpecs = append(r.routes[i].GuardSpecs, GuardSpec{Fn: g, Cost: cost})
	return r
}

func match(pattern, path string) ([]Param, bool) {
	ps := strings.Split(strings.Trim(pattern, "/"), "/")
	xs := strings.Split(strings.Trim(path, "/"), "/")
	if len(ps) != len(xs) {
		return nil, false
	}
	var out []Param
	for i, p := range ps {
		if strings.HasPrefix(p, ":") {
			if xs[i] == "" {
				return nil, false
			}
			out = append(out, Param{Key: strings.TrimPrefix(p, ":"), Value: xs[i]})
			continue
		}
		if p != xs[i] {
			return nil, false
		}
	}
	return out, true
}

// GuardWindow 是硬/软两层的可划分区域。
// 硬层在渲染前置执行，其最长单个守卫决定前置耗时；首屏预算扣掉它之后，
// 余下的 Room 就是软层单个守卫可用的最长校验耗时。差为负时区域为空，
// 任何依赖远程的守卫都放不进软层。
type GuardWindow struct {
	Budget  time.Duration // 首屏预算
	HardMax time.Duration // 硬层单个守卫的最长耗时
	Room    time.Duration // 软层单个守卫可用的最长耗时
	Empty   bool          // 区域为空（预算减去硬层最长耗时小于零）
}

// Window 按一组守卫与首屏预算框出软层区域。
func Window(gs []GuardSpec, budget time.Duration) GuardWindow {
	var hard time.Duration
	for _, g := range gs {
		if g.Remote {
			continue
		}
		if g.Cost > hard {
			hard = g.Cost
		}
	}
	w := GuardWindow{Budget: budget, HardMax: hard, Room: budget - hard}
	if budget <= 0 || w.Room < 0 {
		w.Room, w.Empty = 0, true
	}
	return w
}

// Suitable 报告一个软层守卫是否落进区域：区域非空且其最长耗时不超过余量。
func (w GuardWindow) Suitable(g GuardSpec) bool {
	return !w.Empty && g.Cost <= w.Room
}

// Fits 报告全部软层守卫是否都落进区域。
func (w GuardWindow) Fits(gs []GuardSpec) bool {
	for _, g := range gs {
		if !w.Suitable(g) {
			return false
		}
	}
	return true
}

// Plan 是一条路由的守卫排布。
// Hard 前置渲染，Soft 与首屏数据加载并行；Window/Fits 说明该排布能否
// 同时满足不闪屏与首屏预算。
type Plan struct {
	Index  int
	Params []Param
	Found  bool
	Hard   []GuardSpec
	Soft   []GuardSpec
	Window GuardWindow
	Fits   bool
}

// Plan 匹配路径并给出两层排布。不依赖远程的守卫进硬层，依赖远程的进软层；
// 软层单个守卫不得超过「首屏预算减去硬层最长单个守卫」的余量。
func (r *Router) Plan(path string, budget time.Duration) Plan {
	for i, rt := range r.routes {
		params, ok := match(rt.Pattern, path)
		if !ok {
			continue
		}
		hard, soft := Split(specsOf(rt))
		w := Window(hard, budget)
		return Plan{Index: i, Params: params, Found: true, Hard: hard, Soft: soft,
			Window: w, Fits: w.Fits(soft)}
	}
	return Plan{Index: -1}
}

// Split 按是否依赖远程把守卫分到硬/软两层。
func Split(gs []GuardSpec) (hard, soft []GuardSpec) {
	for _, g := range gs {
		if g.Remote {
			soft = append(soft, g)
			continue
		}
		hard = append(hard, g)
	}
	return hard, soft
}

// specsOf 把路由上的两种守卫表示合并成同一序列；未分类守卫视为硬层。
func specsOf(rt Route) []GuardSpec {
	out := make([]GuardSpec, 0, len(rt.Guards)+len(rt.GuardSpecs))
	for _, g := range rt.Guards {
		out = append(out, GuardSpec{Fn: g})
	}
	out = append(out, rt.GuardSpecs...)
	return out
}

// Resolve 只执行硬层守卫：先于渲染完成，未通过即拦截，不会先渲染再踢回。
// 软层不在这里串行执行，调用方拿 Plan 的 Soft 用 CheckSoft 与数据加载并行跑，
// 避免远程校验拖慢首屏。
func (r *Router) Resolve(path string) (int, []Param, bool, bool) {
	for i, rt := range r.routes {
		params, ok := match(rt.Pattern, path)
		if !ok {
			continue
		}
		for _, g := range specsOf(rt) {
			if g.Remote {
				continue
			}
			if !g.Fn(path) {
				return i, params, false, true
			}
		}
		return i, params, true, false
	}
	return -1, nil, false, false
}

// CheckSoft 并发执行软层守卫，全部通过才放行。
// 它应当与页面数据加载并行调用，而不是串在渲染之前。
func CheckSoft(path string, soft []GuardSpec) bool {
	if len(soft) == 0 {
		return true
	}
	ok := make([]bool, len(soft))
	var wg sync.WaitGroup
	for i, g := range soft {
		wg.Add(1)
		go func(i int, g GuardSpec) {
			defer wg.Done()
			ok[i] = g.Fn(path)
		}(i, g)
	}
	wg.Wait()
	for _, v := range ok {
		if !v {
			return false
		}
	}
	return true
}

// Rank 按路径段数排序，用于生成导航菜单（段数少的在前，同段数按字母序）。
func (r *Router) Rank() []string {
	out := make([]string, 0, len(r.routes))
	for _, rt := range r.routes {
		out = append(out, rt.Pattern)
	}
	sort.SliceStable(out, func(i, j int) bool {
		si := strings.Count(out[i], "/")
		sj := strings.Count(out[j], "/")
		if si != sj {
			return si < sj
		}
		return out[i] < out[j]
	})
	return out
}
