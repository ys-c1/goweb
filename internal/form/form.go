// Package form 做字段校验，一次收集全部错误而不是遇错即返。
package form

import (
	"fmt"
	"strconv"
	"strings"

	"goweb/internal/model"
)

// crossRules 是跨字段规则名集合：这类规则求值时要读取其他字段的值。
// 它正好等于草稿恢复时必须重跑的校验集合——理由见 ValidateCross。
var crossRules = map[string]bool{
	"same": true, // same:field  当前值必须与 field 一致（如两次密码）
	"gt":   true, // gt:field    当前整数必须大于 field（如上下限）
}

// IsCross 判断一条规则是否依赖其他字段。
func IsCross(rule string) bool {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return false
	}
	return crossRules[strings.Split(rule, ":")[0]]
}

// Validate 全量校验（提交路径）：单字段规则与跨字段规则逐条套用，保留每字段第一条错误。
func Validate(fields []model.Field, in map[string]string) map[string]string {
	return validate(fields, in, false)
}

// ValidateCross 只跑跨字段规则（草稿恢复路径）。
//
// 为什么恢复时重跑的集合恰好等于跨字段规则：
// 单字段规则（required/email/int/len/oneof）是只依赖字段自身值的纯函数，
// 草稿存盘时它对值 v 成立，恢复把同一个 v 原样回填，结论必然仍成立，重跑没有信息量；
// 跨字段规则还依赖被引用字段，而该字段在用户离开期间可能已被服务端改写，
// 草稿自身不变、规则结论却可能已经翻转——不重跑，恢复路径就是一条校验后门。
// 提交路径（Validate）始终无条件全量校验，是最后一道闸。
func ValidateCross(fields []model.Field, in map[string]string) map[string]string {
	return validate(fields, in, true)
}

func validate(fields []model.Field, in map[string]string, crossOnly bool) map[string]string {
	errs := map[string]string{}
	for _, f := range fields {
		v := strings.TrimSpace(in[f.Name])
		for _, one := range strings.Split(f.Rule, ",") {
			one = strings.TrimSpace(one)
			// 仅跨字段模式下跳过单字段规则；全量模式两种规则都跑。
			if crossOnly && !IsCross(one) {
				continue
			}
			if msg := apply(f, one, v, in); msg != "" {
				errs[f.Name] = msg
				break
			}
		}
	}
	return errs
}

// CountRules 统计规则条数；crossOnly 为 true 时只统计跨字段规则。
// 用来对照两条路径实际执行的校验规模。
func CountRules(fields []model.Field, crossOnly bool) int {
	n := 0
	for _, f := range fields {
		for _, one := range strings.Split(f.Rule, ",") {
			one = strings.TrimSpace(one)
			if one == "" {
				continue
			}
			if crossOnly && !IsCross(one) {
				continue
			}
			n++
		}
	}
	return n
}

func apply(f model.Field, rule, v string, in map[string]string) string {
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
	case "same":
		if len(parts) != 2 {
			return "规则写法错误"
		}
		other := strings.TrimSpace(in[parts[1]])
		// 两边都空时交给 required 判定，避免重复报错。
		if v != "" || other != "" {
			if v != other {
				return fmt.Sprintf("%s与%s不一致", f.Label, parts[1])
			}
		}
	case "gt":
		if len(parts) != 2 {
			return "规则写法错误"
		}
		n1, err1 := strconv.Atoi(v)
		n2, err2 := strconv.Atoi(strings.TrimSpace(in[parts[1]]))
		// 任一方不是整数时交给各自的 int 规则；跨字段规则只比较两个合法整数。
		if err1 == nil && err2 == nil && n1 <= n2 {
			return fmt.Sprintf("%s必须大于%s", f.Label, parts[1])
		}
	default:
		return "未知规则 " + parts[0]
	}
	return ""
}
