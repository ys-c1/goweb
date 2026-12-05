package menu_test

import (
	"errors"
	"math/rand"
	"testing"

	"goweb/internal/menu"
	"goweb/internal/route"
)

// demoMenu 构建反馈中的演示菜单。
func demoMenu(t *testing.T) *menu.Menu {
	t.Helper()
	m, err := menu.New(menu.DemoNodes())
	if err != nil {
		t.Fatalf("演示菜单应合法：%v", err)
	}
	return m
}

// TestLegacyRankReproducesBug 用旧的 route.Rank（仅段数）复现反馈中的问题：
// 单段路径的“结果设置”排在两段路径的“首页”前面。
func TestLegacyRankReproducesBug(t *testing.T) {
	r := route.New()
	pathLabel := map[string]string{}
	for _, n := range menu.DemoNodes() {
		if _, err := r.Add(n.Path); err != nil {
			t.Fatalf("注册路由 %s 失败：%v", n.Path, err)
		}
		pathLabel[n.Path] = n.Label
	}
	ranked := r.Rank()
	pos := map[string]int{}
	for i, p := range ranked {
		pos[p] = i
		t.Logf("旧 Rank #%2d  %-24s %s（段数=%d）", i+1, p, pathLabel[p], menu.SlashCount(p))
	}
	ri, hi := pos["/result-setting"], pos["/home/index"]
	if ri < 0 || hi < 0 {
		t.Fatalf("演示路径缺失：result=%d home=%d", ri, hi)
	}
	if !(ri < hi) {
		t.Fatalf("前置条件失效：旧段数排序应让结果设置(#%d)早于首页(#%d)", ri, hi)
	}
	t.Logf("复现 bug：结果设置位于 #%d，首页位于 #%d", ri+1, hi+1)
}

// TestNewOrderPutsHomeFirst 新排序必须把首页放在第一位，结果设置紧随其后，
// 且整棵树的 DFS 序是父子偏序的线性扩展。
func TestNewOrderPutsHomeFirst(t *testing.T) {
	m := demoMenu(t)
	ids := m.OrderedIDs()
	if len(ids) != len(menu.DemoNodes()) {
		t.Fatalf("输出节点数不对：%d vs %d", len(ids), len(menu.DemoNodes()))
	}
	want := []string{
		"home", "result", "rr",
		"dash", "dr", "dh",
		"report", "rp_ov", "rp_dt", "rp_ex", "rp_sh", "rp_ar",
		"system", "su", "sr", "sm",
	}
	if len(ids) != len(want) {
		t.Fatalf("DFS 序长度异常：%v", ids)
	}
	for i, id := range want {
		if ids[i] != id {
			got := make([]string, len(ids))
			for j, x := range ids {
				n, _ := m.Node(x)
				got[j] = n.Label
			}
			t.Fatalf("第 %d 位应为 %s，实际序列(标签)=%v", i, id, got)
		}
	}
	homePos, resultPos := -1, -1
	for i, id := range ids {
		if id == "home" {
			homePos = i
		}
		if id == "result" {
			resultPos = i
		}
	}
	if homePos != 0 || resultPos <= homePos {
		t.Fatalf("首页应在首位且早于结果设置：home=%d result=%d", homePos, resultPos)
	}
}

// TestPartialOrderHeld 对所有父子边验证父先于子。
func TestPartialOrderHeld(t *testing.T) {
	m := demoMenu(t)
	pos := map[string]int{}
	for i, id := range m.OrderedIDs() {
		pos[id] = i
	}
	for _, c := range m.Constraints() {
		if pos[c.Before] >= pos[c.After] {
			t.Fatalf("偏序被破坏：%s 应在 %s 之前（位置 %d vs %d）",
				c.Before, c.After, pos[c.Before], pos[c.After])
		}
	}
}

