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

// DefaultVersion 是未显式指定路由版本时的默认值。
const DefaultVersion = "route-v1"

// Router 是路由表。
type Router struct {
	// Version 是路由表的发布版本（模式/参数/守卫/菜单变化时递增），
	// 必须进入 SSR 缓存键：SPA 路由换版后，同一路径对应的首屏结构也会变。
	Version string
	routes  []Route
}

// New 建路由表。
func New() *Router { return &Router{Version: DefaultVersion} }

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

// Resolve 按注册顺序匹配，返回路由下标、参数与是否被守卫拦截。
func (r *Router) Resolve(path string) (int, []Param, bool, bool) {
	for i, rt := range r.routes {
		params, ok := match(rt.Pattern, path)
		if !ok {
			continue
		}
		for _, g := range rt.Guards {
			if !g(path) {
				return i, params, false, true
			}
		}
		return i, params, true, false
	}
	return -1, nil, false, false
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
