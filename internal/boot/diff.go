package boot

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// KeyDiff 是一个状态叶子在两份状态之间的一次水合差异。
type KeyDiff struct {
	Key      string `json:"key"`
	Critical bool   `json:"critical"`
	Server   any    `json:"server"`
	Client   any    `json:"client"`
}

// Diff 比较两份嵌套状态，按点分叶子路径输出全部差异，按键名排序保证可复现。
// 叶子比较用 reflect.DeepEqual，因此 map/slice/标量都能正确判定。
func Diff(server, client map[string]any) []KeyDiff {
	var diffs []KeyDiff
	walkDiff("", server, client, &diffs)
	sort.SliceStable(diffs, func(i, j int) bool { return diffs[i].Key < diffs[j].Key })
	for i := range diffs {
		diffs[i].Critical = IsCritical(diffs[i].Key)
	}
	return diffs
}

func walkDiff(prefix string, s, c any, out *[]KeyDiff) {
	sm, sIsMap := s.(map[string]any)
	cm, cIsMap := c.(map[string]any)
	if sIsMap && cIsMap {
		keys := unionKeys(sm, cm)
		for _, k := range keys {
			path := joinPath(prefix, k)
			sv, sok := sm[k]
			cv, cok := cm[k]
			switch {
			case !sok:
				*out = append(*out, KeyDiff{Key: path, Server: nil, Client: cv})
			case !cok:
				*out = append(*out, KeyDiff{Key: path, Server: sv, Client: nil})
			default:
				walkDiff(path, sv, cv, out)
			}
		}
		return
	}
	if !reflect.DeepEqual(s, c) {
		*out = append(*out, KeyDiff{Key: prefix, Server: s, Client: c})
	}
}

func unionKeys(a, b map[string]any) []string {
	seen := map[string]struct{}{}
	for k := range a {
		seen[k] = struct{}{}
	}
	for k := range b {
		seen[k] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func joinPath(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

// CountByKey 把差异列表聚合成 键 -> 次数。
func CountByKey(diffs []KeyDiff) map[string]int {
	out := map[string]int{}
	for _, d := range diffs {
		out[d.Key]++
	}
	return out
}

// SplitCritical 把差异拆成必下发集合内 / 集合外两组。
func SplitCritical(diffs []KeyDiff) (critical, outside []KeyDiff) {
	for _, d := range diffs {
		if IsCritical(d.Key) {
			critical = append(critical, d)
		} else {
			outside = append(outside, d)
		}
	}
	return critical, outside
}

// CloneState 深拷贝嵌套状态（审计语料构造用，避免各记录共享底层 map）。
// 用类型保持的递归拷贝而不是 JSON 往返，避免 int 变成 float64 产生假差异。
func CloneState(in map[string]any) map[string]any { return copyMap(in) }

func copyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = copyAny(v)
	}
	return out
}

func copyAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return copyMap(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = copyAny(e)
		}
		return out
	default:
		return v
	}
}

// FormatValue 把差异值格式化成报告里可读的短字符串。
func FormatValue(v any) string {
	if v == nil {
		return "<缺失>"
	}
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return strings.TrimSpace(strings.ReplaceAll(fmt.Sprint(v), "\n", " "))
		}
		return string(b)
	}
}
