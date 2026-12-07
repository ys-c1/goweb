// Package cookiex 构造会话 cookie，作用域由配置决定而不是写死在登录处理里。
// 两版策略在这里并排落地：HostOnly（不共享）与 Domain（父域共享），同一套安全属性。
package cookiex

import (
	"net/http"
	"strings"
	"time"

	"goweb/internal/domain"
)

// CookieName 是会话标识 cookie 的固定名字；带 __Secure- 前缀，强制 HTTPS 且满足前缀约束。
const CookieName = "__Secure-sid"

// Scope 决定 cookie 作用域。
type Scope int

const (
	// HostOnly 不设 Domain 属性：浏览器只回传给签发主机本身，子域拿不到，即“不共享版”。
	HostOnly Scope = iota
	// Domain 设 Domain=父域：父域及全部业务子域都会携带，即“共享版”。
	Domain
)

// Options 是 cookie 下发参数，全部来自应用配置，禁止在调用点硬编码域名。
type Options struct {
	Scope       Scope
	ParentDomain string // 仅 Scope=Domain 时使用，取自 domain.Registry
	TTL          time.Duration
	// SameSite 零值默认 Lax；跨站回跳需要登录态时由配置显式调到 None（同时必须 Secure）。
	SameSite http.SameSite
}

// New 构造会话 cookie。sid 是 session.Store.Create 返回的不透明会话 ID。
func New(sid string, opt Options) *http.Cookie {
	sameSite := opt.SameSite
	if sameSite == 0 {
		sameSite = http.SameSiteLaxMode
	}
	c := &http.Cookie{
		Name:     CookieName,
		Value:    sid,
		Path:     "/",
		MaxAge:   int(opt.TTL.Seconds()),
		HttpOnly: true, // JS 读不到，压缩 XSS 偷 token 的面
		Secure:   true, // 仅 HTTPS，__Secure- 前缀的硬性要求
		SameSite: sameSite,
	}
	if opt.Scope == Domain {
		// 不带头点；现代浏览器按“父域及其子域”处理，RFC 6265bis 已废弃前导点写法。
		c.Domain = opt.ParentDomain
	}
	return c
}

// Clear 返回一枚用于注销的过期 cookie，作用域须与签发时一致，否则浏览器不会覆盖。
func Clear(opt Options) *http.Cookie {
	c := New("", opt)
	c.MaxAge = -1
	c.Expires = time.Unix(0, 0)
	c.Value = ""
	return c
}

// Read 从请求里取会话 ID；不存在返回空串。
func Read(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// ScopeFor 依据注册表与当前请求主机判断该主机能否被共享 cookie 覆盖。
// 返回 ok=false 表示主机不在父域树下，此时只能签 HostOnly 或直接拒绝。
func ScopeFor(reg *domain.Registry, host string) (Options, bool) {
	h := stripPort(strings.ToLower(host))
	if !reg.InScope(h) {
		return Options{}, false
	}
	return Options{Scope: Domain, ParentDomain: reg.ParentDomain()}, true
}

func stripPort(host string) string {
	if i := strings.LastIndex(host, ":"); i >= 0 {
		return host[:i]
	}
	return host
}
