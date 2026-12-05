// Package menu 把导航菜单建模为树，用“父子偏序约束 + 业务权重目标”求解
// 各兄弟层的可行权重区间，并在区间内完成排序。
//
// 背景：internal/route 的 Rank 只按路径段数排序（段数少在前，同段按字母序），
// 短路径天然占优，于是单段路径的“结果设置”会排到多段路径的“首页”前面，
// 运营观感别扭。若直接给排序键叠加业务权重，高权重子项又可能越过父项，
// 破坏菜单的父子次序，点击后返回层级错乱。
//
// 建模：
//
//   - 菜单是一棵树，父子边是硬偏序：父节点必须出现在子节点之前；
//
//   - 每个节点带业务权重 w∈[0,1]（目标，越大越希望靠前）；
//
//   - 排序键关于混合系数 λ∈[0,1] 线性：
//
//     Q(n;λ) = (1-λ)·s(n) - λ·w(n),  s(n) = 路径斜杠段数 / 全菜单最大段数
//
//     λ=0 退化为旧的段数排序（与 route.Rank 的主键一致），λ=1 为纯业务权重排序；
//
//   - 每条偏序约束 a≺b 要求 Q(a;λ) ≤ Q(b;λ)，即 c0+c1·λ ≤ 0，是 λ 上的一个
//     半直线不等式。所有约束与定义域 [0,1] 的交集是一个区间 [Lo,Hi]（可能
//     为空或退化为点）——这就是“满足偏序的权重区间是一段而不是一个点”；
//
//   - 每个兄弟层（同一父节点的孩子们）解一个区间。新增兄弟只会增加不等式，
//     区间宽度单调不增；宽度为 0（退化为点或约束矛盾）时该层没有自动调权
//     空间，只能用 Node.Manual 人工定序。
package menu

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// ErrInvalidMenu 表示菜单定义不合法（ID 重复、父节点缺失、成环、权重越界等）。
var ErrInvalidMenu = errors.New("菜单定义非法")

// Status 是一层权重区间的求解状态。
type Status string

const (
	// StatusAuto 区间有正宽度，层内可以在区间内自动调权。
	StatusAuto Status = "auto"
	// StatusPoint 区间退化为一个点，权重系数被唯一钉死，没有可调宽度。
	StatusPoint Status = "point"
	// StatusConflict 约束互相矛盾，不存在满足偏序的权重系数。
	StatusConflict Status = "conflict"
)

// Interval 是混合系数 λ 的可行区间。定义域为 [DomainLo, DomainHi]（默认 [0,1]）。
type Interval struct {
	Lo     float64 // 下界（含）
	Hi     float64 // 上界（含）
	Width  float64 // Hi-Lo（已截断到非负）
	Ratio  float64 // Width / (DomainHi-DomainLo)，即可用宽度占比
	Status Status  // auto / point / conflict
}

// ManualRequired 报告该层是否已无自动调权空间，需要人工定序。
func (iv Interval) ManualRequired() bool { return iv.Status != StatusAuto }

// Node 是菜单树中的一个菜单项。
type Node struct {
	// ID 是节点唯一标识；Parent 用它引用父节点，根层节点 Parent 为空串。
	ID string
	// Label 是展示名，如“首页”“结果设置”。
	Label string
	// Path 是路由路径；其斜杠段数就是旧排序维度，需以 "/" 开头。
	Path string
	// Parent 是父节点 ID；空串表示顶层。
	Parent string
	// Weight 是业务权重目标，取值 [0,1]，越大越希望靠前；0 为最低优先级。
	Weight float64
	// Manual 是同层人工定序位次（从 1 开始）；>0 时该节点在同层优先按
	// 人工位次排列，未设人工序的节点排在其后并按权重键排序。
	Manual int

	seq int // 注册顺序，由 New 填充，仅用于稳定兜底
}

// Tuple 是节点在排序键两个维度上的归一化坐标。
type Tuple struct {
	Struct float64 // 结构分 s：路径段数归一化到 [0,1]
	Weight float64 // 业务权重 w：[0,1]
}

// Constraint 是一条偏序约束：Before 必须在 After 之前（权重键意义下）。
type Constraint struct {
	Before string
	After  string
}

