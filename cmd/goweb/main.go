package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"goweb/api"
	"goweb/internal/form"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: goweb demo")
		os.Exit(2)
	}
	layout := "<html><title>{{title}}</title><body>{{slot:body}}{{partial:foot}}</body></html>"
	app, err := api.New(api.DefaultOptions(), layout, map[string]string{"foot": "<footer>v1</footer>"})
	if err != nil {
		fmt.Fprintln(os.Stderr, "init failed:", err)
		os.Exit(1)
	}
	page := api.Page{Name: "signup", Title: "注册", Data: map[string]any{"user": "ann"},
		Forms: []api.Field{{Name: "email", Label: "邮箱", Rule: "required,email"}}}
	html, err := app.Render(page, map[string]string{"body": "<form>{{user}}</form>"})
	fmt.Println("render:", html, "err:", err)

	errs, _, _ := app.Submit(page, map[string]string{"email": "bad"}, map[string]string{"body": "x"})
	fmt.Println("form errs:", errs)

	sid := app.Login("ann")
	sess, err := app.Sessions.Get(sid)
	fmt.Println("session:", sess.User, "err:", err)

	rs, ok, failed := app.Aggregate([]api.Call{
		{Name: "profile", Fn: func() (string, error) { return "ann", nil }},
		{Name: "orders", Fn: func() (string, error) { time.Sleep(20 * time.Millisecond); return "3", nil }},
	})
	fmt.Println("bff ok:", ok, "failed:", failed, "n:", len(rs))

	demoFormBatching()
}

// batchForm 是 6 个字段各含 1 条错误的表单，用于摊开提交次数与错误数。
func batchForm() []api.Field {
	return []api.Field{
		{Name: "email", Label: "邮箱", Rule: "required,email"},
		{Name: "phone", Label: "手机号", Rule: "required,len:11:11"},
		{Name: "age", Label: "年龄", Rule: "int,len:1:3"},
		{Name: "city", Label: "城市", Rule: "oneof:bj|sh|gz"},
		{Name: "code", Label: "验证码", Rule: "required,len:6:6"},
		{Name: "nick", Label: "昵称", Rule: "len:2:12"},
	}
}

func batchBad() map[string]string {
	return map[string]string{
		"email": "x", "phone": "123", "age": "abc",
		"city": "sz", "code": "123", "nick": "x",
	}
}

func batchFix() map[string]string {
	return map[string]string{
		"email": "ann@example.com", "phone": "13800000000", "age": "28",
		"city": "bj", "code": "123456", "nick": "ann",
	}
}