// TestLevelIntervalsOnDemo 核对各层解出的区间与采用系数。
func TestLevelIntervalsOnDemo(t *testing.T) {
	m := demoMenu(t)
	plans := map[string]*menu.LevelPlan{}
	for _, p := range m.LevelPlans() {
		plans[p.ParentID] = p
		t.Logf("层=%-6s 兄弟=%d 区间=[%.4f, %.4f] 占比=%.2f%% 状态=%s λ=%.4f 序=%v",
			p.ParentLabel, p.Size, p.Interval.Lo, p.Interval.Hi,
			p.Interval.Ratio*100, p.Interval.Status, p.Lambda, p.Order)
	}

	root := plans[""]
	if root.Interval.Status != menu.StatusAuto || root.Interval.Ratio != 1 || root.Lambda != 1 {
		t.Fatalf("根层应无约束、占比 1、业务端点 λ=1：%+v", root.Interval)
	}
	if got := root.Order; len(got) != 5 || got[0] != "home" || got[1] != "result" {
		t.Fatalf("根层业务权重序不对：%v", got)
	}

	dash := plans["dash"]
	if dash.Interval.Status != menu.StatusAuto ||
		abs(dash.Interval.Hi-5.0/7.0) > 1e-9 || abs(dash.Interval.Ratio-5.0/7.0) > 1e-9 {
		t.Fatalf("数据看板层区间应为 [0,5/7]：%+v", dash.Interval)
	}
	if dash.Order[0] != "dr" || dash.Order[1] != "dh" {
		t.Fatalf("数据看板层应按权重排 实时结果>历史结果：%v", dash.Order)
	}

	sys := plans["system"]
	if abs(sys.Interval.Hi-5.0/9.0) > 1e-9 || sys.Interval.Status != menu.StatusAuto {
		t.Fatalf("系统管理层区间应为 [0,5/9]：%+v", sys.Interval)
	}
	if sys.Order[0] != "su" || sys.Order[1] != "sr" || sys.Order[2] != "sm" {
		t.Fatalf("系统管理层权重序不对：%v", sys.Order)
	}

	report := plans["report"]
	if report.Interval.Status != menu.StatusPoint || report.Interval.Ratio != 0 ||
		!report.Interval.ManualRequired() || !report.Manual {
		t.Fatalf("报表中心层应退化为零宽度点并走人工序：%+v manual=%v", report.Interval, report.Manual)
	}
	wantManual := []string{"rp_ov", "rp_dt", "rp_ex", "rp_sh", "rp_ar"}
	for i, id := range wantManual {
		if report.Order[i] != id {
			t.Fatalf("报表层人工序第 %d 位应为 %s，实为 %v", i, id, report.Order)
		}
	}
}

// TestSweepLaw 锁定“兄弟数增加 → 可用宽度占比 60%→40%→20%→0→矛盾”的实测曲线。
func TestSweepLaw(t *testing.T) {
	rows := menu.Sweep()
	if len(rows) != 6 {
		t.Fatalf("扫描应有 6 行，实为 %d", len(rows))
	}
	want := []struct {
		n      int
		ratio  float64
		status menu.Status
	}{
		{1, 1.0, menu.StatusAuto},
		{2, 0.6, menu.StatusAuto},
		{3, 0.4, menu.StatusAuto},
		{4, 0.2, menu.StatusAuto},
		{5, 0.0, menu.StatusPoint},
		{6, 0.0, menu.StatusConflict},
	}
	for i, w := range want {
		r := rows[i]
		if r.Siblings != w.n || r.Status != w.status || abs(r.Ratio-w.ratio) > 1e-6 {
			t.Fatalf("第 %d 行应为 n=%d ratio=%.2f status=%s，实为 n=%d ratio=%.6f status=%s [%v,%v]",
				i, w.n, w.ratio, w.status, r.Siblings, r.Ratio, r.Status, r.Lo, r.Hi)
		}
		t.Logf("n=%d 区间=[%.4f, %.4f] 可用占比=%.0f%% 状态=%s",
			r.Siblings, r.Lo, r.Hi, r.Ratio*100, r.Status)
	}
	// 定理：每加一个兄弟只增加不等式，宽度单调不增。
	for i := 1; i < len(rows); i++ {
		if rows[i].Width > rows[i-1].Width+1e-12 {
			t.Fatalf("区间宽度不应随兄弟数增加而变宽：n=%d width=%g > n=%d width=%g",
				rows[i].Siblings, rows[i].Width, rows[i-1].Siblings, rows[i-1].Width)
		}
	}
	// 第 5 行上下界汇合于 0.2。
	if abs(rows[4].Lo-0.2) > 1e-9 || abs(rows[4].Hi-0.2) > 1e-9 {
		t.Fatalf("零宽度点应位于 λ=0.2：[%v,%v]", rows[4].Lo, rows[4].Hi)
	}
}

