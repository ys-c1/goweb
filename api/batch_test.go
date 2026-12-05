package api

import (
	"testing"
)

// threeErrorPage 复刻任务现场：一个表单里有 3 个错误，
// 旧的遇错即返会让用户提交 3 次、每次只看到一个标红。
func threeErrorPage() Page {
	return Page{
		Name:  "signup",
		Title: "注册",
		Forms: []Field{
			{Name: "email", Label: "邮箱", Rule: "email"},
			{Name: "age", Label: "年龄", Rule: "int"},
			{Name: "city", Label: "城市", Rule: "oneof:bj|sh|gz"},
		},
	}
}

var threeBad = map[string]string{"email": "bad", "age": "abc", "city": "zz"}
var threeFix = map[string]string{"email": "a@b.com", "age": "20", "city": "bj"}

// runRepairLoop 模拟真实用户循环：每次提交拿到本片错误，把片中字段改成
// 合法值后重提，直到没有错误。返回“带错误的提交轮数”（不含最终成功提交）。
func runRepairLoop(t *testing.T, a *App, page Page, bad, fix map[string]string) int {
	t.Helper()
	cur := make(map[string]string, len(bad))
	for k, v := range bad {
		cur[k] = v
	}
	errorRounds := 0
	for i := 0; i < 10; i++ {
		report, errs, html, err := a.SubmitBatched(page, cur, map[string]string{"body": "<form/>"})
		if err != nil {
			t.Fatalf("第 %d 轮 SubmitBatched 出错：%v", i+1, err)
		}
		if html == "" {
			t.Fatalf("第 %d 轮渲染结果为空", i+1)
		}
		if len(errs) == 0 {
			return errorRounds
		}
		errorRounds++
		// 每轮都是一次独立的全量校验：Total 是“本轮仍未修复”的错误数，
		// 随用户修复逐轮缩小；报告内全量列表与分片元数据必须自洽。
		if report.Total != len(report.Errors) || report.Batch.Total != report.Total {
			t.Fatalf("第 %d 轮报告自洽性不对：Total=%d all=%d batch.Total=%d",
				i+1, report.Total, len(report.Errors), report.Batch.Total)
		}
		if report.Batch.Count != len(errs) {
			t.Fatalf("第 %d 轮分片条数 %d 与错误表长度 %d 不一致", i+1, report.Batch.Count, len(errs))
		}
		for f := range errs {
			v, ok := fix[f]
			if !ok {
				t.Fatalf("测试夹具缺少字段 %q 的合法修复值", f)
			}
			cur[f] = v // 用户修掉本片报告的字段
		}
	}
	t.Fatal("修复循环超过 10 轮仍未收敛")
	return -1
}

// TestSubmitBatchedAutoPlanCutsThreeRounds 验证核心诉求：
// 默认 K=2 的自动规划给出 B=ceil(3/2)=2，3 个错误只需 2 个报错轮。
func TestSubmitBatchedAutoPlanCutsThreeRounds(t *testing.T) {
	a := newApp(t) // DefaultOptions：ErrorBatchSize=0 自动，K=2，W=1024
	if a.Opt.ErrorBatchSize != 0 || a.Opt.ErrorMaxRounds != 2 || a.Opt.ErrorBudgetBytes != 1024 {
		t.Fatalf("默认分片参数不对：%+v", a.Opt)
	}
	rounds := runRepairLoop(t, a, threeErrorPage(), threeBad, threeFix)
	if rounds != 2 {
		t.Fatalf("自动分片应把 3 个错误压到 2 个报错轮，实为 %d", rounds)
	}
}

// TestSubmitBatchedBatchOneReproducesFailFast 显式 B=1 时
// 完整复现“改完再提交又标红下一个”的三轮往返。
func TestSubmitBatchedBatchOneReproducesFailFast(t *testing.T) {
	a := newApp(t)
	a.Opt.ErrorBatchSize = 1
	rounds := runRepairLoop(t, a, threeErrorPage(), threeBad, threeFix)
	if rounds != 3 {
		t.Fatalf("B=1 等价遇错即返，应需 3 个报错轮，实为 %d", rounds)
	}
}