func demoFormBatching() {
	fields := batchForm()
	bad := batchBad()
	all := form.ValidateAll(fields, bad)

	fmt.Println("\n==== 表单分片：提交次数 × 错误数 ====")
	fmt.Printf("一次全量收集 E=%d 条错误：\n", len(all))
	for _, e := range all {
		fmt.Printf("  - %-5s %-4s [%s] %s\n", e.Field, e.Label, e.Rule, e.Message)
	}

	fmt.Println("\n批大小曲线（R = ceil(E/B)，体积为首片 Batch 的真实 JSON 字节）：")
	for _, p := range form.RoundCurve(len(all), []int{1, 2, 3, len(all)}, all) {
		fmt.Printf("  B=%-2d 报错提交轮数=%d  首片响应体=%d B\n", p.BatchSize, p.Rounds, p.FirstBodyBytes)
	}

	plan := form.PlanBatch(form.PlanConfig{TotalErrors: len(all), MaxRounds: 2, BudgetBytes: 1024, Errors: all})
	fmt.Printf("\n区间规划 K=2 / W=1024B：B∈[%d,%d] feasible=%v 推荐稳定批 B=%d -> R=ceil(E/B)=%d 首片体=%dB\n",
		plan.MinBatch, plan.MaxBatch, plan.Feasible, plan.Preferred, plan.RoundsAtPreferred, plan.BodyBytes)
	oneBody := form.FirstBatch(all, 1).JSONBytes()
	tight := form.PlanBatch(form.PlanConfig{TotalErrors: len(all), MaxRounds: 2, BudgetBytes: oneBody - 1, Errors: all})
	fmt.Printf("紧预算反例 K=2 / W=%dB（单条首片约 %dB）：B∈[%d,%d] feasible=%v\n  %s\n",
		oneBody-1, oneBody, tight.MinBatch, tight.MaxBatch, tight.Feasible, tight.Reason)

	// 端到端修复循环（6 错误表单）：
	//  - 分片 App 使用区间推荐的“稳定批” B=3：每轮都交付 3 条，恰好 2 个报错轮；
	//  - 遇错即返 App 使用 B=1：6 个错误需要 6 个报错轮。
	shardOpt := api.DefaultOptions()
	shardOpt.ErrorBatchSize = plan.Preferred // 由 [B_lo,B_hi] 划出的推荐批，配置一次、每轮稳定
	shardApp, err := api.New(shardOpt, "<html>{{slot:body}}</html>", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "shard app init failed:", err)
		return
	}
	runRepairLoop(fmt.Sprintf("6 错误·分片 B=%d（区间推荐，目标 K=2）", plan.Preferred),
		shardApp, fields, bad, batchFix())

	failFastOpt := api.DefaultOptions()
	failFastOpt.ErrorBatchSize = 1
	failFastApp, err := api.New(failFastOpt, "<html>{{slot:body}}</html>", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "failfast app init failed:", err)
		return
	}
	runRepairLoop("6 错误·遇错即返 B=1", failFastApp, fields, bad, batchFix())

	// 任务现场的三错误表单：默认自动规划（K=2）首轮 B=ceil(3/2)=2，
	// 把“来回三次”压成两个报错轮；B=1 则仍是三轮。
	threeFields := []api.Field{
		{Name: "email", Label: "邮箱", Rule: "email"},
		{Name: "age", Label: "年龄", Rule: "int"},
		{Name: "city", Label: "城市", Rule: "oneof:bj|sh|gz"},
	}
	threeBad := map[string]string{"email": "bad", "age": "abc", "city": "zz"}
	threeFix := map[string]string{"email": "a@b.com", "age": "20", "city": "bj"}
	autoApp, err := api.New(api.DefaultOptions(), "<html>{{slot:body}}</html>", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "auto app init failed:", err)
		return
	}
	runRepairLoop("三错误现场·自动分片(默认 K=2)", autoApp, threeFields, threeBad, threeFix)
	runRepairLoop("三错误现场·遇错即返 B=1", failFastApp, threeFields, threeBad, threeFix)
}

// runRepairLoop 模拟用户“提交 -> 看本片标红 -> 修复片中字段 -> 重提”的循环。
func runRepairLoop(title string, app *api.App, fields []api.Field, bad, fix map[string]string) {
	cur := make(map[string]string, len(bad))
	for k, v := range bad {
		cur[k] = v
	}
	errorRounds := 0
	fmt.Printf("\n-- %s --\n", title)
	for round := 1; round <= 20; round++ {
		report, errs, _, err := app.SubmitBatched(api.Page{Name: "signup", Forms: fields}, cur,
			map[string]string{"body": "x"})
		if err != nil {
			fmt.Println("  submit error:", err)
			return
		}
		if len(errs) == 0 {
			fmt.Printf("  第 %d 次提交：全部通过（其中带错误的提交共 %d 轮）\n", round, errorRounds)
			return
		}
		errorRounds++
		msgs := make([]string, 0, len(report.Batch.Errors))
		for _, e := range report.Batch.Errors {
			msgs = append(msgs, fmt.Sprintf("%s=%s", e.Field, e.Message))
		}
		fmt.Printf("  第 %d 次提交：本片 %d 条（本轮剩余 E=%d，has_more=%v，body=%dB）：%s\n",
			round, report.Batch.Count, report.Total, report.Batch.HasMore, report.BodyBytes,
			strings.Join(msgs, "；"))
		for f := range errs {
			if v, ok := fix[f]; ok {
				cur[f] = v
			}
		}
	}
	fmt.Println("  超过 20 轮仍未收敛")
}
