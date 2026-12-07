package api

import (
	"strings"
	"testing"

	"goweb/internal/ssr"
)

func TestAppWiresVersionedSSR(t *testing.T) {
	opt := DefaultOptions()
	opt.BuildNumber = "20261208.1"
	opt.RouteVersion = "route-v4"
	a, err := New(opt, "<b>{{slot:body}}</b>", map[string]string{"foot": "<f/>"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Build.Number != "20261208.1" || a.Build.RouteVersion != "route-v4" {
		t.Fatalf("App 版本接线不对：%+v", a.Build)
	}
	if a.SSR == nil || a.Release == nil {
		t.Fatal("应初始化 SSR 缓存与发布编排")
	}

	snap := ssr.Snapshot{"feed.items": "[1,2,3,4,5,6,7]"}
	dev := ssr.Device{Tier: ssr.TierMobile}
	key := a.SSRKey("/", snap, dev)
	if !strings.Contains(key, "b20261208.1") || !strings.Contains(key, "rroute-v4") || !strings.Contains(key, "dmobile") {
		t.Fatalf("App 生成的键应含当前构建/路由/档位：%s", key)
	}

	calls := 0
	html, hit, err := a.CachedFirstScreen("/", snap, dev, func(tr ssr.Snapshot) (string, error) {
		calls++
		if ssr.ListLen(tr["feed.items"]) != 5 {
			t.Fatalf("api 读路径也应收到裁剪后快照，条数=%d", ssr.ListLen(tr["feed.items"]))
		}
		return "<button>立即抢购</button>", nil
	})
	if err != nil || hit || !strings.Contains(html, "立即抢购") || calls != 1 {
		t.Fatalf("首次应 miss 渲染：hit=%v err=%v calls=%d", hit, err, calls)
	}
	_, hit, err = a.CachedFirstScreen("/", snap, dev, func(ssr.Snapshot) (string, error) {
		calls++
		return "<button>x</button>", nil
	})
	if err != nil || !hit || calls != 1 {
		t.Fatalf("第二次应命中：hit=%v calls=%d err=%v", hit, calls, err)
	}

	// 发布编排经 App 可达：新版本预热后旧键失效。
	next := ssr.Build{Number: "20261208.2", RouteVersion: "route-v4"}
	res, err := a.DeploySSR(next, []ssr.WarmTarget{{
		Spec:   ssr.KeySpec{Build: next, Device: ssr.Device{Tier: ssr.TierDesktop}, Path: "/home", Snapshot: ssr.Snapshot{}},
		Render: func(ssr.Snapshot) (string, error) { return "<html>new-build</html>", nil },
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Warm.Succeeded != 1 || a.Release.Current() != next {
		t.Fatalf("App.DeploySSR 结果不对：%+v current=%+v", res.Warm, a.Release.Current())
	}
}

func TestNewDefaultsVersionWhenEmpty(t *testing.T) {
	opt := DefaultOptions()
	opt.BuildNumber = ""
	opt.RouteVersion = ""
	a, err := New(opt, "x", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Build.Number != "dev" || a.Build.RouteVersion != "route-v1" {
		t.Fatalf("空版本应回落默认：%+v", a.Build)
	}
}