// LevelPlan 是一个兄弟层（同一父节点的全部孩子）的求解与排序结果。
type LevelPlan struct {
	// ParentID 是该层父节点 ID；空串表示根层（顶层菜单，无父子边约束）。
	ParentID string
	// ParentLabel 是父节点展示名，根层为“根层”。
	ParentLabel string
	// Size 是兄弟节点数。
	Size int
	// Interval 是该层偏序约束解出的权重区间。
	Interval Interval
	// Lambda 是该层实际采用的混合系数：Auto 取业务优先端点 Hi（在偏序
	// 允许范围内把业务权重影响放到最大）；Point 取唯一值；Conflict 取
	// 0.5 作为自动兜底键（此时层内实际走人工序）。
	Lambda float64
	// Order 是该层最终排序后的节点 ID（人工序优先，否则权重键序）。
	Order []string
	// AutoOrder 是忽略人工序、纯按 Lambda 权重键得到的 ID 序，供对照。
	AutoOrder []string
	// Manual 表示该层是否配置了人工定序节点。
	Manual bool
}

// Menu 是经过校验的菜单树。
type Menu struct {
	nodes map[string]Node
	ids   []string // 注册顺序的节点 ID
	dmax  int      // 全菜单最大斜杠段数
}

// New 校验并构建菜单。
func New(nodes []Node) (*Menu, error) {
	m := &Menu{nodes: make(map[string]Node, len(nodes))}
	for i, n := range nodes {
		n.ID = strings.TrimSpace(n.ID)
		n.Label = strings.TrimSpace(n.Label)
		n.Path = strings.TrimSpace(n.Path)
		n.Parent = strings.TrimSpace(n.Parent)
		if n.ID == "" {
			return nil, fmt.Errorf("%w: 第 %d 个节点缺少 ID", ErrInvalidMenu, i)
		}
		if _, dup := m.nodes[n.ID]; dup {
			return nil, fmt.Errorf("%w: 节点 ID 重复 %q", ErrInvalidMenu, n.ID)
		}
		if n.Path == "" || !strings.HasPrefix(n.Path, "/") {
			return nil, fmt.Errorf("%w: 节点 %q 的路径需以 / 开头", ErrInvalidMenu, n.ID)
		}
		if n.Weight < 0 || n.Weight > 1 {
			return nil, fmt.Errorf("%w: 节点 %q 的 Weight=%v 超出 [0,1]", ErrInvalidMenu, n.ID, n.Weight)
		}
		if n.Manual < 0 {
			return nil, fmt.Errorf("%w: 节点 %q 的 Manual 不能为负", ErrInvalidMenu, n.ID)
		}
		if n.Label == "" {
			n.Label = n.ID
		}
		n.seq = i
		m.nodes[n.ID] = n
		m.ids = append(m.ids, n.ID)
		if c := strings.Count(n.Path, "/"); c > m.dmax {
			m.dmax = c
		}
	}
	for _, id := range m.ids {
		n := m.nodes[id]
		if n.Parent != "" {
			if _, ok := m.nodes[n.Parent]; !ok {
				return nil, fmt.Errorf("%w: 节点 %q 的父节点 %q 不存在", ErrInvalidMenu, id, n.Parent)
			}
		}
	}
	// 环检测：沿 Parent 链走，记录当前链上的节点。
	for _, id := range m.ids {
		seen := map[string]bool{}
		cur := id
		for cur != "" {
			if seen[cur] {
				return nil, fmt.Errorf("%w: 父子关系在 %q 附近成环", ErrInvalidMenu, cur)
			}
			seen[cur] = true
			cur = m.nodes[cur].Parent
		}
	}
	return m, nil
}

// Node 按 ID 取节点。
func (m *Menu) Node(id string) (Node, bool) { n, ok := m.nodes[id]; return n, ok }

// IDs 返回注册顺序的全部节点 ID。
func (m *Menu) IDs() []string { return append([]string(nil), m.ids...) }

// Children 返回某父节点的直接孩子，按注册顺序；parentID 为空返回顶层节点。
func (m *Menu) Children(parentID string) []Node {
	var out []Node
	for _, id := range m.ids {
		if m.nodes[id].Parent == parentID {
			out = append(out, m.nodes[id])
		}
	}
	return out
}

// SlashCount 返回路径的斜杠段数，与 route.Rank 使用的维度一致。
func SlashCount(path string) int { return strings.Count(path, "/") }

