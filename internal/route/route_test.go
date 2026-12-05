package route

import (
	"testing"
	"time"
)

func TestMatchParams(t *testing.T) {
	r := New()
	if _, err := r.Add("/user/:id/orders"); err != nil {
		t.Fatal(err)
	}
	idx, params, ok, blocked := r.Resolve("/user/42/orders")
	if idx != 0 || !ok || blocked || len(params) != 1 || params[0].Value != "42" {
		t.Fatalf("解析不对：idx=%d ok=%v blocked=%v params=%v", idx, ok, blocked, params)
	}
}

func TestGuardBlocks(t *testing.T) {
	r := New()
	_, _ = r.Add("/admin")
	// 始终拦截
	r.Guard(func(string) bool { return false })
	_, _, ok, blocked := r.Resolve("/admin")
	if ok || !blocked {
		t.Fatalf("守卫应拦截：ok=%v blocked=%v", ok, blocked)
	}
}

func TestNoRoute(t *testing.T) {
	r := New()
	_, _ = r.Add("/a/b")
	if idx, _, ok, _ := r.Resolve("/a"); ok || idx != -1 {
		t.Fatalf("不应命中：idx=%d ok=%v", idx, ok)
	}
}

func TestRankOrder(t *testing.T) {
	r := New()
	_, _ = r.Add("/a/b/c")
	_, _ = r.Add("/x")
	_, _ = r.Add("/a/b")
	got := r.Rank()
	if got[0] != "/x" || got[1] != "/a/b" || got[2] != "/a/b/c" {
		t.Fatalf("排序不对：%v", got)
	}
}

func TestRejectBadPattern(t *testing.T) {
	r := New()
	if _, err := r.Add("no-slash"); err == nil {
		t.Fatal("缺斜杠应报错")
	}
}

// 复现：鉴权放在数据加载之后时，未登录会先渲染再被踢回。
// 两层排布下远程鉴权进软层，软层与数据加载并行，渲染前必须 join；
// 硬层则前置完成。两者的合取在渲染前判定，未登录时没有可渲染画面。
func TestAuthGateJoinsBeforeRender(t *testing.T) {
	r := New()
	_, _ = r.Add("/orders/:id")
	remoteRan := false
	r.GuardRemote(func(string) bool { remoteRan = true; return false }, 80*time.Millisecond)

	plan := r.Plan("/orders/7", 300*time.Millisecond)
	if !plan.Found || plan.Index != 0 {
		t.Fatalf("应匹配订单详情：%+v", plan)
	}
	if len(plan.Hard) != 0 || len(plan.Soft) != 1 {
		t.Fatalf("远程鉴权应进软层：hard=%v soft=%v", plan.Hard, plan.Soft)
	}
	if !plan.Fits {
		t.Fatalf("80ms 应落进 300ms 预算：%+v", plan.Window)
	}
	// 硬层放行，软层尚未执行。
	if _, _, ok, blk := r.Resolve("/orders/7"); !ok || blk {
		t.Fatalf("硬层无守卫应放行：ok=%v blk=%v", ok, blk)
	}
	if remoteRan {
		t.Fatal("Resolve 不应串行执行软层守卫")
	}
	// 渲染前的合取包含软层，未登录不放行。
	if CheckSoft("/orders/7", plan.Soft) {
		t.Fatal("软层应拦截")
	}
	if !remoteRan {
		t.Fatal("CheckSoft 应执行软层守卫")
	}
}

// 硬层拦截不依赖软层，也不依赖远程耗时。
func TestHardLayerPrecedesSoft(t *testing.T) {
	r := New()
	_, _ = r.Add("/pay")
	r.GuardLocal(func(string) bool { return false }, 0) // 本地硬层直接拒绝
	r.GuardRemote(func(string) bool { return true }, time.Second)

	plan := r.Plan("/pay", 300*time.Millisecond)
	if len(plan.Hard) != 1 || len(plan.Soft) != 1 {
		t.Fatalf("分层不对：hard=%d soft=%d", len(plan.Hard), len(plan.Soft))
	}
	if _, _, ok, blk := r.Resolve("/pay"); ok || !blk {
		t.Fatalf("硬层应拦截：ok=%v blocked=%v", ok, blk)
	}
}

// 区域由「首屏预算减去硬层最长单个守卫」决定。
func TestWindowBoundary(t *testing.T) {
	hard := []GuardSpec{{Cost: 120 * time.Millisecond}}
	soft := []GuardSpec{{Remote: true, Cost: 180 * time.Millisecond}}

	w := Window(hard, 300*time.Millisecond)
	if w.HardMax != 120*time.Millisecond || w.Room != 180*time.Millisecond || w.Empty {
		t.Fatalf("余量应为 180ms：%+v", w)
	}
	if !w.Suitable(soft[0]) {
		t.Fatal("180ms 应恰好落在区域边界")
	}
	if w.Suitable(GuardSpec{Remote: true, Cost: 181 * time.Millisecond}) {
		t.Fatal("超出余量的软层守卫应放不进")
	}

	// 差为负：区域为空。
	w = Window(hard, 100*time.Millisecond)
	if !w.Empty || w.Room != 0 {
		t.Fatalf("差为负时区域应为空：%+v", w)
	}
	if w.Suitable(GuardSpec{Remote: true}) {
		t.Fatal("空区域不应接纳任何软层守卫")
	}

	// 边界 0：非负，区域可用但只容得下零耗时软层守卫。
	w = Window(hard, 120*time.Millisecond)
	if w.Empty || w.Room != 0 {
		t.Fatalf("差为 0 时区域不应为空：%+v", w)
	}
	if !w.Suitable(GuardSpec{Remote: true}) {
		t.Fatal("零耗时软层守卫应可落进差为 0 的区域")
	}
}

// 预算检查覆盖全部软层守卫。
func TestPlanFitsRequiresAllSoft(t *testing.T) {
	r := New()
	_, _ = r.Add("/x")
	r.GuardLocal(func(string) bool { return true }, 100*time.Millisecond)
	r.GuardRemote(func(string) bool { return true }, 150*time.Millisecond)
	r.GuardRemote(func(string) bool { return true }, 210*time.Millisecond)

	plan := r.Plan("/x", 300*time.Millisecond)
	if len(plan.Hard) != 1 || len(plan.Soft) != 2 {
		t.Fatalf("分层不对：hard=%d soft=%d", len(plan.Hard), len(plan.Soft))
	}
	if plan.Fits {
		t.Fatalf("210ms 超出 200ms 余量，整体不应判定可行：%+v", plan.Window)
	}

	plan = r.Plan("/x", 400*time.Millisecond)
	if !plan.Fits {
		t.Fatal("400ms 预算下两条软层守卫都应落进区域")
	}
}

// 软层内部并行：两条各睡 60ms 的守卫，总耗时应接近 60ms 而非 120ms。
func TestSoftRunsInParallel(t *testing.T) {
	mk := func(d time.Duration) GuardSpec {
		return GuardSpec{Remote: true, Cost: d, Fn: func(string) bool {
			time.Sleep(d)
			return true
		}}
	}
	soft := []GuardSpec{mk(60 * time.Millisecond), mk(60 * time.Millisecond)}
	start := time.Now()
	if !CheckSoft("/feed", soft) {
		t.Fatal("两条软层守卫都应通过")
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("软层未并行，耗时 %v", elapsed)
	}
}
