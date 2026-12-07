package ssr

import (
	"errors"
	"strings"
	"testing"
)

func testTarget(b Build, tier Tier, path, body string, fail bool) WarmTarget {
	spec := KeySpec{Build: b, Device: Device{Tier: tier}, Path: path, Snapshot: Snapshot{"p": path}}
	return WarmTarget{
		Spec: spec,
		Render: func(tr Snapshot) (string, error) {
			if fail {
				return "", errors.New("render boom")
			}
			return body, nil
		},
	}
}

func TestDeployWarmsSwitchesAndInvalidatesOld(t *testing.T) {
	cache := NewCache()
	old := Build{Number: "b-old", RouteVersion: "r-v3"}
	next := Build{Number: "b-new", RouteVersion: "r-v4"}
	roll := NewRollout(cache, old)

	// 模拟旧发布已在跑：旧键已热。
	oldTargets := []WarmTarget{
		testTarget(old, TierMobile, "/", "<button>旧文案</button>", false),
		testTarget(old, TierDesktop, "/", "<button>旧文案</button>", false),
	}
	if rep := roll.Warm(old, oldTargets); rep.Succeeded != 2 {
		t.Fatalf("旧预热应成功 2，实为 %d", rep.Succeeded)
	}

	nextTargets := []WarmTarget{
		testTarget(next, TierMobile, "/", "<button>新文案</button>", false),
		testTarget(next, TierTablet, "/", "<button>新文案</button>", false),
		testTarget(next, TierDesktop, "/", "<button>新文案</button>", false),
	}
	res, err := roll.Deploy(next, nextTargets)
	if err != nil {
		t.Fatal(err)
	}
	if roll.Current() != next {
		t.Fatal("Deploy 后版本指针应切换到 next")
	}
	if res.Warm.Succeeded != 3 || len(res.Warm.Failed) != 0 {
		t.Fatalf("新预热应 3 成功 0 失败：%+v", res.Warm)
	}
	if len(res.Invalidated) != 2 {
		t.Fatalf("应失效旧键 2 个，实为 %v", res.Invalidated)
	}
	// 新键全部命中且是新文案。
	for _, tg := range nextTargets {
		key := Key(tg.Spec)
		body, ok := cache.Get(key)
		if !ok || !strings.Contains(body, "新文案") {
			t.Fatalf("新键应已预热为新文案：%s ok=%v body=%q", key, ok, body)
		}
	}
	// 旧键全部不可再命中。
	for _, tg := range oldTargets {
		if _, ok := cache.Get(Key(tg.Spec)); ok {
			t.Fatal("旧构建键应已随发布失效")
		}
	}
}

func TestDeployWarmFailureReportedButCutover(t *testing.T) {
	cache := NewCache()
	old := Build{Number: "b-old", RouteVersion: "r1"}
	next := Build{Number: "b-new", RouteVersion: "r2"}
	roll := NewRollout(cache, old)
	targets := []WarmTarget{
		testTarget(next, TierDesktop, "/ok", "ok-body", false),
		testTarget(next, TierDesktop, "/bad", "", true),
	}
	res, err := roll.Deploy(next, targets)
	if err != nil {
		t.Fatal(err)
	}
	if res.Warm.Succeeded != 1 || len(res.Warm.Failed) != 1 {
		t.Fatalf("应 1 成功 1 失败：%+v", res.Warm)
	}
	if roll.Current() != next {
		t.Fatal("即使个别预热失败仍应切指针（失败键走按需冷渲染回填）")
	}
	if _, ok := cache.Get(Key(targets[0].Spec)); !ok {
		t.Fatal("成功预热的键应在缓存中")
	}
	if len(res.Warm.Failed[0].Err.Error()) == 0 {
		t.Fatal("失败清单应带错误")
	}
}

func TestDeployRejectsInvalidVersion(t *testing.T) {
	roll := NewRollout(NewCache(), Build{Number: "b1", RouteVersion: "r1"})
	if _, err := roll.Deploy(Build{Number: "", RouteVersion: "r2"}, nil); err == nil {
		t.Fatal("非法目标版本应报错")
	}
}

func TestWarmForcesBuildFromRelease(t *testing.T) {
	cache := NewCache()
	roll := NewRollout(cache, Build{Number: "old", RouteVersion: "r1"})
	// 目标里填的版本是错的，Warm/Deploy 必须以本次发布 next 为准。
	tg := testTarget(Build{Number: "WRONG", RouteVersion: "WRONG"}, TierDesktop, "/", "x", false)
	rep := roll.Warm(Build{Number: "right", RouteVersion: "r2"}, []WarmTarget{tg})
	if rep.Succeeded != 1 {
		t.Fatalf("预热应成功：%+v", rep)
	}
	wantKey := Key(KeySpec{Build: Build{Number: "right", RouteVersion: "r2"}, Device: Device{Tier: TierDesktop}, Path: "/", Snapshot: Snapshot{"p": "/"}})
	if _, ok := cache.Get(wantKey); !ok {
		t.Fatal("键必须使用发布版本而非目标自带版本")
	}
}
