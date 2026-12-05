package route

import "testing"

// memReporter 记录上报的错误，模拟线上监控 SDK。
type memReporter struct{ errs []GuardError }

func (m *memReporter) Report(err GuardError) { m.errs = append(m.errs, err) }

func TestMatchParams(t *testing.T) {
	r := New(&memReporter{})
	if _, err := r.Add("/user/:id/orders"); err != nil {
		t.Fatal(err)
	}
	idx, params, ok, blocked, err := r.Resolve("/user/42/orders")
	if err != nil {
		t.Fatal(err)
	}
	if idx != 0 || !ok || blocked || len(params) != 1 || params[0].Value != "42" {
		t.Fatalf("解析不对：idx=%d ok=%v blocked=%v params=%v", idx, ok, blocked, params)
	}
}

func TestGuardBlocks(t *testing.T) {
	r := New(&memReporter{})
	_, _ = r.Add("/admin")
	// 始终拦截
	r.Guard(func(string) bool { return false })
	_, _, ok, blocked, err := r.Resolve("/admin")
	if err != nil {
		t.Fatal(err)
	}
	if ok || !blocked {
		t.Fatalf("守卫应拦截：ok=%v blocked=%v", ok, blocked)
	}
}

func TestNoRoute(t *testing.T) {
	r := New(&memReporter{})
	_, _ = r.Add("/a/b")
	idx, _, ok, _, err := r.Resolve("/a")
	if err != nil {
		t.Fatal(err)
	}
	if ok || idx != -1 {
		t.Fatalf("不应命中：idx=%d ok=%v", idx, ok)
	}
}

func TestRankOrder(t *testing.T) {
	r := New(&memReporter{})
	_, _ = r.Add("/a/b/c")
	_, _ = r.Add("/x")
	_, _ = r.Add("/a/b")
	got := r.Rank()
	if got[0] != "/x" || got[1] != "/a/b" || got[2] != "/a/b/c" {
		t.Fatalf("排序不对：%v", got)
	}
}

func TestRejectBadPattern(t *testing.T) {
	r := New(&memReporter{})
	if _, err := r.Add("no-slash"); err == nil {
		t.Fatal("缺斜杠应报错")
	}
}

// TestCriticalPanicFallbackAndReport 复现白屏事故：
// 守卫 panic 不得炸穿 Resolve（旧实现会让框架吞异常后整页不渲染），
// Critical 守卫失败必须兜底拦截，且同一次失败必须产生一条上报。
func TestCriticalPanicFallbackAndReport(t *testing.T) {
	rep := &memReporter{}
	r := New(rep)
	_, _ = r.Add("/admin")
	r.Guard(func(string) bool { panic("守卫内部空指针") })

	idx, _, ok, blocked, err := r.Resolve("/admin")
	if err != nil {
		t.Fatalf("panic 必须被兜底收敛，不应把错误抛给框架：%v", err)
	}
	if idx != 0 || ok || !blocked {
		t.Fatalf("Critical 守卫失败应兜底拦截：idx=%d ok=%v blocked=%v", idx, ok, blocked)
	}
	if len(rep.errs) != 1 {
		t.Fatalf("兜底必须同时上报，期望 1 条实际上报 %d 条", len(rep.errs))
	}
	ge := rep.errs[0]
	if ge.Pattern != "/admin" || ge.Kind != Critical || ge.Recover != "守卫内部空指针" {
		t.Fatalf("上报内容不对：%+v", ge)
	}
}

// TestSoftPanicExemptFallback 可豁免守卫（埋点等旁路逻辑）失败：
// 不阻断首屏渲染，但上报一条都不能少。
func TestSoftPanicExemptFallback(t *testing.T) {
	rep := &memReporter{}
	r := New(rep)
	_, _ = r.Add("/home")
	r.GuardKind(Soft, func(string) bool { panic("埋点 SDK 挂了") })

	idx, _, ok, blocked, err := r.Resolve("/home")
	if err != nil {
		t.Fatal(err)
	}
	if idx != 0 || !ok || blocked {
		t.Fatalf("Soft 守卫失败应豁免兜底、首屏照常渲染：idx=%d ok=%v blocked=%v", idx, ok, blocked)
	}
	if len(rep.errs) != 1 {
		t.Fatalf("豁免仅限兜底，上报不可豁免，期望 1 条实际 %d 条", len(rep.errs))
	}
	if rep.errs[0].Kind != Soft {
		t.Fatalf("上报类别应为 soft：%+v", rep.errs[0])
	}
}

// TestMixedGuardChain 同一条路由上 Critical 与 Soft 混排，
// 前置 Soft 挂掉后链路继续，Critical 正常放行；各自的失败独立上报。
func TestMixedGuardChain(t *testing.T) {
	rep := &memReporter{}
	r := New(rep)
	_, _ = r.Add("/feed")
	r.GuardKind(Soft, func(string) bool { panic("实验曝光失败") })
	r.Guard(func(string) bool { return true }) // 登录态守卫正常

	idx, _, ok, blocked, err := r.Resolve("/feed")
	if err != nil {
		t.Fatal(err)
	}
	if idx != 0 || !ok || blocked {
		t.Fatalf("Soft 失败被跳过后应由 Critical 守卫放行：ok=%v blocked=%v", ok, blocked)
	}
	if len(rep.errs) != 1 {
		t.Fatalf("只应上报 Soft 的一次失败，实际 %d 条", len(rep.errs))
	}
}