// Structural 把路径段数归一化到 [0,1]（段数越多结构分越大，旧排序越靠后）。
func (m *Menu) Structural(n Node) float64 {
	if m.dmax <= 0 {
		return 0
	}
	return float64(SlashCount(n.Path)) / float64(m.dmax)
}

// Score 是排序键 Q(n;λ)：越小越靠前。λ=0 为纯段数结构序，λ=1 为纯业务权重序。
func Score(t Tuple, lambda float64) float64 {
	return (1-lambda)*t.Struct - lambda*t.Weight
}

// TupleOf 取节点的归一化坐标。
func (m *Menu) TupleOf(n Node) Tuple {
	return Tuple{Struct: m.Structural(n), Weight: n.Weight}
}

// Constraints 返回菜单树的全部父子偏序约束（父 ≺ 子）。
func (m *Menu) Constraints() []Constraint {
	var cs []Constraint
	for _, id := range m.ids {
		if p := m.nodes[id].Parent; p != "" {
			cs = append(cs, Constraint{Before: p, After: id})
		}
	}
	return cs
}

const eps = 1e-12

// SolveInterval 求满足全部约束的 λ 区间。
//
// 对约束 a≺b，令 Q_a(λ)=A_a+B_a·λ（本包 Score 即此形式），要求
// Q_a ≤ Q_b，即 c0+c1·λ ≤ 0，其中 c0=A_a-A_b、c1=B_a-B_b。
// c1>0 给出上界 λ≤-c0/c1；c1<0 给出下界 λ≥-c0/c1；c1≈0 时要么恒成立
// 要么矛盾。所有半直线与定义域取交，结果必为一个区间。
func SolveInterval(tuples map[string]Tuple, cs []Constraint, domLo, domHi float64) Interval {
	lo, hi := domLo, domHi
	for _, c := range cs {
		ta, oka := tuples[c.Before]
		tb, okb := tuples[c.After]
		if !oka || !okb {
			return Interval{Status: StatusConflict, Lo: lo, Hi: hi}
		}
		// Q(t;λ) = (1-λ)·Struct - λ·Weight = Struct + λ·(-Struct-Weight)
		c0 := ta.Struct - tb.Struct
		c1 := (-ta.Struct - ta.Weight) - (-tb.Struct - tb.Weight)
		if math.Abs(c1) <= eps {
			if c0 > eps {
				return Interval{Status: StatusConflict, Lo: lo, Hi: hi}
			}
			continue
		}
		bound := -c0 / c1
		if c1 > 0 {
			if bound < hi {
				hi = bound
			}
		} else {
			if bound > lo {
				lo = bound
			}
		}
	}
	// 消除 -0 并收敛到定义域。
	if math.Abs(lo) < eps {
		lo = 0
	}
	if math.Abs(hi) < eps {
		hi = 0
	}
	lo = math.Max(domLo, lo)
	hi = math.Min(domHi, hi)
	if lo > hi+1e-9 {
		return Interval{Lo: lo, Hi: hi, Status: StatusConflict}
	}
	if hi < lo {
		hi = lo
	}
	width := math.Max(0, hi-lo)
	domWidth := domHi - domLo
	ratio := 0.0
	if domWidth > 0 {
		ratio = width / domWidth
	}
	st := StatusAuto
	if width <= eps {
		st = StatusPoint
	}
	return Interval{Lo: lo, Hi: hi, Width: width, Ratio: ratio, Status: st}
}

// lambdaFor 选择该层采用的混合系数（见 LevelPlan.Lambda 注释）。
func lambdaFor(iv Interval) float64 {
	switch iv.Status {
	case StatusPoint:
		return iv.Lo
	case StatusConflict:
		return 0.5
	default:
		return iv.Hi
	}
}

// orderChildren 计算层内排序：有人工位次的节点优先按 Manual 升序，
// 其余按权重键（再按路径字母序，与 route.Rank 的兜底一致）。
func orderChildren(kids []Node, lambda float64, scoreOf func(Node) float64) []string {
	out := append([]Node(nil), kids...)
	sort.SliceStable(out, func(i, j int) bool {
		mi, mj := out[i].Manual > 0, out[j].Manual > 0
		if mi != mj {
			return mi // 人工序节点排在自动节点之前
		}
		if mi && mj {
			return out[i].Manual < out[j].Manual
		}
		qi, qj := scoreOf(out[i]), scoreOf(out[j])
		if qi != qj {
			return qi < qj
		}
		return out[i].Path < out[j].Path
	})
	ids := make([]string, len(out))
	for i, n := range out {
		ids[i] = n.ID
	}
	return ids
}

