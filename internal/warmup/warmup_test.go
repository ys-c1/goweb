package warmup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fmtPath(format string, args ...any) string { return fmt.Sprintf(format, args...) }

func heatTargets() []Target {
	return []Target{
		{Path: "/public/cold", Group: GroupPublic, Heat: 1},
		{Path: "/public/hot", Group: GroupPublic, Heat: 100},
		{Path: "/auth/hot", Group: GroupAuth, Heat: 90},
		{Path: "/auth/cold", Group: GroupAuth, Heat: 2},
		{Path: "/public/mid", Group: GroupPublic, Heat: 50},
	}
}

func TestBuildPlanHeatOrderAndGroups(t *testing.T) {
	plan, err := BuildPlan(heatTargets(), PlanOptions{BatchSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	// 默认顺序 public 波在前：public 组按热度 [hot(100), mid(50), cold(1)]，
	// 批大小 2 → batch0=[hot,mid]，batch1=[cold]；auth → batch2=[auth-hot(90),auth-cold(2)]。
	if len(plan.Batches) != 3 {
		t.Fatalf("应有 3 批，实为 %d", len(plan.Batches))
	}
	if plan.Batches[0].Group != GroupPublic ||
		plan.Batches[0].Targets[0].Path != "/public/hot" ||
		plan.Batches[0].Targets[1].Path != "/public/mid" {
		t.Fatalf("首批热度排序不对：%+v", plan.Batches[0])
	}
	if plan.Batches[1].Targets[0].Path != "/public/cold" {
		t.Fatalf("冷公开页应在公开波尾部：%+v", plan.Batches[1].Targets)
	}
	if plan.Batches[2].Group != GroupAuth ||
		plan.Batches[2].Targets[0].Path != "/auth/hot" ||
		plan.Batches[2].Targets[1].Path != "/auth/cold" {
		t.Fatalf("登录后批排序/分组不对：%+v", plan.Batches[2])
	}
	if plan.Ordered[0].Path != "/public/hot" || plan.Ordered[len(plan.Ordered)-1].Path != "/auth/cold" {
		t.Fatalf("全局顺序头尾不对：%v ... %v", plan.Ordered[0].Path, plan.Ordered[len(plan.Ordered)-1].Path)
	}
	// 每批不得跨组。
	for _, b := range plan.Batches {
		for _, tg := range b.Targets {
			if tg.Group != b.Group {
				t.Fatalf("批次 %d 混组：batch=%s target=%s", b.Index, b.Group, tg.Group)
			}
		}
	}
}

func TestPlanTieBreakAndValidation(t *testing.T) {
	// 同热度按路径字典序，保证确定性。
	plan, err := BuildPlan([]Target{
		{Path: "/b", Heat: 10}, {Path: "/a", Heat: 10},
	}, PlanOptions{BatchSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Ordered[0].Path != "/a" || plan.Ordered[1].Path != "/b" {
		t.Fatalf("同热度应按路径序：%s %s", plan.Ordered[0].Path, plan.Ordered[1].Path)
	}
	for _, bad := range []Target{
		{Path: "no-slash", Heat: 1},
		{Path: "/x", Group: "weird", Heat: 1},
		{Path: "/x", Heat: -1},
	} {
		if _, err := BuildPlan([]Target{bad}, PlanOptions{}); err == nil {
			t.Fatalf("非法目标应报错：%+v", bad)
		}
	}
	if _, err := BuildPlan([]Target{{Path: "/x", Heat: 1}, {Path: "/x", Heat: 2}}, PlanOptions{}); err == nil {
		t.Fatal("重复路径应报错")
	}
}

func TestPlanBatchesGroupPure(t *testing.T) {
	// 7 公开 + 5 登录，批大小 3：任何一批都只能含一个分组。
	var ts []Target
	for i := 0; i < 7; i++ {
		ts = append(ts, Target{Path: fmtPath("/pub/%d", i), Group: GroupPublic, Heat: float64(7 - i)})
	}
	for i := 0; i < 5; i++ {
		ts = append(ts, Target{Path: fmtPath("/auth/%d", i), Group: GroupAuth, Heat: float64(5 - i)})
	}
	plan, err := BuildPlan(ts, PlanOptions{BatchSize: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Batches) != 5 { // public 3+3+1 三批，auth 3+2 两批
		t.Fatalf("应切 5 批，实为 %d", len(plan.Batches))
	}
	for _, b := range plan.Batches {
		for _, tg := range b.Targets {
			if tg.Group != b.Group {
				t.Fatalf("批次 %d 跨组：batch=%s target=%s", b.Index, b.Group, tg.Group)
			}
		}
	}
	// 组内热度严格降序。
	for _, b := range plan.Batches {
		for i := 1; i < len(b.Targets); i++ {
			if b.Targets[i-1].Heat < b.Targets[i].Heat {
				t.Fatalf("批次 %d 内热度未降序", b.Index)
			}
		}
	}
}

func TestGroupOrderConfigurable(t *testing.T) {
	ts := []Target{{Path: "/pub", Group: GroupPublic, Heat: 1}, {Path: "/auth", Group: GroupAuth, Heat: 1}}
	plan, err := BuildPlan(ts, PlanOptions{BatchSize: 10, GroupOrder: []Group{GroupAuth, GroupPublic}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Batches[0].Group != GroupAuth || plan.Batches[1].Group != GroupPublic {
		t.Fatalf("分组顺序应可配置：%s %s", plan.Batches[0].Group, plan.Batches[1].Group)
	}
}

// countingRender 返回带峰值在途计数的渲染函数。
func countingRender(sleep time.Duration, fail map[string]int, mu *sync.Mutex, calls map[string]int) (RenderFunc, *atomic.Int64, *atomic.Int64) {
	var inFlight, maxFlight atomic.Int64
	return func(_ context.Context, t Target) error {
		cur := inFlight.Add(1)
		updateMax(&maxFlight, cur)
		defer inFlight.Add(-1)
		if sleep > 0 {
			time.Sleep(sleep)
		}
		if mu != nil {
			mu.Lock()
			calls[t.Path]++
			mu.Unlock()
		}
		if fail != nil {
			if n, ok := fail[t.Path]; ok {
				// fail 映射为“前 n 次调用失败”
				if calls != nil {
					mu.Lock()
					c := calls[t.Path]
					mu.Unlock()
					if c <= n {
						return errors.New("injected failure")
					}
				}
			}
		}
		return nil
	}, &inFlight, &maxFlight
}

func TestRunnerConcurrencyCap(t *testing.T) {
	const C = 4
	targets := make([]Target, 60)
	for i := range targets {
		targets[i] = Target{Path: pathN(i), Group: GroupPublic, Heat: float64(60 - i)}
	}
	render, _, maxP := countingRender(3*time.Millisecond, nil, nil, nil)
	var events int64
	r := NewRunner(Options{
		Concurrency:  C,
		Plan:         PlanOptions{BatchSize: 20},
		MaxAttempts:  1,
		RetryBackoff: func(int) time.Duration { return 0 },
		OnEvent:      func(Event) { atomic.AddInt64(&events, 1) },
	})
	rep, err := r.Run(context.Background(), targets, render)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Succeeded != 60 || len(rep.Failed) != 0 {
		t.Fatalf("应全部成功：%+v", rep)
	}
	if rep.MaxInFlight > C || int(maxP.Load()) > C {
		t.Fatalf("并发上限被突破：rep.Max=%d peak=%d C=%d", rep.MaxInFlight, maxP.Load(), C)
	}
	if rep.MaxInFlight < C-1 {
		t.Fatalf("渲染应被压满到接近上限：max=%d C=%d", rep.MaxInFlight, C)
	}
	if events == 0 {
		t.Fatal("应发出观测事件")
	}
}

func TestRunnerUnlimitedAllConcurrent(t *testing.T) {
	const N = 24
	targets := make([]Target, N)
	for i := range targets {
		targets[i] = Target{Path: pathN(i), Group: GroupPublic, Heat: float64(N - i)}
	}
	render, _, maxP := countingRender(20*time.Millisecond, nil, nil, nil)
	r := NewRunner(Options{
		Concurrency: 0,                         // 不限量
		Plan:        PlanOptions{BatchSize: N}, // 单批，避免批屏障干扰峰值观测
		MaxAttempts: 1,
	})
	rep, err := r.Run(context.Background(), targets, render)
	if err != nil {
		t.Fatal(err)
	}
	if rep.MaxInFlight != N || int(maxP.Load()) != N {
		t.Fatalf("不限量应全部并发：rep.Max=%d peak=%d N=%d", rep.MaxInFlight, maxP.Load(), N)
	}
}

func TestRunnerRetryThenSuccess(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	render, _, _ := countingRender(0, map[string]int{"/flaky": 2}, &mu, calls)
	r := NewRunner(Options{
		Concurrency: 1, MaxAttempts: 3,
		RetryBackoff: func(int) time.Duration { return 0 },
		Checkpoint:   NewMemoryCheckpoint(),
	})
	rep, err := r.Run(context.Background(), []Target{{Path: "/flaky", Heat: 1}}, render)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Succeeded != 1 || len(rep.Failed) != 0 {
		t.Fatalf("重试后应成功：%+v", rep)
	}
	mu.Lock()
	got := calls["/flaky"]
	mu.Unlock()
	if got != 3 {
		t.Fatalf("应调用 3 次（前两次失败），实为 %d", got)
	}
}

func TestRunnerResumeAfterFailedBatch(t *testing.T) {
	dir := t.TempDir()
	ckptPath := filepath.Join(dir, "cp.json")

	// 16 页：公开 8 + 登录 8，批大小 4；batch1 为公开尾部 4 页。
	targets := []Target{
		{Path: "/p0", Group: GroupPublic, Heat: 100}, {Path: "/p1", Group: GroupPublic, Heat: 90},
		{Path: "/p2", Group: GroupPublic, Heat: 80}, {Path: "/p3", Group: GroupPublic, Heat: 70},
		{Path: "/p4", Group: GroupPublic, Heat: 30}, {Path: "/p5", Group: GroupPublic, Heat: 20},
		{Path: "/p6", Group: GroupPublic, Heat: 10}, {Path: "/p7", Group: GroupPublic, Heat: 1},
		{Path: "/a0", Group: GroupAuth, Heat: 99}, {Path: "/a1", Group: GroupAuth, Heat: 88},
		{Path: "/a2", Group: GroupAuth, Heat: 77}, {Path: "/a3", Group: GroupAuth, Heat: 66},
		{Path: "/a4", Group: GroupAuth, Heat: 55}, {Path: "/a5", Group: GroupAuth, Heat: 44},
		{Path: "/a6", Group: GroupAuth, Heat: 33}, {Path: "/a7", Group: GroupAuth, Heat: 22},
	}
	plan, err := BuildPlan(targets, PlanOptions{BatchSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	failBatch := map[string]bool{}
	for _, tg := range plan.Batches[1].Targets {
		failBatch[tg.Path] = true
	}
	if len(failBatch) != 4 {
		t.Fatalf("失败批应为 4 页，实为 %d", len(failBatch))
	}

	var mu sync.Mutex
	calls := map[string]int{}
	mkRender := func(flaky bool) RenderFunc {
		return func(_ context.Context, t Target) error {
			mu.Lock()
			calls[t.Path]++
			mu.Unlock()
			if flaky && failBatch[t.Path] {
				return errors.New("batch boom")
			}
			return nil
		}
	}

	// 阶段 1：失败一批，MaxAttempts=1。
	ck1 := NewFileCheckpoint(ckptPath)
	r1 := NewRunner(Options{Concurrency: 2, Plan: PlanOptions{BatchSize: 4}, MaxAttempts: 1,
		RetryBackoff: func(int) time.Duration { return 0 }, Checkpoint: ck1})
	rep1, err := r1.Run(context.Background(), targets, mkRender(true))
	if err != nil {
		t.Fatal(err)
	}
	if rep1.Succeeded != 12 || len(rep1.Failed) != 4 {
		t.Fatalf("阶段1应成功12失败4：suc=%d fail=%v", rep1.Succeeded, rep1.Failed)
	}
	prog1, err := ck1.Load(context.Background(), rep1.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if prog1.Done() != 12 {
		t.Fatalf("断点应记录 12 done，实为 %d", prog1.Done())
	}
	donePaths := map[string]bool{}
	for p, st := range prog1.Pages {
		if st.Status == StatusDone {
			donePaths[p] = true
		}
	}
	callsAfterPhase1 := map[string]int{}
	mu.Lock()
	for k, v := range calls {
		callsAfterPhase1[k] = v
	}
	mu.Unlock()

	// 阶段 2：新 store 实例（模拟重启）、同一文件、渲染恢复。
	ck2 := NewFileCheckpoint(ckptPath)
	r2 := NewRunner(Options{Concurrency: 4, Plan: PlanOptions{BatchSize: 4}, MaxAttempts: 3,
		RetryBackoff: func(int) time.Duration { return 0 }, Checkpoint: ck2})
	rep2, err := r2.Run(context.Background(), targets, mkRender(false))
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Skipped != 12 || rep2.Succeeded != 4 || len(rep2.Failed) != 0 {
		t.Fatalf("阶段2应跳过12、新成功4：skip=%d suc=%d fail=%v", rep2.Skipped, rep2.Succeeded, rep2.Failed)
	}
	prog2, err := ck2.Load(context.Background(), rep2.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if prog2.Done() != 16 {
		t.Fatalf("续做后应 16 页全 done，实为 %d", prog2.Done())
	}
	// 阶段 1 已成功的页在阶段 2 零重复渲染。
	mu.Lock()
	defer mu.Unlock()
	for p := range donePaths {
		if calls[p] != callsAfterPhase1[p] {
			t.Fatalf("已完成页 %s 被重复渲染：phase1=%d total=%d", p, callsAfterPhase1[p], calls[p])
		}
	}
	for p := range failBatch {
		if calls[p] != 2 { // 阶段1 一次失败 + 阶段2 一次成功
			t.Fatalf("失败批页 %s 应共调用 2 次，实为 %d", p, calls[p])
		}
	}
}

func TestFileCheckpointRoundTripAndRunID(t *testing.T) {
	dir := t.TempDir()
	ck := NewFileCheckpoint(filepath.Join(dir, "nested", "cp.json"))
	p := NewProgress("run-1", []string{"/a", "/b"}, time.Now())
	p.Pages["/a"] = PageState{Status: StatusDone, Attempts: 1, UpdatedAt: time.Now()}
	if err := ck.Save(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	got, err := ck.Load(context.Background(), "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Pages["/a"].Status != StatusDone || got.Pages["/b"].Status != StatusPending {
		t.Fatalf("断点往返不对：%+v", got)
	}
	other, err := ck.Load(context.Background(), "run-other")
	if err != nil {
		t.Fatal(err)
	}
	if other != nil {
		t.Fatal("RunID 不匹配应视为无断点")
	}
	missing := NewFileCheckpoint(filepath.Join(dir, "missing.json"))
	got2, err := missing.Load(context.Background(), "x")
	if err != nil || got2 != nil {
		t.Fatalf("文件不存在应返回 nil,nil：%v %v", got2, err)
	}
}

type fakeGauge struct{ n atomic.Int64 }

func (g *fakeGauge) OnlineInFlight() int { return int(g.n.Load()) }

func TestYieldPolicyHysteresis(t *testing.T) {
	g := &fakeGauge{}
	g.n.Store(9)
	y := &YieldPolicy{Watermark: 5, Resume: 2, Poll: time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- y.wait(ctx, g) }()

	select {
	case err := <-done:
		t.Fatalf("高水位时应阻塞，却返回：%v", err)
	case <-time.After(15 * time.Millisecond):
	}

	// 回落到 Resume 之上（3 >= 2）仍应保持让路（滞回）。
	g.n.Store(3)
	select {
	case err := <-done:
		t.Fatalf("滞回区间内应继续阻塞，却返回：%v", err)
	case <-time.After(15 * time.Millisecond):
	}

	// 低于 Resume 才恢复。
	g.n.Store(1)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("恢复后应 nil：%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("水位回落后续做未恢复")
	}
}

func TestYieldPolicyDisabledAndNilGauge(t *testing.T) {
	y := &YieldPolicy{Watermark: 0}
	if err := y.wait(context.Background(), &fakeGauge{}); err != nil {
		t.Fatal(err)
	}
	var nilYield *YieldPolicy
	if err := nilYield.wait(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerYieldWhenOnlineHigh(t *testing.T) {
	g := &fakeGauge{}
	g.n.Store(10) // 全程先高压
	go func() {
		time.Sleep(40 * time.Millisecond)
		g.n.Store(0) // 线上回落，放行预热
	}()
	var yieldEvents atomic.Int64
	targets := make([]Target, 10)
	for i := range targets {
		targets[i] = Target{Path: pathN(i), Group: GroupPublic, Heat: float64(10 - i)}
	}
	r := NewRunner(Options{
		Concurrency:  2,
		Plan:         PlanOptions{BatchSize: 10},
		MaxAttempts:  1,
		RetryBackoff: func(int) time.Duration { return 0 },
		Yield:        &YieldPolicy{Watermark: 5, Resume: 1, Poll: 2 * time.Millisecond},
		Traffic:      g,
		OnEvent: func(e Event) {
			if e.Type == EvYield {
				yieldEvents.Add(1)
			}
		},
	})
	rep, err := r.Run(context.Background(), targets, func(context.Context, Target) error {
		time.Sleep(2 * time.Millisecond)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Succeeded != 10 {
		t.Fatalf("让路恢复后应全部成功：%+v", rep)
	}
	if yieldEvents.Load() == 0 {
		t.Fatal("应至少触发一次让路事件")
	}
}

func TestContextCancelLeavesPagesPending(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	renderStarted := make(chan struct{})
	var startOnce sync.Once
	render := func(ctx context.Context, _ Target) error {
		startOnce.Do(func() { close(renderStarted) })
		<-ctx.Done()
		return ctx.Err()
	}
	r := NewRunner(Options{Concurrency: 1, Plan: PlanOptions{BatchSize: 10}, MaxAttempts: 1})
	done := make(chan *Report, 1)
	go func() {
		rep, err := r.Run(ctx, []Target{{Path: "/a", Heat: 1}, {Path: "/b", Heat: 1}}, render)
		if err != nil {
			done <- nil
			return
		}
		done <- rep
	}()
	<-renderStarted
	cancel()
	select {
	case rep := <-done:
		if rep != nil && rep.Succeeded == 2 {
			t.Fatal("取消后不应报告全部成功")
		}
	case <-time.After(time.Second):
		t.Fatal("取消后 Run 未返回")
	}
}

func TestRunIDStableAndContentSensitive(t *testing.T) {
	ts := []Target{{Path: "/a", Heat: 1}, {Path: "/b", Heat: 2}}
	id1 := RunIDFor(ts)
	id2 := RunIDFor(append([]Target(nil), ts...))
	if id1 != id2 || id1 == "" {
		t.Fatal("同清单应生成稳定 RunID")
	}
	other := []Target{{Path: "/a", Heat: 1}, {Path: "/c", Heat: 2}}
	if RunIDFor(other) == id1 {
		t.Fatal("清单内容变化应改变 RunID")
	}
}

func TestDeriveBoundsCalibratedProfile(t *testing.T) {
	b := DeriveBounds(BoundsInput{
		Pages: 300, ServiceSec: 0.2, Workers: 5, OnlineRate: 9,
		WarmDeadlineSec: 30, OnlineSLO: 0.01, OnlineQueueDeadlineSec: 1.0,
	})
	if !b.Feasible {
		t.Fatalf("应存在可行区间：%+v", b)
	}
	if b.Lower != 2 { // ceil(300*0.2/30)
		t.Fatalf("下限公式应为 2，实为 %d", b.Lower)
	}
	if b.Upper != 12 { // floor(0.5*1*5/0.2)
		t.Fatalf("上限公式应为 12，实为 %d", b.Upper)
	}
	if b.Recommended != 5 { // 2 + (12-2)/3 = 5
		t.Fatalf("推荐应为 5，实为 %d", b.Recommended)
	}
	if b.OnlineLoadSlots != 1.8 {
		t.Fatalf("线上负载槽位应为 1.8，实为 %v", b.OnlineLoadSlots)
	}

	// T_w=25s 时解析下限抬到 3，与仿真验证端点一致。
	b2 := DeriveBounds(BoundsInput{
		Pages: 300, ServiceSec: 0.2, Workers: 5, OnlineRate: 9,
		WarmDeadlineSec: 25, OnlineQueueDeadlineSec: 1.0,
	})
	if b2.Lower != 3 {
		t.Fatalf("T_w=25 下限应为 3，实为 %d", b2.Lower)
	}
	// 极端时限导致区间为空。
	b3 := DeriveBounds(BoundsInput{
		Pages: 300, ServiceSec: 0.2, Workers: 2, OnlineRate: 9,
		WarmDeadlineSec: 1, OnlineQueueDeadlineSec: 0.1,
	})
	if b3.Feasible {
		t.Fatal("极端参数应判定不可行")
	}
}

func pathN(i int) string {
	return "/p/" + itoa(i)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[pos:])
}