// TestNoReporterRejectsSilentFallback 兜底与上报同生同死：
// 没有 Reporter 时不允许静默兜底，Resolve 必须显式返回配置错误。
func TestNoReporterRejectsSilentFallback(t *testing.T) {
	r := New(nil)
	_, _ = r.Add("/admin")
	r.Guard(func(string) bool { panic("x") })

	_, _, _, _, err := r.Resolve("/admin")
	if err == nil {
		t.Fatal("缺少 Reporter 时不得静默吞掉守卫 panic")
	}
}

// TestAuditCoverage 审计必须圈定：
// 必须兜底且必须上报的 Critical 集合、可豁免兜底的 Soft 集合，
// 并实证每个守卫的兜底与上报成对发生，静默数为 0。
func TestAuditCoverage(t *testing.T) {
	rep := &memReporter{}
	r := New(rep)
	_, _ = r.Add("/admin")
	r.Guard(func(string) bool { return true })           // 权限守卫
	r.GuardKind(Soft, func(string) bool { return true }) // 埋点守卫
	_, _ = r.Add("/user/:id")
	r.Guard(func(string) bool { return true })           // 登录态守卫
	r.GuardKind(Soft, func(string) bool { return true }) // 实验守卫

	cov := r.Audit("/admin")
	if !cov.Bound {
		t.Fatal("已配置 Reporter，Bound 应为 true")
	}
	if cov.Total != 4 {
		t.Fatalf("守卫总数应为 4，实际 %d", cov.Total)
	}
	if cov.Fallback != 4 || cov.Reported != 4 || cov.Silent != 0 {
		t.Fatalf("兜底与上报应成对覆盖：fallback=%d reported=%d silent=%d",
			cov.Fallback, cov.Reported, cov.Silent)
	}
	if !cov.Healthy() {
		t.Fatalf("覆盖应健康：%+v", cov)
	}
	if len(cov.MustFallbackAndReport) != 2 {
		t.Fatalf("必须兜底且必须上报的 Critical 守卫应为 2 个：%+v", cov.MustFallbackAndReport)
	}
	for _, ref := range cov.MustFallbackAndReport {
		if ref.Kind != Critical {
			t.Fatalf("必须集合只能含 Critical：%s", ref)
		}
	}
	if len(cov.Exempt) != 2 {
		t.Fatalf("可豁免兜底的 Soft 守卫应为 2 个：%+v", cov.Exempt)
	}
	for _, ref := range cov.Exempt {
		if ref.Kind != Soft {
			t.Fatalf("豁免集合只能含 Soft：%s", ref)
		}
	}
}

// TestAuditDetectsSilentHalf 实证“只做一半”的缺口可被审计抓到：
// 未配置 Reporter 时，每个守卫的兜底都成为静默分支，健康度为 false。
// 对应线上两周错误发现次数为零的场景——兜底在、上报没在。
func TestAuditDetectsSilentHalf(t *testing.T) {
	r := New(nil)
	_, _ = r.Add("/admin")
	r.Guard(func(string) bool { return true })
	r.GuardKind(Soft, func(string) bool { return true })

	cov := r.Audit("/admin")
	if cov.Bound {
		t.Fatal("未配置 Reporter，Bound 应为 false")
	}
	if cov.Silent != 2 || cov.Reported != 0 {
		t.Fatalf("两个守卫都应被记为静默：silent=%d reported=%d", cov.Silent, cov.Reported)
	}
	if cov.Healthy() {
		t.Fatal("存在静默缺口时审计必须判为不健康")
	}
	if len(cov.MustFallbackAndReport) != 1 || len(cov.Exempt) != 1 {
		t.Fatalf("集合划分不对：must=%+v exempt=%+v", cov.MustFallbackAndReport, cov.Exempt)
	}
}

// TestAuditDoesNotMutateRouter 审计用探针替换守卫，不得污染线上路由表：
// 审计后原守卫行为保持不变，真实 Reporter 也不残留探针错误。
func TestAuditDoesNotMutateRouter(t *testing.T) {
	rep := &memReporter{}
	r := New(rep)
	_, _ = r.Add("/admin")
	calls := 0
	r.Guard(func(string) bool { calls++; return true })

	_ = r.Audit("/admin")

	_, _, ok, blocked, err := r.Resolve("/admin")
	if err != nil || !ok || blocked {
		t.Fatalf("审计后原守卫应保持正常：ok=%v blocked=%v err=%v", ok, blocked, err)
	}
	if calls != 1 {
		t.Fatalf("原守卫应被真实调用一次，实际 %d 次", calls)
	}
	if len(rep.errs) != 0 {
		t.Fatalf("探针错误不得透传给真实 Reporter，实际收到 %d 条", len(rep.errs))
	}
}

func TestGuardErrorImplementsError(t *testing.T) {
	var err error = GuardError{Pattern: "/a", Index: 0, Kind: Critical, Path: "/a", Recover: "boom"}
	if err.Error() == "" {
		t.Fatal("GuardError 应实现 error 接口")
	}
}
