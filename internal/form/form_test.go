package form

import (
	"testing"

	"goweb/internal/model"
)

func TestPhoneRule(t *testing.T) {
	fields := []model.Field{{Name: "phone", Label: "手机号", Rule: "required,phone"}}
	ok := []string{"13800138000", "13912345678", "19999999999"}
	for _, v := range ok {
		if errs := Validate(fields, map[string]string{"phone": v}); len(errs) != 0 {
			t.Fatalf("手机号 %s 应通过，实得 %v", v, errs)
		}
	}
	bad := []string{"", "12345", "23800138000", "12800138000", "1380013800a"}
	for _, v := range bad {
		errs := Validate(fields, map[string]string{"phone": v})
		if _, ok := errs["phone"]; !ok {
			t.Fatalf("手机号 %q 应报错，实得 %v", v, errs)
		}
	}
}

func TestValidateCollectsAllErrors(t *testing.T) {
	fields := []model.Field{
		{Name: "email", Label: "邮箱", Rule: "required,email"},
		{Name: "age", Label: "年龄", Rule: "int"},
		{Name: "sku", Label: "商品", Rule: "oneof:a|b"},
	}
	errs := Validate(fields, map[string]string{"email": "bad", "age": "x", "sku": "c"})
	if len(errs) != 3 {
		t.Fatalf("应一次收集 3 条错误，实得 %v", errs)
	}
}
