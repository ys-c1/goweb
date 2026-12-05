package form

import (
	"testing"

	"goweb/internal/model"
)

func TestSingleFieldRulesStillWork(t *testing.T) {
	fields := []model.Field{
		{Name: "email", Label: "邮箱", Rule: "required,email"},
		{Name: "age", Label: "年龄", Rule: "int"},
	}
	errs := Validate(fields, map[string]string{"email": "x", "age": "abc"})
	if len(errs) != 2 {
		t.Fatalf("应收集两条错误，实为 %v", errs)
	}
}

func TestSameRule(t *testing.T) {
	fields := []model.Field{
		{Name: "pwd", Label: "密码", Rule: "required"},
		{Name: "pwd2", Label: "确认密码", Rule: "same:pwd"},
	}
	if errs := Validate(fields, map[string]string{"pwd": "a", "pwd2": "a"}); len(errs) != 0 {
		t.Fatalf("一致时不应报错：%v", errs)
	}
	errs := Validate(fields, map[string]string{"pwd": "a", "pwd2": "b"})
	if _, ok := errs["pwd2"]; !ok {
		t.Fatalf("不一致应落在 pwd2 上：%v", errs)
	}
	// 两边都空交给 required，same 不重复报错。
	if errs := Validate(fields, map[string]string{}); errs["pwd2"] != "" {
		t.Fatalf("双空不应由 same 报错：%v", errs)
	}
}

func TestGtRule(t *testing.T) {
	fields := []model.Field{
		{Name: "lo", Label: "下限", Rule: "int"},
		{Name: "hi", Label: "上限", Rule: "int,gt:lo"},
	}
	if errs := Validate(fields, map[string]string{"lo": "1", "hi": "2"}); len(errs) != 0 {
		t.Fatalf("2>1 应通过：%v", errs)
	}
	if errs := Validate(fields, map[string]string{"lo": "5", "hi": "5"}); errs["hi"] == "" {
		t.Fatalf("相等不满足大于，应报错：%v", errs)
	}
	// 非整数交给 int 规则，gt 不越俎代庖：隔离出跨字段集合看，gt 对非整数静默跳过。
	if errs := ValidateCross(fields, map[string]string{"lo": "x", "hi": "y"}); len(errs) != 0 {
		t.Fatalf("非整数不应由 gt 报错：%v", errs)
	}
}

func TestIsCross(t *testing.T) {
	cases := map[string]bool{
		"required": false, "email": false, "int": false,
		"len:2:10": false, "oneof:a|b": false, "": false,
		"same:pwd": true, "gt:lo": true,
	}
	for rule, want := range cases {
		if got := IsCross(rule); got != want {
			t.Errorf("IsCross(%q)=%v，want %v", rule, got, want)
		}
	}
}

// 两个字段各带一条单字段规则和一条跨字段规则：全量 4 条，跨字段正好 2 条（一半）。
func crossForm() []model.Field {
	return []model.Field{
		{Name: "pwd", Label: "密码", Rule: "required,gt:lo"},
		{Name: "pwd2", Label: "确认密码", Rule: "required,same:pwd"},
	}
}

func TestCountRulesHalf(t *testing.T) {
	fields := crossForm()
	full := CountRules(fields, false)
	cross := CountRules(fields, true)
	if full != 4 || cross != 2 || cross*2 != full {
		t.Fatalf("恢复路径应跑全量的一半：full=%d cross=%d", full, cross)
	}
}

func TestValidateCrossOnlyTouchesCrossRules(t *testing.T) {
	fields := crossForm()
	in := map[string]string{"pwd": "", "pwd2": "", "lo": "9"}
	// 全量：两条 required 必中；跨字段：pwd 空值被 gt 跳过、双空被 same 跳过。
	full := Validate(fields, in)
	cross := ValidateCross(fields, in)
	if len(full) != 2 {
		t.Fatalf("全量应报两条 required：%v", full)
	}
	if len(cross) != 0 {
		t.Fatalf("跨字段集合在双空下应为零错误：%v", cross)
	}
	// 制造跨字段冲突：pwd2 与 pwd 不一致。单字段规则此时全过，错误只可能来自跨字段。
	in = map[string]string{"pwd": "a", "pwd2": "b", "lo": "0"}
	cross = ValidateCross(fields, in)
	if _, ok := cross["pwd2"]; !ok {
		t.Fatalf("same 冲突应被跨字段校验抓到：%v", cross)
	}
	if _, ok := cross["pwd"]; ok {
		t.Fatalf("pwd 没有跨字段冲突，不应报错：%v", cross)
	}
}

// 跨字段校验命中的错误必须是全量校验错误的子集——恢复路径不会比提交路径更宽松。
func TestCrossErrsSubsetOfFull(t *testing.T) {
	fields := crossForm()
	in := map[string]string{"pwd": "5", "pwd2": "6", "lo": "9"}
	cross := ValidateCross(fields, in)
	full := Validate(fields, in)
	for name := range cross {
		if _, ok := full[name]; !ok {
			t.Fatalf("跨字段错误 %q 必须也能被全量校验发现，full=%v", name, full)
		}
	}
}
