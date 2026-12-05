package form

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"goweb/internal/model"
)

// 6 个字段、各产生 1 条错误的表单（age 额外挂了两条可同时失败的规则，
// 在多规则测试里单独覆盖）。
func curveFields() []model.Field {
	return []model.Field{
		{Name: "email", Label: "邮箱", Rule: "required,email"},
		{Name: "phone", Label: "手机号", Rule: "required,len:11:11"},
		{Name: "age", Label: "年龄", Rule: "int,len:1:3"},
		{Name: "city", Label: "城市", Rule: "oneof:bj|sh|gz"},
		{Name: "code", Label: "验证码", Rule: "required,len:6:6"},
		{Name: "nick", Label: "昵称", Rule: "len:2:12"},
	}
}

func curveBad() map[string]string {
	return map[string]string{
		"email": "x", "phone": "123", "age": "abc",
		"city": "sz", "code": "123", "nick": "x",
	}
}

func curveGood() map[string]string {
	return map[string]string{
		"email": "ann@example.com", "phone": "13800000000", "age": "28",
		"city": "bj", "code": "123456", "nick": "ann",
	}
}

func TestValidateAllCollectsEveryErrorInOrder(t *testing.T) {
	got := ValidateAll(curveFields(), curveBad())
	if len(got) != 6 {
		t.Fatalf("同一次校验应收集 6 条错误，实为 %d：%+v", len(got), got)
	}
	want := []Error{
		{Field: "email", Label: "邮箱", Rule: "email", Message: "邮箱格式不正确"},
		{Field: "phone", Label: "手机号", Rule: "len", Message: "手机号长度需在 11 到 11 之间"},
		{Field: "age", Label: "年龄", Rule: "int", Message: "年龄必须是整数"},
		{Field: "city", Label: "城市", Rule: "oneof", Message: "城市取值不在允许范围"},
		{Field: "code", Label: "验证码", Rule: "len", Message: "验证码长度需在 6 到 6 之间"},
		{Field: "nick", Label: "昵称", Rule: "len", Message: "昵称长度需在 2 到 12 之间"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("错误列表与顺序不符：\n got=%+v\nwant=%+v", got, want)
	}

	if errs := Validate(curveFields(), curveGood()); len(errs) != 0 {
		t.Fatalf("全部合法时不应有错误，实为 %v", errs)
	}
}

func TestValidateAllCollectsMultipleRulesPerField(t *testing.T) {
	// "abc" 既不是整数（int 失败），长度 3 又超出 len:1:2（len 失败）。
	fields := []model.Field{{Name: "age", Label: "年龄", Rule: "int,len:1:2"}}
	got := ValidateAll(fields, map[string]string{"age": "abc"})
	if len(got) != 2 {
		t.Fatalf("同一字段的两条规则错误都应收集，实为 %d：%+v", len(got), got)
	}
	if got[0].Rule != "int" || got[1].Rule != "len" {
		t.Fatalf("应按规则声明顺序收集，实为 %+v", got)
	}

	// 旧契约 Validate 仍只保留该字段第一条。
	legacy := Validate(fields, map[string]string{"age": "abc"})
	if len(legacy) != 1 || legacy["age"] != "年龄必须是整数" {
		t.Fatalf("Validate 应保持每字段首条错误的旧契约，实为 %v", legacy)
	}
}

func TestShardPartition(t *testing.T) {
	all := ValidateAll(curveFields(), curveBad()) // E=6

	shards := Shard(all, 2)
	if len(shards) != 3 {
		t.Fatalf("B=2 应切出 3 片，实为 %d", len(shards))
	}
	wantCount := []int{2, 2, 2}
	wantOffset := []int{0, 2, 4}
	wantMore := []bool{true, true, false}
	var joined []Error
	for i, s := range shards {
		if s.Count != wantCount[i] || s.Offset != wantOffset[i] || s.HasMore != wantMore[i] ||
			s.Index != i || s.Total != 6 || s.BatchSize != 2 {
			t.Fatalf("第 %d 片元数据不对：%+v", i, s)
		}
		joined = append(joined, s.Errors...)
	}
	if !reflect.DeepEqual(joined, all) {
		t.Fatal("各分片拼接后必须与全量错误列表一致")
	}

	// 不整除：B=4 → 4 + 2。
	shards = Shard(all, 4)
	if len(shards) != 2 || shards[0].Count != 4 || shards[1].Count != 2 ||
		!shards[0].HasMore || shards[1].HasMore {
		t.Fatalf("不整除分片不对：%+v", shards)
	}

	// size<=0 / size>=E 都是单片全量。
	for _, b := range []int{0, -1, 6, 10} {
		one := Shard(all, b)
		if len(one) != 1 || one[0].Count != 6 || one[0].HasMore {
			t.Fatalf("B=%d 应返回单片全量，实为 %+v", b, one)
		}
	}

	// 空错误返回一个 errors:[] 的空片，而不是 null。
	empty := Shard(nil, 3)
	if len(empty) != 1 || empty[0].Count != 0 || empty[0].Errors == nil {
		t.Fatalf("空列表应返回非 nil 空片：%+v", empty)
	}
	raw, _ := json.Marshal(empty[0])
	if !strings.Contains(string(raw), `"errors":[]`) {
		t.Fatalf("空片 JSON 应为 errors:[]，实为 %s", raw)
	}
}

func TestRoundsModel(t *testing.T) {
	cases := []struct {
		total, batch, want int
	}{
		{3, 1, 3},  // 遇错即返：提交次数 == 错误数
		{3, 2, 2},  // 分片折中
		{3, 3, 1},  // 全收集：恒为一
		{3, 10, 1}, // B>=E 等价全返
		{6, 1, 6},
		{6, 2, 3},
		{6, 3, 2},
		{6, 4, 2},
		{6, 6, 1},
		{0, 1, 0}, // 没有错误就没有报错轮
		{5, 0, 1}, // B<=0 视为不限批大小
	}
	for _, c := range cases {
		if got := Rounds(c.total, c.batch); got != c.want {
			t.Errorf("Rounds(E=%d,B=%d)=%d，期望 %d", c.total, c.batch, got, c.want)
		}
	}
}

// TestSubmissionCountTable 把“提交次数与错误数”的三种策略摊开在同一张表上，
// 数据全部来自真实的 ValidateAll + Shard/FirstBatch。
func TestSubmissionCountTable(t *testing.T) {
	// 故事现场：3 个字段各有 1 个错误，用户来回改了三次。
	fields := []model.Field{
		{Name: "email", Label: "邮箱", Rule: "email"},
		{Name: "age", Label: "年龄", Rule: "int"},
		{Name: "city", Label: "城市", Rule: "oneof:bj|sh|gz"},
	}
	in := map[string]string{"email": "bad", "age": "abc", "city": "zz"}
	all := ValidateAll(fields, in)
	if len(all) != 3 {
		t.Fatalf("前置条件 E=3 不成立，实为 %d", len(all))
	}

	// 策略一：遇错即返。每轮只交付稳定顺序下的第一条，用户修掉后下一条浮出。
	remaining := append([]Error(nil), all...)
	failFastRounds := 0
	for len(remaining) > 0 {
		first := FirstBatch(remaining, 1)
		if first.Count != 1 {
			t.Fatalf("遇错即返每轮应只交付 1 条，实为 %d", first.Count)
		}
		remaining = remaining[first.Count:] // 模拟用户修复本片报告的错误
		failFastRounds++
	}
	if failFastRounds != 3 {
		t.Fatalf("遇错即返的提交次数应等于错误数 3，实为 %d", failFastRounds)
	}

	// 策略二：一次全收集、一次全返 —— 恒为 1 次提交。
	if n := len(Shard(all, len(all))); n != 1 {
		t.Fatalf("全收集应恒为 1 次提交（1 片），实为 %d 片", n)
	}

	// 策略三：分片 B=2 —— 3 个错误压成 2 轮。
	sharded := Shard(all, 2)
	if len(sharded) != 2 || sharded[0].Count != 2 || sharded[1].Count != 1 {
		t.Fatalf("B=2 分片结果不对：%+v", sharded)
	}
	if Rounds(3, 2) != 2 {
		t.Fatal("ceil(3/2) 应为 2")
	}

	// RoundCurve 给出完整摊开表。
	curve := RoundCurve(3, []int{1, 2, 3}, all)
	wantRounds := []int{3, 2, 1}
	for i, p := range curve {
		if p.Rounds != wantRounds[i] {
			t.Fatalf("曲线第 %d 档 B=%d rounds=%d，期望 %d", i, p.BatchSize, p.Rounds, wantRounds[i])
		}
		if p.FirstBodyBytes <= 0 {
			t.Fatalf("B=%d 应附带真实首片字节数", p.BatchSize)
		}
	}
	// 体积随批大小线性增长的证据：B=3 首片明显大于 B=1 首片。
	if curve[2].FirstBodyBytes <= curve[0].FirstBodyBytes {
		t.Fatalf("全返体 %d 应大于单条体 %d", curve[2].FirstBodyBytes, curve[0].FirstBodyBytes)
	}
}

func TestIntervalBoundsFormula(t *testing.T) {
	// E=10, K=3 → B_lo=ceil(10/3)=4；W=1000,H=40,c=120 → B_hi=floor(960/120)=8。
	lo, hi := IntervalBounds(10, 3, 1000, 40, 120)
	if lo != 4 || hi != 8 {
		t.Fatalf("解析区间应为 [4,8]，实为 [%d,%d]", lo, hi)
	}
	if Rounds(10, lo) > 3 {
		t.Fatal("取下界 B_lo 必须满足提交轮数目标 K")
	}

	// 不设预算时上界截断到 E。
	lo, hi = IntervalBounds(10, 2, 0, 0, 0)
	if lo != 5 || hi != 10 {
		t.Fatalf("无预算约束区间应为 [5,10]，实为 [%d,%d]", lo, hi)
	}

	// 预算连一条错误（含外壳）都放不下：hi=0，区间为空。
	if _, hi := IntervalBounds(3, 1, 10, 0, 100); hi != 0 {
		t.Fatalf("预算不足时 B_hi 应为 0，实为 %d", hi)
	}

	// 退化输入。
	if lo, hi := IntervalBounds(0, 2, 100, 0, 10); lo != 0 || hi != 0 {
		t.Fatalf("E=0 区间应为 [0,0]，实为 [%d,%d]", lo, hi)
	}
}

func TestPlanBatchWithRealBytes(t *testing.T) {
	all := ValidateAll(curveFields(), curveBad()) // E=6

	// K=2 的轮数目标：B_lo=ceil(6/2)=3；W=1024 对真实中文错误体足够宽松。
	plan := PlanBatch(PlanConfig{TotalErrors: 6, MaxRounds: 2, BudgetBytes: 1024, Errors: all})
	if !plan.Feasible {
		t.Fatalf("默认预算下区间应可行：%s", plan.Reason)
	}
	if plan.MinBatch != 3 {
		t.Fatalf("B_lo 应为 3，实为 %d", plan.MinBatch)
	}
	if plan.MaxBatch < plan.MinBatch || plan.MaxBatch > 6 {
		t.Fatalf("B_hi 应落在 [3,6]，实为 %d", plan.MaxBatch)
	}
	if plan.Preferred != 3 || plan.RoundsAtPreferred != 2 {
		t.Fatalf("推荐值应为 B=3/R=2，实为 B=%d R=%d", plan.Preferred, plan.RoundsAtPreferred)
	}
	if plan.BodyBytes > 1024 {
		t.Fatalf("推荐片 %d 字节超出预算 1024", plan.BodyBytes)
	}
	// B_hi 必须是预算内最大档：本档不超预算，再大一档超预算（或已到 E）。
	if b := batchBodyBytes(all, 6, plan.MaxBatch); b > 1024 {
		t.Fatalf("B_hi=%d 实测 %d 字节超预算", plan.MaxBatch, b)
	}
	if plan.MaxBatch < 6 {
		if b := batchBodyBytes(all, 6, plan.MaxBatch+1); b <= 1024 {
			t.Fatalf("B_hi=%d 不是最大可行批：B=%d 仍只有 %d 字节", plan.MaxBatch, plan.MaxBatch+1, b)
		}
	}

	// 预算恰好只够一片：W=单片体积，K=6 → B_lo=1，区间 [1,>=1] 可行。
	oneBody := batchBodyBytes(all, 6, 1)
	exact := PlanBatch(PlanConfig{TotalErrors: 6, MaxRounds: 6, BudgetBytes: oneBody, Errors: all})
	if !exact.Feasible || exact.MaxBatch != 1 || exact.Preferred != 1 {
		t.Fatalf("预算恰好容纳 1 条时应得可行区间且推荐 B=1：%+v", exact)
	}

	// 预算小于单片体积：区间为空，给出差距说明，Preferred 退化为 B_hi=0。
	tight := PlanBatch(PlanConfig{TotalErrors: 6, MaxRounds: 2, BudgetBytes: oneBody - 1, Errors: all})
	if tight.Feasible {
		t.Fatal("预算小于任何单片体积时区间必须为空")
	}
	if tight.MinBatch != 3 || tight.MaxBatch != 0 || tight.Preferred != 0 {
		t.Fatalf("空区间数值不对：%+v", tight)
	}
	if tight.Reason == "" {
		t.Fatal("空区间必须返回可操作的处置建议")
	}

	// E=0。
	zero := PlanBatch(PlanConfig{TotalErrors: 0, MaxRounds: 2, BudgetBytes: 1024})
	if !zero.Feasible || zero.Preferred != 0 || zero.Reason == "" {
		t.Fatalf("无错误规划结果不对：%+v", zero)
	}

	// K 缺省按 1（一次提交目标）处理：B_lo=E。
	once := PlanBatch(PlanConfig{TotalErrors: 6, BudgetBytes: 1 << 20, Errors: all})
	if once.MaxRounds != 1 || once.MinBatch != 6 || once.Preferred != 6 || once.RoundsAtPreferred != 1 {
		t.Fatalf("K 缺省应等价目标一次全返：%+v", once)
	}
}