// PlanLevel 解出一个兄弟层的权重区间并给出层内顺序。parentID 为空表示根层。
func (m *Menu) PlanLevel(parentID string) *LevelPlan {
	kids := m.Children(parentID)
	label := "根层"
	if p, ok := m.nodes[parentID]; ok {
		label = p.Label
	}
	tuples := make(map[string]Tuple, len(m.nodes))
	for id, n := range m.nodes {
		tuples[id] = m.TupleOf(n)
	}
	var cs []Constraint
	if parentID != "" {
		for _, k := range kids {
			cs = append(cs, Constraint{Before: parentID, After: k.ID})
		}
	}
	iv := SolveInterval(tuples, cs, 0, 1)
	lam := lambdaFor(iv)
	scoreOf := func(n Node) float64 { return Score(m.TupleOf(n), lam) }

	auto := append([]Node(nil), kids...)
	sort.SliceStable(auto, func(i, j int) bool {
		qi, qj := scoreOf(auto[i]), scoreOf(auto[j])
		if qi != qj {
			return qi < qj
		}
		return auto[i].Path < auto[j].Path
	})
	autoIDs := make([]string, len(auto))
	manual := false
	for i, n := range auto {
		autoIDs[i] = n.ID
		if n.Manual > 0 {
			manual = true
		}
	}
	return &LevelPlan{
		ParentID:    parentID,
		ParentLabel: label,
		Size:        len(kids),
		Interval:    iv,
		Lambda:      lam,
		Order:       orderChildren(kids, lam, scoreOf),
		AutoOrder:   autoIDs,
		Manual:      manual,
	}
}

// LevelPlans 返回全部兄弟层的计划：根层在前，其余按父节点注册顺序。
func (m *Menu) LevelPlans() []*LevelPlan {
	seen := map[string]bool{"": true}
	parentIDs := []string{""}
	for _, id := range m.ids {
		p := m.nodes[id].Parent
		if p != "" && !seen[p] {
			seen[p] = true
			parentIDs = append(parentIDs, p)
		}
	}
	// 上面按“孩子注册顺序”收集父 ID；再按父节点自身注册顺序稳定排序非根层。
	roots := parentIDs[:1]
	rest := parentIDs[1:]
	sort.SliceStable(rest, func(i, j int) bool {
		return m.nodes[rest[i]].seq < m.nodes[rest[j]].seq
	})
	parentIDs = append(roots, rest...)
	plans := make([]*LevelPlan, 0, len(parentIDs))
	for _, pid := range parentIDs {
		if len(m.Children(pid)) == 0 && pid != "" {
			continue // 叶子父节点没有兄弟层
		}
		plans = append(plans, m.PlanLevel(pid))
	}
	return plans
}

// OrderedIDs 返回菜单的深度优先前序 ID 序列：每层按 PlanLevel 的顺序，
// 父节点一定先于其所有后代——即树偏序的一个线性扩展。
func (m *Menu) OrderedIDs() []string {
	var out []string
	var walk func(parentID string)
	walk = func(parentID string) {
		for _, id := range m.PlanLevel(parentID).Order {
			out = append(out, id)
			walk(id)
		}
	}
	walk("")
	return out
}

// OrderedPaths 与 OrderedIDs 对应，返回路径序列，形态与 route.Rank 一致，
// 可作为段数排序的替代。
func (m *Menu) OrderedPaths() []string {
	ids := m.OrderedIDs()
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = m.nodes[id].Path
	}
	return out
}

// TreeNode 是渲染用的嵌套菜单节点。
type TreeNode struct {
	Node     Node
	Children []*TreeNode
}

// Tree 返回按新顺序排好的嵌套菜单树。
func (m *Menu) Tree() []*TreeNode {
	var build func(parentID string) []*TreeNode
	build = func(parentID string) []*TreeNode {
		plan := m.PlanLevel(parentID)
		out := make([]*TreeNode, 0, len(plan.Order))
		for _, id := range plan.Order {
			n := m.nodes[id]
			out = append(out, &TreeNode{Node: n, Children: build(id)})
		}
		return out
	}
	return build("")
}
