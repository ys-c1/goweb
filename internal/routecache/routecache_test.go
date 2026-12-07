package routecache

import (
	"testing"

	"goweb/internal/ssr"
)

func TestPerRouteIsolation(t *testing.T) {
	c := New(0)
	if _, ok := c.Put("/home", "/home", ssr.Snapshot{"hero": "home"}, 100); !ok {
		t.Fatal("写 /home 应成功")
	}
	if _, ok := c.Put("/settings", "/settings", ssr.Snapshot{"hero": "settings"}, 100); !ok {
		t.Fatal("写 /settings 应成功")
	}
	// 用 /home 的键去 /settings 取，必须不命中。
	if e, ok := c.Get("/settings", "/home", ssr.Snapshot{"hero": "home"}, 100); ok {
		t.Fatalf("不应跨路由命中，拿到 %v", e)
	}
	// 各自命中自己的。
	if e, ok := c.Get("/settings", "/settings", ssr.Snapshot{"hero": "settings"}, 100); !ok || e.State["hero"] != "settings" {
		t.Fatalf("/settings 应命中自己的缓存，实为 %v %v", e, ok)
	}
}

func TestEmptyRouteRejected(t *testing.T) {
	c := New(0)
	if _, ok := c.Put("", "/p", ssr.Snapshot{"a": "1"}, 0); ok {
		t.Fatal("空路由应拒绝")
	}
	if _, ok := c.Get("", "/p", ssr.Snapshot{"a": "1"}, 0); ok {
		t.Fatal("空路由不应命中")
	}
}

func TestSameStateDifferentRouteDistinct(t *testing.T) {
	a := Key("/a", "/p", ssr.Snapshot{"x": "1"})
	b := Key("/b", "/p", ssr.Snapshot{"x": "1"})
	if a == b {
		t.Fatal("不同路由即使路径与状态相同，键也必须不同")
	}
}

func TestTTL(t *testing.T) {
	c := New(3000)
	c.Put("/p", "/p", ssr.Snapshot{"a": "1"}, 0)
	if _, ok := c.Get("/p", "/p", ssr.Snapshot{"a": "1"}, 2500); !ok {
		t.Fatal("窗口内应命中")
	}
	if _, ok := c.Get("/p", "/p", ssr.Snapshot{"a": "1"}, 3500); ok {
		t.Fatal("超时后不应命中")
	}
}

func TestRoutes(t *testing.T) {
	c := New(0)
	c.Put("/a", "/a", ssr.Snapshot{"x": "1"}, 0)
	c.Put("/b", "/b", ssr.Snapshot{"x": "2"}, 0)
	if got := c.Routes(); len(got) != 2 {
		t.Fatalf("应有两条路由缓存，实为 %v", got)
	}
}
