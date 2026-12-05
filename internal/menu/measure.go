package menu

import "fmt"

// SweepRow 是“兄弟数 → 权重区间”压力实验的一行实测结果。
type SweepRow struct {
	// Siblings 是该层兄弟节点数（= 前缀长度）。
	Siblings int
	// Status 是区间状态。
	Status Status
	Lo     float64
	Hi     float64
	Width  float64
	// Ratio 是可用宽度占比 Width / 定义域宽度。
	Ratio float64
}

// sweepParent 是压力实验中共享父节点的锚点坐标：
// 结构分 0.5（4 段制中的 2 段）、业务权重 0.5（中等优先级）。
var sweepParent = Tuple{Struct: 0.5, Weight: 0.5}

// sweepLadder 是固定的“张力梯”兄弟序列。每个兄弟与父节点构成一条
// 父子偏序不等式；取其前缀 n 即得到“该层有 n 个兄弟”的区间。
//
// 序列按真实菜单中常见的张力构造：先是结构/权重弱冲突的孩子（给出
// 宽松上界），随后高权重浅路径孩子逐次收紧上界，最后出现深结构低权重
// 孩子给出下界，上下界在第 5 个兄弟处汇合为点，第 6 个直接矛盾。
// 数值经求解器实算，对应可用宽度占比 100% → 60% → 40% → 20% → 0 → 冲突。
var sweepLadder = []Tuple{
	{Struct: 0.75, Weight: 0.50},      // n=1：界 U=1.00（定义域边缘，不收紧）
	{Struct: 1.00, Weight: 5.0 / 6.0}, // n=2：U=0.60
	{Struct: 0.75, Weight: 0.875},     // n=3：U=0.40
	{Struct: 0.60, Weight: 0.90},      // n=4：U=0.20
	{Struct: 0.40, Weight: 0.10},      // n=5：L=0.20 与 U=0.20 汇合，退化为点
	{Struct: 0.30, Weight: 0.05},      // n=6：L≈0.308 > U=0.20，矛盾
}

// Sweep 运行兄弟数压力实验，返回 n=1..len(sweepLadder) 的区间实测行。
// 同一个求解器 SolveInterval 生产路径也在用，因此表中数字就是算法实算结果。
func Sweep() []SweepRow {
	tuples := map[string]Tuple{"P": sweepParent}
	rows := make([]SweepRow, 0, len(sweepLadder))
	for n, c := range sweepLadder {
		id := fmt.Sprintf("c%d", n)
		tuples[id] = c
		cs := make([]Constraint, 0, n+1)
		for i := 0; i <= n; i++ {
			cs = append(cs, Constraint{Before: "P", After: fmt.Sprintf("c%d", i)})
		}
		iv := SolveInterval(tuples, cs, 0, 1)
		rows = append(rows, SweepRow{
			Siblings: n + 1, Status: iv.Status,
			Lo: iv.Lo, Hi: iv.Hi, Width: iv.Width, Ratio: iv.Ratio,
		})
	}
	return rows
}

// SweepLadder 暴露张力梯夹具，便于测试与文档引用。
func SweepLadder() []Tuple { return append([]Tuple(nil), sweepLadder...) }
