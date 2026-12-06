// Package form 做字段校验，一次收集全部错误而不是遇错即返。
package form

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"goweb/internal/model"
)

// rePhone 中国大陆手机号：1 开头，第二位 3-9，共 11 位。
var rePhone = regexp.MustCompile(`^1[3-9]\d{9}$`)

// Validate 返回 字段名 -> 错误说明，全通过时返回空表。
// 一条 Rule 里可以用逗号写多条，逐条套用，保留第一条错误。
func Validate(fields []model.Field, in map[string]string) map[string]string {
	errs := map[string]string{}
	for _, f := range fields {
		v := strings.TrimSpace(in[f.Name])
		for _, one := range strings.Split(f.Rule, ",") {
			if msg := apply(f, strings.TrimSpace(one), v); msg != "" {
				errs[f.Name] = msg
				break
			}
		}
	}
	return errs
}

func apply(f model.Field, rule, v string) string {
	if rule == "" {
		return ""
	}
	parts := strings.Split(rule, ":")
	switch parts[0] {
	case "required":
		if v == "" {
			return f.Label + "不能为空"
		}
	case "email":
		if v != "" && (!strings.Contains(v, "@") || !strings.Contains(v, ".")) {
			return f.Label + "格式不正确"
		}
	case "phone":
		if v != "" && !rePhone.MatchString(v) {
			return f.Label + "必须是 11 位手机号"
		}
	case "int":
		if v != "" {
			if _, err := strconv.Atoi(v); err != nil {
				return f.Label + "必须是整数"
			}
		}
	case "len":
		if len(parts) != 3 {
			return "规则写法错误"
		}
		lo, _ := strconv.Atoi(parts[1])
		hi, _ := strconv.Atoi(parts[2])
		if n := len([]rune(v)); n != 0 && (n < lo || n > hi) {
			return fmt.Sprintf("%s长度需在 %d 到 %d 之间", f.Label, lo, hi)
		}
	case "oneof":
		if len(parts) != 2 {
			return "规则写法错误"
		}
		ok := false
		for _, cand := range strings.Split(parts[1], "|") {
			if v == cand {
				ok = true
			}
		}
		if !ok {
			return f.Label + "取值不在允许范围"
		}
	default:
		return "未知规则 " + parts[0]
	}
	return ""
}
