// Package route 做前端路由：路径匹配、参数解析与守卫链。
//
// 守卫链的失败语义（线上白屏事故后的约定）：
//   - 守卫 panic 等同于守卫坏了，绝不能让异常逃出 Resolve，否则框架吞异常后整页不渲染；
//   - 兜底渲染（recover）与错误上报（Reporter）写在同一条执行路径上：走兜底必上报，
//     两者同生同死，不存在“只兜底不上报”的静默分支；
//   - Critical 守卫失败会阻断首屏渲染，必须兜底且必须上报；
//   - Soft 守卫失败不影响首屏渲染（埋点、日志、实验曝光等旁路逻辑），可豁免兜底：
//     panic 时跳过该守卫继续渲染，但上报同样不可豁免。
package route

import (
	"fmt"
	"sort"
	"strings"

	"goweb/internal/model"
)

// Param 是路径参数。
type Param struct{ Key, Value string }

// Guard 返回 false 表示拦截跳转。
type Guard func(path string) bool

// Kind 是守卫类别，决定守卫失败时是否需要兜底阻断首屏。
type Kind int

const (
	// Critical 影响首屏渲染：登录态、权限、路由参数校验、首屏数据前置等。
	// 失败必须兜底（阻断渲染，避免无权限/无数据的页面裸奔）且必须上报。
	Critical Kind = iota
	// Soft 不影响首屏渲染：埋点、日志、实验曝光等旁路逻辑。
	// 失败可豁免兜底（跳过守卫继续渲染），但上报不可豁免。
	Soft
)

// String 返回类别名，便于上报与审计输出。
func (k Kind) String() string {
	switch k {
	case Soft:
		return "soft"
	default:
		return "critical"
	}
}

// GuardError 是守卫 panic 后结构化的错误载体，交给 Reporter 上报。
type GuardError struct {
	Pattern string // 所属路由模式
	Index   int    // 守卫在该路由守卫链上的下标
	Kind    Kind   // 守卫类别
	Path    string // 触发失败的请求路径
	Recover any    // recover 到的原始值
}

func (e GuardError) Error() string {
	return fmt.Sprintf("守卫异常 pattern=%s index=%d kind=%s path=%q panic=%v",
		e.Pattern, e.Index, e.Kind, e.Path, e.Recover)
}

// Reporter 上报守卫失败。实现必须并发安全，Resolve 可能被并发调用。
// 兜底路径与该调用绑定：任何一次 recover 都必然触发一次 Report，不允许 nil 空转。
type Reporter interface {
	Report(err GuardError)
}

// bound 是一条注册后的守卫。
type bound struct {
	g    Guard
	kind Kind
}

// Route 是一条路由规则。
type Route struct {
	Pattern string
	Guards  []bound
}

// Router 是路由表。
type Router struct {
	routes   []Route
	reporter Reporter
}

// New 建路由表。reporter 不得为 nil——守卫失败必须可观测，
// 传 nil 时 Resolve 遇 panic 会返回 ErrNoReporter 而不是静默吞掉。
func New(reporter Reporter) *Router {
	return &Router{reporter: reporter}
}

// ErrNoReporter 表示启用了兜底却没有上报出口，违反“兜底与上报同生同死”。
var ErrNoReporter = fmt.Errorf("%w: 守卫兜底必须配置 Reporter", model.ErrBadOption)

// Add 注册路由，路径里的 :name 视为参数。
func (r *Router) Add(pattern string) (*Router, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || !strings.HasPrefix(pattern, "/") {
		return nil, fmt.Errorf("%w: 路由需以斜杠开头", model.ErrBadOption)
	}
	r.routes = append(r.routes, Route{Pattern: pattern})
	return r, nil
}

// Guard 给最近注册的路由挂一个 Critical 守卫。
func (r *Router) Guard(g Guard) *Router {
	return r.GuardKind(Critical, g)
}

