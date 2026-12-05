// Package form 做字段校验：一次跑完全部字段的全部规则，收集全部错误而不是遇错即返。
//
// 历史契约 Validate 返回 字段名 -> 错误说明（每字段至多一条、首条规则胜出）；
// ValidateAll 返回结构化的 []Error，不丢弃同一次校验里的任何错误，
// batch.go 再在其上提供分片交付与批大小区间规划。
package form

import (
	"fmt"
	"strconv"
	"strings"

	"goweb/internal/model"
)

// Error 是一条结构化校验错误。
//
// 返回结构从 map[string]string 升级为错误列表：map 的键是字段名，
// 每个字段只能承载一条消息，无法表达“同一字段的多条规则同时失败”，
// 也无法携带分片序号/总量等元数据。全收集与分片都以 []Error 为唯一数据源。
type Error struct {
	Field   string `json:"field"`   // 字段名
	Label   string `json:"label"`   // 字段中文标签
	Rule    string `json:"rule"`    // 失败的规则名（required/email/int/len/oneof）
	Message string `json:"message"` // 可直接展示的错误说明
}

// Validate 返回 字段名 -> 该字段第一条错误说明，全通过时返回空表。
// 这是兼容旧调用方与旧测试的契约：字段顺序取 ValidateAll 的稳定顺序，
// 同一字段有多条规则失败时只保留第一条（与历史行为一致）。
func Validate(fields []model.Field, in map[string]string) map[string]string {
	errs := map[string]string{}
	for _, e := range ValidateAll(fields, in) {
		if _, ok := errs[e.Field]; !ok {
			errs[e.Field] = e.Message
		}
	}
	return errs
}

// ValidateAll 逐条字段、逐条规则执行，收集同一次校验里的全部错误。
// 顺序固定为“字段声明顺序 × 规则逗号顺序”，因此分片顺序稳定、可复现，
// 用户每轮修掉本片错误后重提，下一片自然按同一顺序浮出。
func ValidateAll(fields []model.Field, in map[string]string) []Error {
	var out []Error
	for _, f := range fields {
		v := strings.TrimSpace(in[f.Name])
		for _, raw := range strings.Split(f.Rule, ",") {
			rule := strings.TrimSpace(raw)
			if rule == "" {
				continue
			}
			name, msg := check(f, rule, v)
			if msg != "" {
				out = append(out, Error{
					Field:   f.Name,
					Label:   f.Label,
					Rule:    name,
					Message: msg,
				})
			}
		}
	}
	return out
}

// check 执行单条规则，返回规则名与错误说明；通过时说明为空。
func check(f model.Field, rule, v string) (string, string) {
	parts := strings.Split(rule, ":")
	switch parts[0] {
	case "required":
		if v == "" {
			return "required", f.Label + "不能为空"
		}
	case "email":
		if v != "" && (!strings.Contains(v, "@") || !strings.Contains(v, ".")) {
			return "email", f.Label + "格式不正确"
		}
	case "int":
		if v != "" {
			if _, err := strconv.Atoi(v); err != nil {
				return "int", f.Label + "必须是整数"
			}
		}
	case "len":
		if len(parts) != 3 {
			return "len", "规则写法错误"
		}
		lo, _ := strconv.Atoi(parts[1])
		hi, _ := strconv.Atoi(parts[2])
		if n := len([]rune(v)); n != 0 && (n < lo || n > hi) {
			return "len", fmt.Sprintf("%s长度需在 %d 到 %d 之间", f.Label, lo, hi)
		}
	case "oneof":
		if len(parts) != 2 {
			return "oneof", "规则写法错误"
		}
		ok := false
		for _, cand := range strings.Split(parts[1], "|") {
			if v == cand {
				ok = true
			}
		}
		if !ok {
			return "oneof", f.Label + "取值不在允许范围"
		}
	default:
		return parts[0], "未知规则 " + parts[0]
	}
	return parts[0], ""
}
