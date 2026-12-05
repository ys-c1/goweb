// Package route 做前端路由：路径匹配、参数解析与守卫链。
//
// 路径编解码约定（含路径分隔符的参数必须按段编码）：
//   - 构造链接用 BuildPath：每个 :param 的值单独 EncodeSegment，
//     值里的 '/' 变成 %2F，结构斜杠不受影响；
//   - Resolve 接收的是“线上原始路径”（HTTP 场景取 r.URL.EscapedPath()，
//     不要用已被 net/http 解码的 r.URL.Path）；
//   - match 先按 '/' 切段并对齐段数，再对命中的参数段逐段 DecodeSegment
//     还原原值。严禁先对整条路径 Unescape 再切段，否则 %2F 会还原成 '/'，
//     含分隔符的编号仍会被切成两段。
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

// match 在【已编码的线上路径】上匹配：先按 '/' 切段对齐，
// 再把参数段逐段百分号解码。这样值内部编码出的 %2F 不会在切段前
// 被还原成新的分隔符。
func match(pattern, path string) ([]Param, bool) {
	ps := SplitSegments(pattern)
	xs := SplitSegments(path)
	if len(ps) != len(xs) {
		return nil, false
	}
	var out []Param
	for i, p := range ps {
		if key, ok := strings.CutPrefix(p, ":"); ok {
			if xs[i] == "" {
				return nil, false
			}
			// 先拿到原始段，对齐之后才解码；解码失败说明路径段非法，
			// 不能把它当作有效参数绑定。
			value, err := DecodeSegment(xs[i])
			if err != nil {
				return nil, false
			}
			out = append(out, Param{Key: key, Value: value})
			continue
		}
		if p != xs[i] {
			return nil, false
		}
	}
	return out, true
}

// Resolve 按注册顺序匹配，返回路由下标、参数（已逐段解码）与是否被守卫拦截。
// path 应为线上原始（百分号编码）路径；普通无特殊字符的路径同样适用。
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