// TestSubmitBatchedFullCollectOneRound B>=E 时一次返回全部 3 条。
func TestSubmitBatchedFullCollectOneRound(t *testing.T) {
	a := newApp(t)
	a.Opt.ErrorBatchSize = 3
	page := threeErrorPage()
	report, errs, _, err := a.SubmitBatched(page, threeBad, map[string]string{"body": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 3 || report.Batch.Count != 3 || report.Batch.HasMore {
		t.Fatalf("全收集应一次交付 3 条且无更多：errs=%v batch=%+v", errs, report.Batch)
	}
	if len(report.Errors) != 3 {
		t.Fatalf("报告应携带校验层全量错误 3 条，实为 %d", len(report.Errors))
	}
	if report.BodyBytes <= 0 || report.BodyBytes != report.Batch.JSONBytes() {
		t.Fatalf("BodyBytes 应等于分片真实字节数：%d vs %d", report.BodyBytes, report.Batch.JSONBytes())
	}
	// 返回的错误表就是本片（Page 按值传入，渲染在方法内使用副本）。
	if errs["email"] != "邮箱格式不正确" || errs["age"] != "年龄必须是整数" ||
		errs["city"] != "城市取值不在允许范围" {
		t.Fatalf("本片错误表内容不对：%v", errs)
	}
}

// TestSubmitBatchedRoundTargetOneAutoSizesToAll K=1（要求一次提交）
// 时自动批大小应取 B_lo=E，等价全收集。
func TestSubmitBatchedRoundTargetOneAutoSizesToAll(t *testing.T) {
	a := newApp(t)
	a.Opt.ErrorMaxRounds = 1
	report, _, _, err := a.SubmitBatched(threeErrorPage(), threeBad, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Plan.MinBatch != 3 || report.BatchSize != 3 || report.Batch.Count != 3 {
		t.Fatalf("K=1 应自动选 B=3 全返：plan=%+v batch=%+v", report.Plan, report.Batch)
	}
}

// TestSubmitBatchedExplicitBatchRespected 显式 B=2 时首片 2 条、
// 带 HasMore，且规划区间仍在报告中可供观测。
func TestSubmitBatchedExplicitBatchRespected(t *testing.T) {
	a := newApp(t)
	a.Opt.ErrorBatchSize = 2
	report, errs, _, err := a.SubmitBatched(threeErrorPage(), threeBad, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 2 || report.Batch.Count != 2 || !report.Batch.HasMore || report.Batch.Offset != 0 {
		t.Fatalf("B=2 首片应为 2 条且 HasMore：errs=%v batch=%+v", errs, report.Batch)
	}
	if len(report.Plan.Reason) == 0 && !report.Plan.Feasible {
		t.Fatal("规划不可行时应给出原因")
	}
}

func TestNewRejectsNegativeErrorBatchSize(t *testing.T) {
	opt := DefaultOptions()
	opt.ErrorBatchSize = -1
	if _, err := New(opt, "x", nil); err == nil {
		t.Fatal("负的 ErrorBatchSize 应在 New 时被拒绝")
	}
}

// sixErrorPage 是 6 字段各 1 条错误的表单，对应区间推导里的 E=6。
func sixErrorPage() Page {
	return Page{
		Name: "signup6",
		Forms: []Field{
			{Name: "email", Label: "邮箱", Rule: "email"},
			{Name: "phone", Label: "手机号", Rule: "len:11:11"},
			{Name: "age", Label: "年龄", Rule: "int"},
			{Name: "city", Label: "城市", Rule: "oneof:bj|sh|gz"},
			{Name: "code", Label: "验证码", Rule: "len:6:6"},
			{Name: "nick", Label: "昵称", Rule: "len:2:12"},
		},
	}
}

var sixBad = map[string]string{
	"email": "bad", "phone": "123", "age": "abc",
	"city": "zz", "code": "123", "nick": "x",
}

var sixFix = map[string]string{
	"email": "a@b.com", "phone": "13800000000", "age": "28",
	"city": "bj", "code": "123456", "nick": "ann",
}

// TestPlannedStableBatchHitsRoundTarget 验证区间下界不是纸面公式：
// E=6、目标 K=2 时 B_lo=ceil(6/2)=3，把 B 稳定配成 3，
// 修复循环恰好 2 个报错轮；B=1 则恰好 6 轮。
func TestPlannedStableBatchHitsRoundTarget(t *testing.T) {
	shard := newApp(t)
	shard.Opt.ErrorBatchSize = 3 // form.PlanBatch(E=6,K=2).MinBatch
	if rounds := runRepairLoop(t, shard, sixErrorPage(), sixBad, sixFix); rounds != 2 {
		t.Fatalf("稳定批 B=3 应恰好 2 个报错轮，实为 %d", rounds)
	}

	failFast := newApp(t)
	failFast.Opt.ErrorBatchSize = 1
	if rounds := runRepairLoop(t, failFast, sixErrorPage(), sixBad, sixFix); rounds != 6 {
		t.Fatalf("稳定批 B=1 应恰好 6 个报错轮，实为 %d", rounds)
	}
}

func TestLegacySubmitStillCollectsAcrossFields(t *testing.T) {
	// 旧契约与既有测试语义保持不变。
	a := newApp(t)
	page := Page{Forms: []Field{
		{Name: "email", Label: "邮箱", Rule: "required,email"},
		{Name: "age", Label: "年龄", Rule: "int"},
	}}
	errs, _, err := a.Submit(page, map[string]string{"email": "x", "age": "abc"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 2 {
		t.Fatalf("旧 Submit 仍应跨字段收集两条：%v", errs)
	}
}
