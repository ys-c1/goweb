package route

import (
	"fmt"
	"net/url"
	"strings"

	"goweb/internal/model"
)

// EncodeSegment 对【单个路径段】做百分号编码。
//
// 路径参数的值可能含有路径分隔符 '/'（例如订单号 SO/2026/0001）。
// 必须在“段”这一粒度上编码：值里的 '/' 会被编码成 %2F，而路由模式里
// 承担结构分隔作用的 '/' 保持原样。
//
// 不能对整条拼好的路径做整串转义/替换：那会把结构斜杠一起编码；
// 也不能在解析端先对整条路径做 Unescape 再按 '/' 切分——
// 那样 %2F 会被还原成字面 '/'，重新被切成两段，编码等于白做。
// 正确顺序是：先按 '/' 切段，再对每个参数段单独解码（见 match）。
func EncodeSegment(segment string) string {
	return url.PathEscape(segment)
}

// DecodeSegment 解码【单个路径段】，必须在按 '/' 切分之后调用。
func DecodeSegment(segment string) (string, error) {
	return url.PathUnescape(segment)
}

// SplitSegments 按路径分隔符切段，忽略首尾斜杠造成的空段。
// 路由模式与线上路径共用同一套切段规则。
func SplitSegments(p string) []string {
	return strings.Split(strings.Trim(p, "/"), "/")
}

// ParamKeys 按出现顺序返回模式中声明的参数键（:name），去重。
func ParamKeys(pattern string) []string {
	seen := map[string]bool{}
	var keys []string
	for _, seg := range SplitSegments(pattern) {
		if key, ok := strings.CutPrefix(seg, ":"); ok && key != "" && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	return keys
}

// BuildPath 按路由模式与参数值构造可直接发往线上的路径。
//
// 模式中的静态段原样保留；每个 :name 参数段用对应值【逐段编码】后填入。
// 例如模式 /orders/:orderId、值 SO/2026/0001 得到
// /orders/SO%2F2026%2F0001 —— 结构斜杠仍是两个段边界，
// 值内部的两个斜杠被编码，不再参与切段。
func BuildPath(pattern string, params map[string]string) (string, error) {
	segs := SplitSegments(pattern)
	if len(segs) == 0 {
		return "", fmt.Errorf("%w: 路由模式为空", model.ErrBadOption)
	}
	built := make([]string, 0, len(segs))
	for _, seg := range segs {
		key, isParam := strings.CutPrefix(seg, ":")
		if !isParam {
			// 静态段来自可信的路由声明，不做编码。
			built = append(built, seg)
			continue
		}
		if key == "" {
			return "", fmt.Errorf("%w: 非法参数段 %q", model.ErrBadOption, seg)
		}
		v, ok := params[key]
		if !ok {
			return "", fmt.Errorf("%w: 构造路径缺少参数 :%s", model.ErrBadOption, key)
		}
		built = append(built, EncodeSegment(v))
	}
	return "/" + strings.Join(built, "/"), nil
}
