package ssr

import (
	"strings"
	"testing"
)

func TestBuildValid(t *testing.T) {
	if (Build{Number: "20261208.1", RouteVersion: "route-v4"}).Valid() != true {
		t.Fatal("合法版本应通过")
	}
	for _, b := range []Build{
		{Number: "", RouteVersion: "r1"},
		{Number: "1", RouteVersion: ""},
		{Number: "bad/build", RouteVersion: "r1"},
		{Number: "1", RouteVersion: "r v"},
	} {
		if b.Valid() {
			t.Fatalf("非法版本应被拒绝：%+v", b)
		}
	}
}

func TestKeyIncludesAllDimensions(t *testing.T) {
	base := KeySpec{
		Build:    Build{Number: "b1", RouteVersion: "r1"},
		Device:   Device{Tier: TierDesktop},
		Path:     "/",
		Snapshot: Snapshot{"a": "1"},
	}
	k0 := Key(base)
	for _, want := range []string{"ssr:v2:", "bb1:", ":rr1:", ":ddesktop:", ":p", ":h"} {
		if !strings.Contains(k0, want) {
			t.Fatalf("键 %q 缺少片段 %q", k0, want)
		}
	}

	cases := map[string]KeySpec{
		"build":  func() KeySpec { s := base; s.Build.Number = "b2"; return s }(),
		"route":  func() KeySpec { s := base; s.Build.RouteVersion = "r2"; return s }(),
		"device": func() KeySpec { s := base; s.Device.Tier = TierMobile; return s }(),
		"path":   func() KeySpec { s := base; s.Path = "/x"; return s }(),
		"state":  func() KeySpec { s := base; s.Snapshot = Snapshot{"a": "2"}; return s }(),
	}
	for name, changed := range cases {
		if Key(changed) == k0 {
			t.Fatalf("维度 %s 变化后键必须不同", name)
		}
	}

	// 键序无关：快照 map 遍历顺序不影响键。
	s1 := base
	s2 := base
	s1.Snapshot = Snapshot{"a": "1", "b": "2"}
	s2.Snapshot = Snapshot{"b": "2", "a": "1"}
	if Key(s1) != Key(s2) {
		t.Fatal("同内容不同键序应得同键")
	}
}

func TestKeySpecValidate(t *testing.T) {
	good := KeySpec{Build: Build{Number: "1", RouteVersion: "r1"}, Device: Device{Tier: TierMobile}, Path: "/p", Snapshot: Snapshot{}}
	if err := good.Validate(); err != nil {
		t.Fatalf("合法材料不应报错：%v", err)
	}
	bad := good
	bad.Build = Build{Number: "", RouteVersion: "r1"}
	if err := bad.Validate(); err == nil {
		t.Fatal("缺构建号应校验失败")
	}
	bad = good
	bad.Path = ""
	if err := bad.Validate(); err == nil {
		t.Fatal("缺路径应校验失败")
	}
	bad = good
	bad.Device = Device{Tier: Tier("watch")}
	if err := bad.Validate(); err == nil {
		t.Fatal("未知档位应校验失败")
	}
}

func TestBuildKeyPrefix(t *testing.T) {
	p := BuildKeyPrefix("20261208.1")
	if p != "ssr:v2:b20261208.1:" {
		t.Fatalf("构建前缀不对：%q", p)
	}
	k := Key(KeySpec{Build: Build{Number: "20261208.1", RouteVersion: "route-v4"}, Device: Device{Tier: TierMobile}, Path: "/", Snapshot: Snapshot{}})
	if !strings.HasPrefix(k, p) {
		t.Fatalf("键 %s 应以前缀 %s 开头（支持按构建号前缀失效）", k, p)
	}
}

func TestLegacyCacheKeyUnchanged(t *testing.T) {
	// 旧键函数保持原算法与行为：仍为 16 位 hex，且只依赖路径+状态。
	k := CacheKey("/p", Snapshot{"a": "1"})
	if len(k) != 16 {
		t.Fatalf("旧键应为 16 位摘要，实为 %d 位 %q", len(k), k)
	}
	if CacheKey("/p", Snapshot{"a": "1"}) != k {
		t.Fatal("旧键应稳定")
	}
	if CacheKey("/other", Snapshot{"a": "1"}) == k {
		t.Fatal("路径不同旧键应不同")
	}
}
