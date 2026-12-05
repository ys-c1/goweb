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

// Verdict 是守卫的判定结果。
//
// 登录态必须分三态判定：未登录、已过期、校验失败。
// 三态各有归宿（见 Gate.Handle），任何失败路径都必须落进其中之一，
// 不能出现既不通过也不拦截的中间态。
type Verdict int

const (
	// VerdictAllow 放行。
	VerdictAllow Verdict = iota
	// VerdictLogin 未登录：跳登录页。
	VerdictLogin
	// VerdictExpired 已过期：先尝试续期，仍失败才跳登录页并说明原因。
	VerdictExpired
	// VerdictRetry 校验失败：原地重试，不能当未登录把用户踢掉。
	VerdictRetry
)

func (v Verdict) String() string {
	switch v {
	case VerdictAllow:
		return "allow"
	case VerdictLogin:
		return "login"
	case VerdictExpired:
		return "expired"
	case VerdictRetry:
		return "retry"
	default:
		return fmt.Sprintf("verdict(%d)", int(v))
	}
}

// Blocked 表示守卫没有放行。
func (v Verdict) Blocked() bool { return v != VerdictAllow }

// Guard 判定一次路由访问，返回三态之一或放行。
type Guard func(path string) Verdict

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

// Resolve 按注册顺序匹配，返回路由下标、参数、首个非放行的判定与是否命中。
// 命中路由但守卫未放行时，found 仍为 true，判定就是该守卫给出的三态。
func (r *Router) Resolve(path string) (idx int, params []Param, verdict Verdict, found bool) {
	for i, rt := range r.routes {
		ps, ok := match(rt.Pattern, path)
		if !ok {
			continue
		}
		for _, g := range rt.Guards {
			// 守卫自身缺失时按校验失败处理：原地重试，不能误当未登录。
			if g == nil {
				return i, ps, VerdictRetry, true
			}
			if v := g(path); v.Blocked() {
				return i, ps, v, true
			}
		}
		return i, ps, VerdictAllow, true
	}
	return -1, nil, VerdictAllow, false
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