// TestSolveIntervalPrimitives 直接验证半直线交集的几种典型形态。
func TestSolveIntervalPrimitives(t *testing.T) {
	tuples := map[string]menu.Tuple{
		"P":  {Struct: 0.5, Weight: 0.5},
		"C2": {Struct: 1.0, Weight: 5.0 / 6.0}, // U=0.6
		"C4": {Struct: 0.6, Weight: 0.9},       // U=0.2
		"C5": {Struct: 0.4, Weight: 0.1},       // L=0.2
		"C6": {Struct: 0.3, Weight: 0.05},      // L≈0.3077
		"X":  {Struct: 1.0, Weight: 0},
		"Y":  {Struct: 0.0, Weight: 1}, // 与 X 的 c1=0 且矛盾
	}

	iv := menu.SolveInterval(tuples, nil, 0, 1)
	if iv.Status != menu.StatusAuto || iv.Lo != 0 || iv.Hi != 1 || iv.Ratio != 1 {
		t.Fatalf("空约束应为完整区间：%+v", iv)
	}

	iv = menu.SolveInterval(tuples, []menu.Constraint{{Before: "P", After: "C2"}}, 0, 1)
	if iv.Status != menu.StatusAuto || abs(iv.Hi-0.6) > 1e-9 {
		t.Fatalf("单上界约束应得 [0,0.6]：%+v", iv)
	}

	iv = menu.SolveInterval(tuples, []menu.Constraint{
		{Before: "P", After: "C4"},
		{Before: "P", After: "C5"},
	}, 0, 1)
	if iv.Status != menu.StatusPoint || abs(iv.Lo-0.2) > 1e-9 || abs(iv.Hi-0.2) > 1e-9 {
		t.Fatalf("上下界汇合应为点 0.2：%+v", iv)
	}

	iv = menu.SolveInterval(tuples, []menu.Constraint{
		{Before: "P", After: "C4"},
		{Before: "P", After: "C5"},
		{Before: "P", After: "C6"},
	}, 0, 1)
	if iv.Status != menu.StatusConflict {
		t.Fatalf("下界越过上端应矛盾：%+v", iv)
	}

	iv = menu.SolveInterval(tuples, []menu.Constraint{{Before: "X", After: "Y"}}, 0, 1)
	if iv.Status != menu.StatusConflict {
		t.Fatalf("c1=0 且 c0>0 应矛盾：%+v", iv)
	}
}

