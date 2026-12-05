package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"goweb/internal/menu"
	"goweb/internal/route"
)

// runMenuDemo 演示“段数排序的问题 → 偏序约束 + 权重区间求解 → 分层排序
// 与人工定序阈值”的完整实测过程。运行：go run ./cmd/goweb menu [-json]
func runMenuDemo() {
	fs := flag.NewFlagSet("menu", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "以 JSON 输出全部实测数据")
	if err := fs.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}

	nodes := menu.DemoNodes()
	m, err := menu.New(nodes)
	if err != nil {
		fmt.Println("menu build error:", err)
		os.Exit(1)
	}
	r := route.New()
	pathLabel := make(map[string]string, len(nodes))
	for _, n := range nodes {
		if _, err := r.Add(n.Path); err != nil {
			fmt.Println("register route error:", err)
			os.Exit(1)
		}
		pathLabel[n.Path] = n.Label
	}
	old := r.Rank()

	if *asJSON {
		printMenuJSON(m, old, pathLabel)
		return
	}
	printMenuHuman(m, old, pathLabel)
}

func printMenuHuman(m *menu.Menu, old []string, pathLabel map[string]string) {
	fmt.Println("==============================================================")
	fmt.Println(" 菜单排序实测：路径段数单维排序 vs 偏序约束 + 业务权重区间")
	fmt.Println("==============================================================")

	// 1) 旧实现 route.Rank：只按斜杠段数、同段按路径字母序。
	fmt.Println("\n[1] 旧 route.Rank() —— 仅按路径段数（段少在前，同段字母序）")
	fmt.Println("    位次  段数  路径                      名称")
	oldPos := map[string]int{}
	for i, p := range old {
		oldPos[p] = i
		mark := ""
		if pathLabel[p] == "首页" || pathLabel[p] == "结果设置" {
			mark = "  <- 反馈焦点项"
		}
		fmt.Printf("    #%-4d %-4d  %-24s %s%s\n", i+1, menu.SlashCount(p), p, pathLabel[p], mark)
	}
	fmt.Printf("\n    >> 结果设置(/result-setting) 排在第 %d 位，首页(/home/index) 排在第 %d 位；\n",
		oldPos["/result-setting"]+1, oldPos["/home/index"]+1)
	fmt.Println("       单段短路径天然占优，运营看到的“结果设置在首页前面”由此复现。")

	// 2) 新菜单：偏序 + 权重区间的 DFS 顺序。
	fmt.Println("\n[2] 新排序 —— 父子偏序为硬约束，业务权重为目标，每层在可行区间内取业务端点")
	printTree(m.Tree(), 0)

	fmt.Println("\n    扁平 DFS 序列（与 route.Rank 同形态，可直接替换导航数据源）：")
	for i, id := range m.OrderedIDs() {
		n, _ := m.Node(id)
		fmt.Printf("    #%-2d %-6s %-24s %s\n", i+1, id, n.Path, n.Label)
	}

	// 3) 各兄弟层的权重区间。
	fmt.Println("\n[3] 各层级权重区间（λ 为结构分/业务权重混合系数，定义域 [0,1]）")
	fmt.Printf("    %-10s %-6s %-16s %-10s %-10s %-8s %s\n",
		"层级", "兄弟数", "可行区间[Lo,Hi]", "可用占比", "状态", "采用λ", "层内顺序")
	for _, p := range m.LevelPlans() {
		iv := p.Interval
		orderLabels := make([]string, 0, len(p.Order))
		for _, id := range p.Order {
			n, _ := m.Node(id)
			tag := n.Label
			if n.Manual > 0 {
				tag = fmt.Sprintf("%s(人工#%d)", n.Label, n.Manual)
			}
			orderLabels = append(orderLabels, tag)
		}
		status := string(iv.Status)
		if iv.ManualRequired() {
			status += "→人工"
		}
		fmt.Printf("    %-10s %-6d [%.3f, %.3f]       %-10.0f%% %-10s %-8.3f %s\n",
			p.ParentLabel, p.Size, iv.Lo, iv.Hi, iv.Ratio*100, status, p.Lambda,
			strings.Join(orderLabels, " > "))
	}
	fmt.Println("    说明：根层无父子边约束，区间为整个 [0,1]，λ 取业务端点 1，")
	fmt.Println("          首页(权重1.0) 因此回到第一位；报表中心层区间退化为点")
	fmt.Println("          （可用宽度 0），5 个兄弟全部按 Manual 人工序排列。")

	// 4) 兄弟数压力实验。
	fmt.Println("\n[4] 兄弟数压力实测 —— 同一张力梯上每增加一个兄弟就多一条偏序不等式")
	fmt.Printf("    %-10s %-16s %-10s %s\n", "兄弟数 n", "可行区间", "可用占比", "状态/结论")
	for _, row := range menu.Sweep() {
		conclusion := string(row.Status)
		switch row.Status {
		case menu.StatusPoint:
			conclusion = "point：区间缩成一点，无调权宽度 → 该层只能人工定序"
		case menu.StatusConflict:
			conclusion = "conflict：上下界交叉，任何权重都不满足偏序 → 必须人工定序/改约束"
		}
		fmt.Printf("    n=%-7d [%.3f, %.3f]       %-10.0f%% %s\n",
			row.Siblings, row.Lo, row.Hi, row.Ratio*100, conclusion)
	}
	fmt.Println("\n结论：区间是线性不等式半直线的交，必为一段；兄弟越多约束越多，")
	fmt.Println("      可用宽度占比 100%→60%→40%→20%→0%，归零（或矛盾）的层转人工定序。")
	fmt.Println("      上述数字由 internal/menu 的同一求解器实算，并由 menu_test.go 锁定。")
}

