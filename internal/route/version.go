package route

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// SetVersion 设置路由表发布版本并返回自身，便于链式注册。
// 传空白值时回落到 DefaultVersion。
func (r *Router) SetVersion(v string) *Router {
	v = strings.TrimSpace(v)
	if v == "" {
		v = DefaultVersion
	}
	r.Version = v
	return r
}

// VersionOr 返回路由版本；零值（例如手动构造的 Router）按默认版本处理。
func (r *Router) VersionOr() string {
	if strings.TrimSpace(r.Version) == "" {
		return DefaultVersion
	}
	return r.Version
}

// Fingerprint 按注册顺序对路由表结构做确定性摘要：
// 每条路由贡献模式串与守卫数量（守卫是函数，不参与哈希，避免地址不确定性）。
// 新增/删除/改写模式、或给路由挂守卫都会改变指纹，可用于核对“路由确实换了版”。
func (r *Router) Fingerprint() string {
	h := sha256.New()
	fmt.Fprintf(h, "goweb/route-table/v1\nroutes=%d\n", len(r.routes))
	for i, rt := range r.routes {
		fmt.Fprintf(h, "%d\t%s\tguards=%d\n", i, rt.Pattern, len(rt.Guards))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// RouteCount 返回已注册路由条数。
func (r *Router) RouteCount() int { return len(r.routes) }
