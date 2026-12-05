package frag

import (
	"fmt"
	"testing"
)

// makeNested 造宽度固定、深度可控的嵌套字典，节点数随深度指数增长；
// 顶层 key 数固定，因此浅拷贝成本基本恒定，深拷贝随节点数线性增长。
func makeNested(depth, width int) map[string]any {
	var build func(d int) any
	build = func(d int) any {
		m := make(map[string]any, width)
		for i := 0; i < width; i++ {
			k := fmt.Sprintf("k%d", i)
			if d == 0 {
				m[k] = i
			} else {
				m[k] = build(d - 1)
			}
		}
		return m
	}
	return build(depth).(map[string]any)
}

// BenchmarkPrepare 对比深拷贝与浅拷贝在不同节点规模下的单次准备开销。
// 浅拷贝只复制固定数量的顶层 key，成本恒定；深拷贝遍历全部节点，规模越大越贵——这就是按大小设阈值的依据。
func BenchmarkPrepare(b *testing.B) {
	cases := []struct {
		depth, width int
	}{
		{2, 4}, // 小规模
		{4, 4}, // 中规模
		{6, 4}, // 大规模
	}
	oneFrag := []Fragment{{Name: "f", Fn: func(map[string]any) (string, error) { return "", nil }}}
	for _, c := range cases {
		base := makeNested(c.depth, c.width)
		nodes := sizeOf(base)
		b.Run(fmt.Sprintf("deep/nodes=%d", nodes), func(b *testing.B) {
			r, _ := New(Isolated, nodes*10, oneFrag) // 阈值远大于节点数，强制深拷贝
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = r.prepare(base)
			}
		})
		b.Run(fmt.Sprintf("shallow/nodes=%d", nodes), func(b *testing.B) {
			r, _ := New(Isolated, 1, oneFrag) // 阈值极小，强制浅拷贝
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = r.prepare(base)
			}
		})
	}
}