// printTree 按深度缩进打印菜单树。
func printTree(nodes []*menu.TreeNode, depth int) {
	pad := strings.Repeat("  ", depth)
	for _, tn := range nodes {
		fmt.Printf("    %s%-12s %-24s w=%.2f\n", pad+"├─ ", tn.Node.Label, tn.Node.Path, tn.Node.Weight)
		printTree(tn.Children, depth+1)
	}
}

// ---- JSON 实测报告 ----

type jsonRankItem struct {
	Rank     int    `json:"rank"`
	Path     string `json:"path"`
	Label    string `json:"label"`
	Segments int    `json:"segments"`
}

type jsonOrderItem struct {
	Seq    int     `json:"seq"`
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Path   string  `json:"path"`
	Depth  int     `json:"depth"`
	Weight float64 `json:"weight"`
	Manual int     `json:"manual"`
}

type jsonLevel struct {
	ParentID    string   `json:"parent_id"`
	ParentLabel string   `json:"parent_label"`
	Siblings    int      `json:"siblings"`
	Lo          float64  `json:"interval_lo"`
	Hi          float64  `json:"interval_hi"`
	Width       float64  `json:"width"`
	UsableRatio float64  `json:"usable_ratio"`
	Status      string   `json:"status"`
	Lambda      float64  `json:"lambda_used"`
	Manual      bool     `json:"manual_order"`
	Order       []string `json:"order_ids"`
	AutoOrder   []string `json:"auto_order_ids"`
}

type jsonSweepRow struct {
	Siblings    int     `json:"siblings"`
	Lo          float64 `json:"lo"`
	Hi          float64 `json:"hi"`
	Width       float64 `json:"width"`
	UsableRatio float64 `json:"usable_ratio"`
	Status      string  `json:"status"`
}

type jsonReport struct {
	GeneratedAt string          `json:"generated_at"`
	Scenario    string          `json:"scenario"`
	LegacyRank  []jsonRankItem  `json:"legacy_rank_by_segments"`
	NewOrder    []jsonOrderItem `json:"new_dfs_order"`
	Levels      []jsonLevel     `json:"level_intervals"`
	Sweep       []jsonSweepRow  `json:"sibling_count_sweep"`
	Headline    map[string]any  `json:"headline"`
}

func printMenuJSON(m *menu.Menu, old []string, pathLabel map[string]string) {
	rep := jsonReport{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Scenario:    "首页(/home/index, 2 segments, w=1.0) vs 结果设置(/result-setting, 1 segment, w=0.8)",
	}
	for i, p := range old {
		rep.LegacyRank = append(rep.LegacyRank, jsonRankItem{
			Rank: i + 1, Path: p, Label: pathLabel[p], Segments: menu.SlashCount(p),
		})
	}
	depthOf := func(id string) int {
		d := 0
		for {
			n, ok := m.Node(id)
			if !ok || n.Parent == "" {
				return d
			}
			id = n.Parent
			d++
		}
	}
	for i, id := range m.OrderedIDs() {
		n, _ := m.Node(id)
		rep.NewOrder = append(rep.NewOrder, jsonOrderItem{
			Seq: i + 1, ID: id, Label: n.Label, Path: n.Path, Depth: depthOf(id),
			Weight: n.Weight, Manual: n.Manual,
		})
	}
	for _, p := range m.LevelPlans() {
		rep.Levels = append(rep.Levels, jsonLevel{
			ParentID: p.ParentID, ParentLabel: p.ParentLabel, Siblings: p.Size,
			Lo: p.Interval.Lo, Hi: p.Interval.Hi, Width: p.Interval.Width,
			UsableRatio: p.Interval.Ratio, Status: string(p.Interval.Status),
			Lambda: p.Lambda, Manual: p.Manual, Order: p.Order, AutoOrder: p.AutoOrder,
		})
	}
	for _, row := range menu.Sweep() {
		rep.Sweep = append(rep.Sweep, jsonSweepRow{
			Siblings: row.Siblings, Lo: row.Lo, Hi: row.Hi, Width: row.Width,
			UsableRatio: row.Ratio, Status: string(row.Status),
		})
	}
	oldPos := map[string]int{}
	for i, p := range old {
		oldPos[p] = i + 1
	}
	ratios := make([]float64, len(rep.Sweep))
	manualAt := 0
	for i, row := range rep.Sweep {
		ratios[i] = row.UsableRatio
		if manualAt == 0 && row.UsableRatio == 0 {
			manualAt = row.Siblings // 首个可用宽度归零（point/conflict）的兄弟数
		}
	}
	rep.Headline = map[string]any{
		"legacy_result_settings_rank": oldPos["/result-setting"],
		"legacy_home_rank":            oldPos["/home/index"],
		"new_first_item":              rep.NewOrder[0].Label,
		"sweep_ratio_by_siblings":     ratios,
		"manual_threshold_siblings":   manualAt,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		fmt.Println("json encode error:", err)
		os.Exit(1)
	}
}
