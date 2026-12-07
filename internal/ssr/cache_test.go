package ssr

import (
	"errors"
	"sort"
	"testing"
	"time"
)

func TestCacheSetGetHitMiss(t *testing.T) {
	c := NewCache()
	spec := KeySpec{Build: Build{Number: "b1", RouteVersion: "r1"}, Device: Device{Tier: TierDesktop}, Path: "/p", Snapshot: Snapshot{"a": "1"}}
	key := c.Set(spec, "<html>new</html>")
	if got, ok := c.Get(key); !ok || got != "<html>new</html>" {
		t.Fatalf("应命中写入体：%q %v", got, ok)
	}
	if _, ok := c.Get("missing"); ok {
		t.Fatal("不存在的键应未命中")
	}
	st := c.Stats()
	if st.Entries != 1 || st.Hits != 1 || st.Misses != 1 {
		t.Fatalf("统计不对：%+v", st)
	}
}

func TestCacheTTLExpiryWithClock(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	clock := &fakeClock{t: now}
	c := NewCacheWithOptions(CacheOptions{TTL: time.Minute, Now: clock.Now})
	spec := KeySpec{Build: Build{Number: "b1", RouteVersion: "r1"}, Device: Device{Tier: TierMobile}, Path: "/", Snapshot: Snapshot{}}
	key := c.Set(spec, "body")
	clock.t = now.Add(30 * time.Second)
	if _, ok := c.Get(key); !ok {
		t.Fatal("TTL 内应命中")
	}
	clock.t = now.Add(61 * time.Second)
	if _, ok := c.Get(key); ok {
		t.Fatal("过期后应未命中并惰性删除")
	}
	if c.Len() != 0 {
		t.Fatal("过期条目应被清理")
	}
}

type fakeClock struct{ t time.Time }

func (f *fakeClock) Now() time.Time { return f.t }

func TestInvalidateBuildReturnsExactKeySet(t *testing.T) {
	c := NewCache()
	mk := func(b, r string, tier Tier, path string) KeySpec {
		return KeySpec{Build: Build{Number: b, RouteVersion: r}, Device: Device{Tier: tier}, Path: path, Snapshot: Snapshot{"k": path}}
	}
	old1 := c.Set(mk("b-old", "r-v3", TierMobile, "/"), "old-m")
	old2 := c.Set(mk("b-old", "r-v3", TierDesktop, "/"), "old-d")
	old3 := c.Set(mk("b-old", "r-v3", TierMobile, "/orders"), "old-o")
	new1 := c.Set(mk("b-new", "r-v4", TierMobile, "/"), "new-m")
	other := c.Set(mk("b-other", "r-x", TierDesktop, "/x"), "other")

	got := c.InvalidateBuild("b-old")
	want := []string{old1, old2, old3}
	sort.Strings(want)
	if !equalStrings(got, want) {
		t.Fatalf("失效键集合不对：got=%v want=%v", got, want)
	}
	if _, ok := c.Get(old1); ok {
		t.Fatal("旧键删除后不应命中")
	}
	if _, ok := c.Get(new1); !ok {
		t.Fatal("新构建键不应被误删")
	}
	if _, ok := c.Get(other); !ok {
		t.Fatal("其他构建键不应被误删")
	}
	if n := c.InvalidateBuild("b-old"); len(n) != 0 {
		t.Fatal("重复失效应返回空集合")
	}
}

func TestInvalidateReleaseUnionByBuildAndRoute(t *testing.T) {
	c := NewCache()
	// 键 A：旧构建号 b1 + 旧路由 r3（主路径，按构建号即可删）。
	a := c.Set(KeySpec{Build: Build{Number: "b1", RouteVersion: "r3"}, Device: Device{Tier: TierDesktop}, Path: "/", Snapshot: Snapshot{}}, "a")
	// 键 B：同构建号 b1 但路由已到 r4（路由独立换版，构建索引覆盖）。
	const bKey = "custom-route-only-key"
	c.SetKey(bKey, "b", KeyMeta{Build: Build{Number: "b1", RouteVersion: "r4"}, Tier: TierDesktop, Path: "/"})
	// 键 C：构建号不同（b2）但仍挂在旧路由版本 r3 下（按路由索引兜底删除）。
	cc := c.Set(KeySpec{Build: Build{Number: "b2", RouteVersion: "r3"}, Device: Device{Tier: TierDesktop}, Path: "/r", Snapshot: Snapshot{}}, "c")

	deleted := c.InvalidateRelease(Build{Number: "b1", RouteVersion: "r3"})
	if len(deleted) != 3 {
		t.Fatalf("并集应删 3 个键，实为 %v", deleted)
	}
	for _, k := range []string{a, bKey, cc} {
		if _, ok := c.Get(k); ok {
			t.Fatalf("键 %s 应在失效集合中被删除", k)
		}
	}
}

func TestGetOrRenderUsesTrimmedSnapshotAndCaches(t *testing.T) {
	c := NewCache()
	spec := KeySpec{
		Build: Build{Number: "b1", RouteVersion: "r1"}, Device: Device{Tier: TierMobile},
		Path: "/", Snapshot: Snapshot{"feed.items": jsonArray(20), "graph.nodes": jsonArray(30)},
	}
	calls := 0
	render := func(tr Snapshot) (string, error) {
		calls++
		if _, ok := tr["graph.nodes"]; ok {
			t.Fatal("渲染收到的应是裁剪后快照：mobile 不应有 graph.nodes")
		}
		if ListLen(tr["feed.items"]) != 5 {
			t.Fatalf("渲染快照 feed 应截断为 5，实为 %d", ListLen(tr["feed.items"]))
		}
		return "<button>新文案</button>", nil
	}
	body, hit, err := c.GetOrRender(spec, render)
	if err != nil || hit || body != "<button>新文案</button>" || calls != 1 {
		t.Fatalf("首次应 miss 并渲染：body=%q hit=%v err=%v calls=%d", body, hit, err, calls)
	}
	body2, hit2, err := c.GetOrRender(spec, render)
	if err != nil || !hit2 || body2 != body || calls != 1 {
		t.Fatalf("第二次应命中缓存不再渲染：hit=%v calls=%d err=%v", hit2, calls, err)
	}

	// 渲染失败不写缓存。
	failSpec := spec
	failSpec.Path = "/fail"
	_, _, err = c.GetOrRender(failSpec, func(Snapshot) (string, error) { return "", errors.New("down") })
	if err == nil {
		t.Fatal("渲染错误应透传")
	}
	if c.Len() != 1 {
		t.Fatal("失败渲染不应写缓存")
	}
}

func TestManifestListsMeta(t *testing.T) {
	c := NewCache()
	c.Set(KeySpec{Build: Build{Number: "b1", RouteVersion: "r1"}, Device: Device{Tier: TierMobile}, Path: "/a", Snapshot: Snapshot{}}, "x")
	m := c.Manifest()
	if len(m) != 1 || m[0].Build.Number != "b1" || m[0].Tier != TierMobile || m[0].Path != "/a" || m[0].Key == "" {
		t.Fatalf("清单元数据不对：%+v", m)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