// TestRandomIntervalProperty 随机约束下验证：区间是连续的、前缀交集宽度
// 单调不增，且区间中点满足全部不等式。
func TestRandomIntervalProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261206))
	ids := []string{"a", "b", "c", "d", "e", "f"}
	for iter := 0; iter < 300; iter++ {
		tuples := map[string]menu.Tuple{}
		for _, id := range ids {
			tuples[id] = menu.Tuple{Struct: rng.Float64(), Weight: rng.Float64()}
		}
		var cs []menu.Constraint
		for k := 0; k < rng.Intn(12)+1; k++ {
			cs = append(cs, menu.Constraint{
				Before: ids[rng.Intn(len(ids))],
				After:  ids[rng.Intn(len(ids))],
			})
		}
		var prevWidth float64 = 1
		for n := 1; n <= len(cs); n++ {
			iv := menu.SolveInterval(tuples, cs[:n], 0, 1)
			if iv.Status == menu.StatusConflict {
				continue
			}
			if iv.Width > prevWidth+1e-9 {
				t.Fatalf("iter=%d 前缀 %d 宽度反弹：%g > %g", iter, n, iv.Width, prevWidth)
			}
			prevWidth = iv.Width
			lam := (iv.Lo + iv.Hi) / 2
			for _, c := range cs[:n] {
				qa := menu.Score(tuples[c.Before], lam)
				qb := menu.Score(tuples[c.After], lam)
				if qa > qb+1e-9 {
					t.Fatalf("iter=%d λ=%.6f 下约束 %s≺%s 不成立：Q=%g > %g，区间=%+v",
						iter, lam, c.Before, c.After, qa, qb, iv)
				}
			}
		}
	}
}

// TestManualOverridePartial 层内只有部分节点设人工序时，人工节点按位次
// 排在自动节点之前，自动节点仍按权重键。
func TestManualOverridePartial(t *testing.T) {
	m, err := menu.New([]menu.Node{
		{ID: "p", Label: "父", Path: "/p", Parent: "", Weight: 0.5},
		{ID: "a", Label: "高权重孩子", Path: "/p/a", Parent: "p", Weight: 1.0},
		{ID: "b", Label: "低权重孩子", Path: "/p/b", Parent: "p", Weight: 0.2},
		{ID: "c", Label: "人工置顶", Path: "/p/c", Parent: "p", Weight: 0.5, Manual: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	plan := m.PlanLevel("p")
	if len(plan.Order) != 3 || plan.Order[0] != "c" {
		t.Fatalf("人工节点应排最前：%v", plan.Order)
	}
	if plan.Order[1] != "a" || plan.Order[2] != "b" {
		t.Fatalf("其余节点应按权重键 a>b：%v（auto=%v λ=%.3f）", plan.Order, plan.AutoOrder, plan.Lambda)
	}
}

// TestValidation 各类非法菜单都应返回包装了 ErrInvalidMenu 的错误。
func TestValidation(t *testing.T) {
	bad := [][]menu.Node{
		{{ID: "", Path: "/a"}},
		{{ID: "a", Path: "/a"}, {ID: "a", Path: "/b"}},
		{{ID: "a", Path: "no-slash"}},
		{{ID: "a", Path: "/a", Weight: 1.5}},
		{{ID: "a", Path: "/a", Parent: "missing"}},
		{{ID: "a", Path: "/a", Parent: "b"}, {ID: "b", Path: "/b", Parent: "a"}},
		{{ID: "a", Path: "/a", Manual: -1}},
	}
	for i, nodes := range bad {
		_, err := menu.New(nodes)
		if !errors.Is(err, menu.ErrInvalidMenu) {
			t.Fatalf("用例 %d 应返回 ErrInvalidMenu，实为 %v", i, err)
		}
	}
}

// TestTreeShape 嵌套树的层级与人工序一致。
func TestTreeShape(t *testing.T) {
	m := demoMenu(t)
	tree := m.Tree()
	if len(tree) != 5 {
		t.Fatalf("根层应有 5 个节点，实为 %d", len(tree))
	}
	if tree[0].Node.ID != "home" {
		t.Fatalf("树的第一个根应为首页：%s", tree[0].Node.ID)
	}
	var report *menu.TreeNode
	for _, r := range tree {
		if r.Node.ID == "report" {
			report = r
		}
	}
	if report == nil || len(report.Children) != 5 {
		t.Fatalf("报表中心应有 5 个孩子：%+v", report)
	}
	got := []string{}
	for _, c := range report.Children {
		got = append(got, c.Node.ID)
	}
	want := []string{"rp_ov", "rp_dt", "rp_ex", "rp_sh", "rp_ar"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("报表子树人工序不对：%v", got)
		}
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
