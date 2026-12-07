package cookiex

import (
	"net/http"
	"testing"
	"time"

	"goweb/internal/domain"
)

func newReg(t *testing.T) *domain.Registry {
	t.Helper()
	reg, err := domain.New(domain.Config{
		ParentDomain: "example.co",
		Subdomains: []domain.Entry{
			{Host: "www.example.co"}, {Host: "form.example.co"}, {Host: "pay.example.co"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestHostOnlyCookieScopedToSingleHost(t *testing.T) {
	c := New("sid-1", Options{Scope: HostOnly, TTL: time.Hour})
	if c.Domain != "" {
		t.Fatalf("HostOnly 不得带 Domain 属性，实为 %q", c.Domain)
	}
	assertSecureAttrs(t, c)
	// 浏览器规则：host-only cookie 只回传签发主机。
	jar := map[string]*http.Cookie{}
	store(jar, "www.example.co", c)
	if !willSend(jar, "www.example.co") {
		t.Fatal("主站自身应携带")
	}
	if willSend(jar, "form.example.co") {
		t.Fatal("host-only cookie 不得回传到子域——这就是重复登录的根因")
	}
}

func TestDomainCookieCoversEveryBusinessSubdomain(t *testing.T) {
	reg := newReg(t)
	opt, ok := ScopeFor(reg, "www.example.co")
	if !ok {
		t.Fatal("同树下主机应可签父域 cookie")
	}
	opt.TTL = time.Hour
	c := New("sid-2", opt)
	if c.Domain != "example.co" {
		t.Fatalf("Domain 应为裸父域，实为 %q", c.Domain)
	}
	assertSecureAttrs(t, c)

	jar := map[string]*http.Cookie{}
	store(jar, "www.example.co", c)
	for _, h := range []string{"www.example.co", "form.example.co", "pay.example.co", "example.co"} {
		if !willSend(jar, h) {
			t.Fatalf("父域 cookie 必须覆盖 %s，否则该子域仍要求重新登录", h)
		}
	}
	if willSend(jar, "other.com") || willSend(jar, "example.co.other.com") {
		t.Fatal("域外主机绝不能收到该 cookie")
	}
}

func TestScopeForRejectsOutOfTreeHost(t *testing.T) {
	reg := newReg(t)
	if _, ok := ScopeFor(reg, "evil.other.com"); ok {
		t.Fatal("父域树外的主机不允许签共享 cookie")
	}
}

func TestClearMatchesIssuanceScope(t *testing.T) {
	reg := newReg(t)
	opt, _ := ScopeFor(reg, "form.example.co")
	opt.TTL = time.Hour
	c := Clear(opt)
	if c.Domain != "example.co" || c.MaxAge != -1 {
		t.Fatalf("注销 cookie 作用域须与签发一致且立即过期：%+v", c)
	}
}

func TestSameSiteNoneRequiresSecure(t *testing.T) {
	c := New("sid", Options{Scope: HostOnly, TTL: time.Hour, SameSite: http.SameSiteNoneMode})
	if !c.Secure || c.SameSite != http.SameSiteNoneMode {
		t.Fatal("SameSite=None 必须同时 Secure，浏览器否则拒收")
	}
}

func assertSecureAttrs(t *testing.T, c *http.Cookie) {
	t.Helper()
	if !c.HttpOnly || !c.Secure || c.Path != "/" || c.Name != CookieName {
		t.Fatalf("安全属性不完整：%+v", c)
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("默认 SameSite 应为 Lax：%v", c.SameSite)
	}
}

// ---- 最小浏览器 cookie 匹配模型，按 RFC 6265 5.1.3 的域匹配规则断言行为 ----

// store 模拟 Set-Cookie 入库：Domain 为空即 host-only，否则按域 cookie 存。
func store(jar map[string]*http.Cookie, issuer string, c *http.Cookie) {
	if c.Domain == "" {
		jar["host:"+issuer] = c
		return
	}
	jar["domain:"+c.Domain] = c
}

// willSend 模拟请求 host 时浏览器是否回传该 cookie。
func willSend(jar map[string]*http.Cookie, host string) bool {
	for k := range jar {
		if len(k) > 5 && k[:5] == "host:" {
			if k[5:] == host {
				return true
			}
			continue
		}
		domain := k[len("domain:"):]
		if host == domain || (len(host) > len(domain)+1 && host[len(host)-len(domain)-1:] == "."+domain) {
			return true
		}
	}
	return false
}
