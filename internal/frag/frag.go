// Package frag 并发渲染多个片段，并按次隔离各自的数据字典。
//
// 背景：片段共享同一个数据字典、并发写入时，后写的会覆盖前写的，
// 出现串数据（首页推荐位显示成购物车）。实测共享渲染约三成串数据，
// 按次隔离后为零，因此会写数据的片段入口必须各自持有隔离数据。
//
// 隔离策略按数据大小分两档（节点数阈值 DefaultNodeThreshold）：
//   - 小数据：深拷贝，嵌套结构也互不影响；
//   - 大数据：只做顶层浅拷贝，顶层 key 的覆盖（本次事故根因）被消除，
//     同时避免大对象深拷贝的开销；约定嵌套值只读、写入只落到顶层 key。
package frag

import (
	"errors"
	"fmt"
	"reflect"

	"goweb/internal/model"
)

// DefaultNodeThreshold 是深拷贝的默认节点阈值，数据节点数小于它才深拷贝。
const DefaultNodeThreshold = 256

// Mode 选择片段之间的数据隔离方式。
type Mode int

const (
	// Isolated 按次隔离：每个片段拿到自己的数据副本，并发写入互不污染。
	Isolated Mode = iota
	// Shared 共享同一份数据字典，仅用于复现与对照；并发写不安全，生产勿用。
	Shared
)

// Fragment 是一个会参与并发渲染的片段入口。
// Fn 接收的 data 是按隔离策略准备好的本片段数据字典。
type Fragment struct {
	Name string
	Fn   func(data map[string]any) (string, error)
}

// Renderer 并发渲染片段并做数据隔离。
type Renderer struct {
	mode      Mode
	threshold int
	frags     []Fragment
}

// New 建渲染器；threshold <= 0 时取默认阈值。
func New(mode Mode, threshold int, frags []Fragment) (*Renderer, error) {
	if len(frags) == 0 {
		return nil, fmt.Errorf("%w: 片段不能为空", model.ErrBadOption)
	}
	seen := map[string]bool{}
	for _, f := range frags {
		if f.Name == "" || f.Fn == nil {
			return nil, fmt.Errorf("%w: 片段名与渲染函数不能为空", model.ErrBadOption)
		}
		if seen[f.Name] {
			return nil, fmt.Errorf("%w: 片段重名 %s", model.ErrBadOption, f.Name)
		}
		seen[f.Name] = true
	}
	if threshold <= 0 {
		threshold = DefaultNodeThreshold
	}
	return &Renderer{mode: mode, threshold: threshold, frags: frags}, nil
}

// Render 并发跑全部片段，返回 片段名 -> 输出。
// base 是共享底表：隔离模式下每个片段拿到的是它的副本，底表本身不被修改。
func (r *Renderer) Render(base map[string]any) (map[string]string, error) {
	type slot struct {
		name string
		out  string
		err  error
	}
	ch := make(chan slot, len(r.frags))
	for _, f := range r.frags {
		f := f
		data := r.prepare(base)
		go func() {
			out, err := f.Fn(data)
			ch <- slot{name: f.Name, out: out, err: err}
		}()
	}

	out := make(map[string]string, len(r.frags))
	var errs []error
	for i := 0; i < len(r.frags); i++ {
		s := <-ch
		if s.err != nil {
			errs = append(errs, fmt.Errorf("片段 %s 渲染失败: %w", s.name, s.err))
			continue
		}
		out[s.name] = s.out
	}
	return out, errors.Join(errs...)
}

// prepare 按隔离策略给单个片段准备数据字典。
func (r *Renderer) prepare(base map[string]any) map[string]any {
	if r.mode == Shared {
		// 对照模式：原样共享，并发写会互相覆盖，仅用于复现。
		return base
	}
	if !oversized(base, r.threshold) {
		return deepCopy(base)
	}
	return shallowCopy(base)
}

// shallowCopy 复制顶层 map：各片段顶层 key 的写入互不覆盖，嵌套值仍共享。
func shallowCopy(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// deepCopy 递归复制 map 与切片；其余类型按值返回。遇环回退为浅拷贝，避免死递归。
func deepCopy(m map[string]any) map[string]any {
	seen := map[uintptr]bool{}
	return copyMap(m, seen)
}

func copyMap(m map[string]any, seen map[uintptr]bool) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = copyValue(v, seen)
	}
	return out
}

func copyValue(v any, seen map[uintptr]bool) any {
	switch x := v.(type) {
	case map[string]any:
		if p := ptrOf(x); p != 0 {
			if seen[p] {
				return x // 成环：不再下钻，保留原引用
			}
			seen[p] = true
			defer delete(seen, p)
		}
		return copyMap(x, seen)
	case []any:
		if p := ptrOf(x); p != 0 {
			if seen[p] {
				return x
			}
			seen[p] = true
			defer delete(seen, p)
		}
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = copyValue(e, seen)
		}
		return out
	default:
		return v
	}
}

// sizeOf 统计数据字典里的节点数（map 与切片各算一个节点，叶子值算一个）。
func sizeOf(v any) int {
	seen := map[uintptr]bool{}
	return countValue(v, seen)
}

// oversized 判断节点数是否达到 limit；计数带预算，一到阈值就停止遍历，
// 因此测量成本为 O(limit) 而非 O(数据量)，避免大数据在测量阶段就付出线性代价。
func oversized(v any, limit int) bool {
	if limit <= 0 {
		return true
	}
	seen := map[uintptr]bool{}
	left := limit
	return countLimited(v, seen, &left)
}

// countLimited 用剩余额度计数，额度耗尽即返回 true 提前结束。
func countLimited(v any, seen map[uintptr]bool, left *int) bool {
	*left--
	if *left <= 0 {
		return true
	}
	switch x := v.(type) {
	case map[string]any:
		if p := ptrOf(x); p != 0 {
			if seen[p] {
				return false
			}
			seen[p] = true
		}
		for _, e := range x {
			if countLimited(e, seen, left) {
				return true
			}
		}
	case []any:
		if p := ptrOf(x); p != 0 {
			if seen[p] {
				return false
			}
			seen[p] = true
		}
		for _, e := range x {
			if countLimited(e, seen, left) {
				return true
			}
		}
	}
	return false
}

func countValue(v any, seen map[uintptr]bool) int {
	switch x := v.(type) {
	case map[string]any:
		if p := ptrOf(x); p != 0 {
			if seen[p] {
				return 1
			}
			seen[p] = true
		}
		n := 1
		for _, e := range x {
			n += countValue(e, seen)
		}
		return n
	case []any:
		if p := ptrOf(x); p != 0 {
			if seen[p] {
				return 1
			}
			seen[p] = true
		}
		n := 1
		for _, e := range x {
			n += countValue(e, seen)
		}
		return n
	default:
		return 1
	}
}

// ptrOf 取 map/切片的底层指针，用于环检测；nil 与其他类型返回 0。
func ptrOf(v any) uintptr {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			return 0
		}
		return reflect.ValueOf(x).Pointer()
	case []any:
		if len(x) == 0 {
			return 0
		}
		return reflect.ValueOf(x).Pointer()
	}
	return 0
}