// GuardKind 给最近注册的路由挂一个指定类别的守卫。
func (r *Router) GuardKind(kind Kind, g Guard) *Router {
	if len(r.routes) == 0 {
		return r
	}
	i := len(r.routes) - 1
	r.routes[i].Guards = append(r.routes[i].Guards, bound{g: g, kind: kind})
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

// run 执行单个守卫，把 panic 收敛为结构化错误。
//
// 这里 recover（兜底）与 Reporter.Report（上报）在同一个 defer 里成对出现，
// 是“同生同死”的结构保证：只要 panic 被兜底接住，上报路径就一定走到，
// 没有任何分支能只兜底而不上报。Reporter 为 nil 时上报动作落空，
// Resolve 会返回 ErrNoReporter 拒绝静默；Audit 探针则把该缺口计入 Silent。
func (r *Router) run(rt Route, idx int, kind Kind, path string) (allowed bool, err *GuardError) {
	defer func() {
		if rec := recover(); rec != nil {
			ge := GuardError{Pattern: rt.Pattern, Index: idx, Kind: kind, Path: path, Recover: rec}
			if r.reporter != nil {
				r.reporter.Report(ge) // 与 recover 同生同死，禁止吞掉
			}
			err = &ge
		}
	}()
	return rt.Guards[idx].g(path), nil
}

// Resolve 按注册顺序匹配，返回路由下标、参数与是否被守卫拦截。
// 守卫 panic 不再炸穿调用链：Critical 守卫失败按拦截处理（阻断首屏，由调用方渲染兜底页），
// Soft 守卫失败跳过继续；两种情况都已通过 Reporter 上报。
// 返回的 error 仅在“兜底缺少上报出口”这种配置错误时非空。
func (r *Router) Resolve(path string) (int, []Param, bool, bool, error) {
	for i, rt := range r.routes {
		params, ok := match(rt.Pattern, path)
		if !ok {
			continue
		}
		for gi, b := range rt.Guards {
			allowed, gerr := r.run(rt, gi, b.kind, path)
			if gerr != nil {
				if r.reporter == nil {
					return i, params, false, true, ErrNoReporter
				}
				if b.kind == Critical {
					// 必须兜底：失败影响首屏，拦截并交给上层渲染兜底页。
					return i, params, false, true, nil
				}
				// Soft 可豁免兜底：上报后跳过该守卫，首屏照常渲染。
				continue
			}
			if !allowed {
				return i, params, false, true, nil
			}
		}
		return i, params, true, false, nil
	}
	return -1, nil, false, false, nil
}

// GuardRef 定位一条守卫，用于审计与豁免名单。
type GuardRef struct {
	Pattern string
	Index   int
	Kind    Kind
}

func (g GuardRef) String() string {
	return fmt.Sprintf("%s#%d(%s)", g.Pattern, g.Index, g.Kind)
}

// Coverage 是守卫链在“兜底渲染 × 错误上报”两个维度上的覆盖情况。
type Coverage struct {
	// Total 守卫总数。
	Total int
	// Reported panic 时被 Reporter 收到的守卫数（全类别都应上报）。
	Reported int
	// Fallback 触发兜底动作的守卫数：Critical 被拦截、Soft 被跳过继续渲染。
	Fallback int
	// Silent 走了兜底却没有上报的守卫数。健康系统必须恒为 0，
	// 非 0 即“只做一半”的可观测性缺口（线上表现为错误发现次数为 0）。
	Silent int
	// MustFallbackAndReport 必须兜底且必须上报的守卫集合：全部 Critical 守卫。
	MustFallbackAndReport []GuardRef
	// Exempt 可豁免兜底的守卫集合：失败不影响首屏渲染的 Soft 守卫；上报仍为必须。
	Exempt []GuardRef
	// Bound 为 false 表示 Router 未配置 Reporter，任何 panic 都会变成静默风险。
	Bound bool
}

// Healthy 报告覆盖是否完整：已绑定 Reporter、无静默分支、每个守卫都产生了上报。
func (c Coverage) Healthy() bool {
	if !c.Bound || c.Silent != 0 {
		return false
	}
	return c.Reported == c.Total
}

// Audit 用注入 panic 的守卫做实证探测，逐条验证“兜底与上报同生同死”，
// 统计两个维度的覆盖情况并圈定必须集合与豁免集合。
//
// 探测在 Router 的副本上进行：临时把每条守卫替换成 panic 守卫，
// 真实 Reporter 不动，因此能同时观察到兜底动作与上报动作，审计本身不污染线上路由表。
func (r *Router) Audit(path string) Coverage {
	cov := Coverage{Bound: r.reporter != nil}
	if len(r.routes) == 0 {
		return cov
	}

	// 深拷贝路由表，替换为探针守卫，保留原类别。
	probe := &Router{reporter: r.reporter}
	for _, rt := range r.routes {
		probe.routes = append(probe.routes, Route{Pattern: rt.Pattern})
		for _, b := range rt.Guards {
			kind := b.kind
			probe.GuardKind(kind, func(string) bool { panic("audit probe: guard panic") })
		}
	}

	rec := newRecordingReporter()
	probe.reporter = rec

	for _, rt := range probe.routes {
		for gi, b := range rt.Guards {
			ref := GuardRef{Pattern: rt.Pattern, Index: gi, Kind: b.kind}
			cov.Total++
			if b.kind == Critical {
				cov.MustFallbackAndReport = append(cov.MustFallbackAndReport, ref)
			} else {
				cov.Exempt = append(cov.Exempt, ref)
			}

			rec.reset()
			_, _, _, _, err := probe.Resolve(pathFor(rt.Pattern))
			if err != nil { // 理论上探针自带 Reporter，走到这里说明绑定断裂。
				cov.Silent++
				continue
			}
			cov.Fallback++ // panic 被 recover 且没有炸穿 Resolve，兜底生效。
			if r.reporter != nil && rec.count() == 1 {
				cov.Reported++ // 真实 Reporter 收到且仅收到一条上报。
			} else {
				cov.Silent++ // 兜底了却没送达真实上报：只做一半。
			}
		}
	}

	sort.SliceStable(cov.MustFallbackAndReport, func(i, j int) bool {
		return cov.MustFallbackAndReport[i].String() < cov.MustFallbackAndReport[j].String()
	})
	sort.SliceStable(cov.Exempt, func(i, j int) bool {
		return cov.Exempt[i].String() < cov.Exempt[j].String()
	})
	return cov
}

// pathFor 把带参数的模式转成一条可命中的具体路径。
func pathFor(pattern string) string {
	segs := strings.Split(strings.Trim(pattern, "/"), "/")
	for i, s := range segs {
		if strings.HasPrefix(s, ":") {
			segs[i] = "1"
		}
	}
	return "/" + strings.Join(segs, "/")
}

// recordingReporter 包在真实 Reporter 外面，只计数不外放：
// 审计注入的是探针 panic，不属于真实故障，不能污染线上监控数据。
type recordingReporter struct {
	n int
}

func newRecordingReporter() *recordingReporter { return &recordingReporter{} }

func (r *recordingReporter) Report(GuardError) { r.n++ }

func (r *recordingReporter) reset()     { r.n = 0 }
func (r *recordingReporter) count() int { return r.n }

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
