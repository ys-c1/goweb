package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"goweb/internal/cookiex"
	"goweb/internal/domain"
	"goweb/internal/session"
)

func newAuth(t *testing.T) (*Authenticator, *domain.Registry) {
	t.Helper()
	reg, err := domain.New(domain.Config{
		ParentDomain: "example.co",
		Subdomains: []domain.Entry{
			{Host: "www.example.co"}, {Host: "form.example.co"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Authenticator{Sessions: session.New(time.Hour), Registry: reg}, reg
}

func reqWith(host, sid string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/form/order", nil)
	r.Host = host
	if sid != "" {
		r.AddCookie(&http.Cookie{Name: cookiex.CookieName, Value: sid})
	}
	return r
}

func TestRejectsMissingAndInvalidSession(t *testing.T) {
	a, _ := newAuth(t)
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("无会话不应放行")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, reqWith("form.example.co", ""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("无会话应 401，实为 %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, reqWith("form.example.co", "bogus"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("无效会话应 401，实为 %d", rec.Code)
	}
}

func TestAllowsValidSessionOnListedSubdomain(t *testing.T) {
	a, _ := newAuth(t)
	sid := a.Sessions.Create("ann")
	called := false
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, reqWith("form.example.co", sid))
	if rec.Code != http.StatusOK || !called {
		t.Fatalf("清单内子域持有效会话应放行，code=%d", rec.Code)
	}
}

func TestRejectsHostOutsideHotList(t *testing.T) {
	a, _ := newAuth(t)
	sid := a.Sessions.Create("ann")
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	rec := httptest.NewRecorder()
	// 即便 cookie 因域作用域被浏览器带到同树下的未登记主机，服务端清单仍拒绝。
	h.ServeHTTP(rec, reqWith("legacy.example.co", sid))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("清单外主机应 403，实为 %d——服务端准入是域 cookie 暴露面的兜底", rec.Code)
	}
}

func TestSessionRenews(t *testing.T) {
	a, _ := newAuth(t)
	sid := a.Sessions.Create("ann")
	if _, err := a.Session(reqWith("form.example.co", sid)); err != nil {
		t.Fatalf("有效会话应可取：%v", err)
	}
	if _, err := a.Sessions.Get(sid); err != nil {
		t.Fatalf("续期后会话应仍在：%v", err)
	}
}
