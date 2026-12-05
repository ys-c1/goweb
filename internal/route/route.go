// Package route 做前端路由：路径匹配、参数解析与守卫链。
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

// Route 是一条路由规则。
type Route struct {
	Pattern string
	Guards  []Guard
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

// Guard 给最近注册的路由挂一个守卫。
func (r *Router) Guard(g Guard) *Router {
	if len(r.routes) == 0 {
		return r
	}
	i := len(r.routes) - 1
	r.routes[i].Guards = append(r.routes[i].Guards, g)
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

// Outcome 是路由解析的三态结果：命中、未匹配、被守卫拦截。
// 未匹配与拦截需要落到不同的兜底策略，不能再合并成一个布尔值。
type Outcome int

const (
	OutcomeHit Outcome = iota
	OutcomeMissing
	OutcomeDenied
)

// ResolveOutcome 按注册顺序匹配，返回路由下标、参数与三态结果。
func (r *Router) ResolveOutcome(path string) (int, []Param, Outcome) {
	for i, rt := range r.routes {
		params, ok := match(rt.Pattern, path)
		if !ok {
			continue
		}
		for _, g := range rt.Guards {
			if !g(path) {
				return i, params, OutcomeDenied
			}
		}
		return i, params, OutcomeHit
	}
	return -1, nil, OutcomeMissing
}

// Resolve 保留原有四返回值形式，内部走 ResolveOutcome。
func (r *Router) Resolve(path string) (int, []Param, bool, bool) {
	idx, params, outcome := r.ResolveOutcome(path)
	switch outcome {
	case OutcomeHit:
		return idx, params, true, false
	case OutcomeDenied:
		return idx, params, false, true
	default:
		return -1, nil, false, false
	}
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
