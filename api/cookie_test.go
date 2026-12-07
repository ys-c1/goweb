package api

import (
	"testing"

	"goweb/internal/cookiex"
	"goweb/internal/domain"
)

func reg(t *testing.T) *domain.Registry {
	t.Helper()
	reg, err := domain.New(domain.Config{
		ParentDomain: "example.co",
		Subdomains:   []domain.Entry{{Host: "www.example.co"}, {Host: "form.example.co"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestDefaultOptionsStayHostOnly(t *testing.T) {
	a := newApp(t)
	c := a.LoginCookie("ann")
	if c.Domain != "" || c.Name != cookiex.CookieName || !c.HttpOnly || !c.Secure {
		t.Fatalf("默认必须是 host-only 且带安全属性：%+v", c)
	}
}

func TestDomainScopeRequiresRegistry(t *testing.T) {
	opt := DefaultOptions()
	opt.CookieScope = cookiex.Domain
	if _, err := New(opt, "x", nil); err == nil {
		t.Fatal("Domain 模式缺 Registry 必须报错，杜绝硬编码域名")
	}
}

func TestDomainScopeCookieCoversSubdomains(t *testing.T) {
	opt := DefaultOptions()
	opt.CookieScope = cookiex.Domain
	opt.Registry = reg(t)
	a, err := New(opt, "x", nil)
	if err != nil {
		t.Fatal(err)
	}
	c := a.LoginCookie("ann")
	if c.Domain != "example.co" {
		t.Fatalf("父域必须取自热更清单：%q", c.Domain)
	}
	// 清单热更后，新下发的 cookie 父域跟随配置，无需改代码。
	if err := opt.Registry.Replace(domain.Config{
		ParentDomain: "example.co",
		Subdomains:   []domain.Entry{{Host: "insure.example.co"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := a.CookieOptions().ParentDomain; got != "example.co" {
		t.Fatalf("热更后父域读取应一致：%s", got)
	}
}

func TestLogoutCookieSameScope(t *testing.T) {
	opt := DefaultOptions()
	opt.CookieScope = cookiex.Domain
	opt.Registry = reg(t)
	a, _ := New(opt, "x", nil)
	c := a.LogoutCookie()
	if c.Domain != "example.co" || c.MaxAge != -1 {
		t.Fatalf("注销 cookie 作用域须与签发一致：%+v", c)
	}
}
