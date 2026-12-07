package ssr

import (
	"encoding/json"
	"testing"
)

func jsonArray(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = "x"
	}
	b, _ := json.Marshal(items)
	return string(b)
}

func TestNormalizeTierAndUA(t *testing.T) {
	cases := map[string]Tier{
		"mobile": TierMobile, "M": TierMobile, "iPhone": TierMobile, "Android": TierMobile,
		"tablet": TierTablet, "iPad": TierTablet, "android-tablet": TierTablet,
		"desktop": TierDesktop, "PC": TierDesktop, "": TierDesktop,
	}
	for in, want := range cases {
		got, err := NormalizeTier(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeTier(%q)=%q,%v want %q", in, got, err, want)
		}
	}
	if _, err := NormalizeTier("watch"); err == nil {
		t.Fatal("未知档位应报错")
	}
	uaCases := []struct {
		ua   string
		want Tier
	}{
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0)", TierMobile},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 Mobile", TierMobile},
		{"Mozilla/5.0 (iPad; CPU OS 17_0)", TierTablet},
		{"Mozilla/5.0 (Linux; Android 14; Tablet) AppleWebKit", TierTablet},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64)", TierDesktop},
	}
	for _, tc := range uaCases {
		if d := DeviceFromUA(tc.ua); d.Tier != tc.want {
			t.Fatalf("UA %q 应判 %s，实为 %s", tc.ua, tc.want, d.Tier)
		}
	}
}

func TestProfileTrimByTier(t *testing.T) {
	full := Snapshot{
		"feed.items":      jsonArray(20),
		"recommend.items": jsonArray(12),
		"graph.nodes":     jsonArray(30),
		"graph.edges":     jsonArray(40),
		"map.tiles":       jsonArray(16),
		"audit.events":    jsonArray(20),
		"hero.title":      "首页",
	}
	// Trim 不得修改入参。
	_ = ProfileFor(TierMobile).Trim(full)
	if ListLen(full["feed.items"]) != 20 {
		t.Fatal("Trim 不得修改原始快照")
	}

	m := ProfileFor(TierMobile).Trim(full)
	for _, k := range []string{"graph.nodes", "graph.edges", "map.tiles", "audit.events", "recommend.wall"} {
		if _, ok := m[k]; ok {
			t.Fatalf("mobile 应裁剪键 %s", k)
		}
	}
	if ListLen(m["feed.items"]) != 5 {
		t.Fatalf("mobile feed 应截断到 5，实为 %d", ListLen(m["feed.items"]))
	}
	if ListLen(m["recommend.items"]) != 5 {
		t.Fatalf("mobile recommend 应截断到 5，实为 %d", ListLen(m["recommend.items"]))
	}
	if m["hero.title"] != "首页" {
		t.Fatal("非列表/非丢弃键应原样保留")
	}

	tb := ProfileFor(TierTablet).Trim(full)
	if _, ok := tb["map.tiles"]; ok {
		t.Fatal("tablet 应裁剪 map.* 瓦片流")
	}
	if _, ok := tb["audit.events"]; ok {
		t.Fatal("tablet 精确丢弃 audit.events")
	}
	if ListLen(tb["feed.items"]) != 12 {
		t.Fatalf("tablet feed 应截断到 12，实为 %d", ListLen(tb["feed.items"]))
	}
	if ListLen(tb["graph.nodes"]) != 12 {
		t.Fatalf("tablet graph 节点应截断到 12（保留摘要），实为 %d", ListLen(tb["graph.nodes"]))
	}

	d := ProfileFor(TierDesktop).Trim(full)
	if ListLen(d["feed.items"]) != 20 || ListLen(d["graph.nodes"]) != 30 || ListLen(d["map.tiles"]) != 16 {
		t.Fatal("desktop 应保留全量列表")
	}
}

func TestTrimNonListValueUntouched(t *testing.T) {
	s := Snapshot{"note": "not-json-array", "n": "42"}
	out := ProfileFor(TierMobile).Trim(s)
	if out["note"] != "not-json-array" || out["n"] != "42" {
		t.Fatalf("非数组值不应被破坏：%v", out)
	}
}

func TestKeyDiffersAcrossTiersWithSameState(t *testing.T) {
	spec := func(t Tier) KeySpec {
		return KeySpec{Build: Build{Number: "b1", RouteVersion: "r1"}, Device: Device{Tier: t}, Path: "/", Snapshot: Snapshot{"feed.items": jsonArray(20)}}
	}
	km, kt, kd := Key(spec(TierMobile)), Key(spec(TierTablet)), Key(spec(TierDesktop))
	if km == kt || kt == kd || km == kd {
		t.Fatal("同状态不同档位必须产生不同缓存键")
	}
}
