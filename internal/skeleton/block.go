package skeleton

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"goweb/internal/model"
)

// 首屏区块优先级分层。数值越大越先渲染、越先保证有内容；
// 同层按声明顺序稳定排序。优先级对应“区块对首屏感知的重要性”，
// 而不是数据返回的先后——慢的低优先级区块只拿骨架，不能拖住高优先级区块。
const (
	PriorityChrome    = 100 // 顶部导航/全局框架：最先画
	PriorityHero      = 90  // 首屏主视觉/核心标题
	PriorityCore      = 80  // 核心数据/主列表
	PrioritySecondary = 70  // 次级列表/明细
	PriorityRecommend = 40  // 推荐位/运营位
	PriorityFooter    = 10  // 页脚：最后
)

// Block 是首屏信息架构里的一个区块，同时是一个插槽/片段单元。
type Block struct {
	// Name 是区块稳定标识（插槽名/片段端点键），如 "feed"。
	Name string
	// Label 是中文名，用于骨架 aria 标签、空状态与报告。
	Label string
	// Priority 渲染优先级，越大越靠前。
	Priority int
	// Geom 是真实/骨架尺寸契约，CheckGeom 据此核对二次跳动风险。
	Geom Geom
	// Skeleton 是该区块的骨架片段 HTML（由 home.go 等按 Geom 手工/生成）。
	// 为空时 RenderDocument 用 Geom.Bars 走通用草图渲染。
	Skeleton string
	// Content 是该区块的真实内容 HTML（演示/SSR 直出用）。
	Content string
	// Empty 非空时表示该区块的空状态规格（源数据为空时由上层渲染 EmptyStateHTML）。
	Empty *EmptySpec
	// DemoDelayMS 是演示源模拟的下游到达时间（毫秒），仅 cmd/skelweb 与仿真使用。
	DemoDelayMS int
}

// Spec 是一套首屏区块声明，创建后只读。声明顺序保留在 Declared 中，
// Ordered 给出按优先级排好的渲染顺序。
type Spec struct {
	blocks []Block
	byName map[string]Block
}

// NewSpec 建立区块声明集合，校验名称/标签非空、名称不重复、尺寸盒为正。
func NewSpec(blocks ...Block) (*Spec, error) {
	s := &Spec{byName: make(map[string]Block, len(blocks))}
	for i, b := range blocks {
		if strings.TrimSpace(b.Name) == "" {
			return nil, fmt.Errorf("%w: 第 %d 个区块 Name 为空", model.ErrBadOption, i+1)
		}
		if strings.TrimSpace(b.Label) == "" {
			return nil, fmt.Errorf("%w: 区块 %s 的 Label 为空（骨架/空状态要带区块名）",
				model.ErrBadOption, b.Name)
		}
		if _, dup := s.byName[b.Name]; dup {
			return nil, fmt.Errorf("%w: 区块名重复 %s", model.ErrBadOption, b.Name)
		}
		if b.Geom.Real.Height <= 0 || b.Geom.Skel.Height <= 0 {
			return nil, fmt.Errorf("%w: 区块 %s 的真实/骨架盒高度必须为正",
				model.ErrBadOption, b.Name)
		}
		s.byName[b.Name] = b
		s.blocks = append(s.blocks, b)
	}
	return s, nil
}

// Blocks 返回声明顺序的副本。
func (s *Spec) Blocks() []Block { return append([]Block(nil), s.blocks...) }

// Get 按名取区块。
func (s *Spec) Get(name string) (Block, bool) {
	b, ok := s.byName[name]
	return b, ok
}

// Names 返回声明顺序的区块名。
func (s *Spec) Names() []string {
	out := make([]string, 0, len(s.blocks))
	for _, b := range s.blocks {
		out = append(out, b.Name)
	}
	return out
}

// Ordered 返回按优先级降序排列的区块副本；同优先级保持声明顺序（稳定排序）。
// 这就是首屏渲染/组装的字节顺序：高优先级区块先进入 HTML 流、先被浏览器绘制。
func (s *Spec) Ordered() []Block {
	out := append([]Block(nil), s.blocks...)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Priority > out[j].Priority
	})
	return out
}

// OrderNames 是 Ordered 的名字版本，便于断言与埋点。
func (s *Spec) OrderNames() []string {
	bs := s.Ordered()
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = b.Name
	}
	return out
}

// PriorityIndex 返回区块在优先级渲染顺序中的下标（0 最先）；未声明返回 -1。
func (s *Spec) PriorityIndex(name string) int {
	for i, b := range s.Ordered() {
		if b.Name == name {
			return i
		}
	}
	return -1
}

// Tier 是一个优先级层：同层区块作为一个渲染批次。
type Tier struct {
	Priority int
	Name     string
	Blocks   []Block
}

// Tiers 按优先级从高到低把区块分批（相同 Priority 归一层），
// 用于“先画 P0 框架与主视觉，再画 P1 核心，最后 P2/P3”的分块刷新策略。
func (s *Spec) Tiers() []Tier {
	ordered := s.Ordered()
	var tiers []Tier
	for _, b := range ordered {
		if len(tiers) == 0 || tiers[len(tiers)-1].Priority != b.Priority {
			tiers = append(tiers, Tier{Priority: b.Priority, Name: TierName(b.Priority)})
		}
		tiers[len(tiers)-1].Blocks = append(tiers[len(tiers)-1].Blocks, b)
	}
	return tiers
}

// TierName 给出优先级数值对应的中文层名。
func TierName(p int) string {
	switch {
	case p >= PriorityChrome:
		return "P0 全局框架"
	case p >= PriorityHero:
		return "P0 首屏主视觉"
	case p >= PriorityCore:
		return "P1 核心内容"
	case p >= PrioritySecondary:
		return "P1 次级内容"
	case p >= PriorityRecommend:
		return "P2 推荐运营"
	default:
		return "P3 页脚"
	}
}

// ValidateGeometry 对全部区块跑尺寸核对，聚合所有问题（一次列全，与 form 同风格）。
// viewportH/heightTolPx 传 0 用默认值。
func (s *Spec) ValidateGeometry(viewportH, heightTolPx int) error {
	var reports []GeomReport
	for _, b := range s.blocks {
		reports = append(reports, CheckGeom(b.Name, b.Geom, viewportH, heightTolPx))
	}
	if errs := GeomErrors(reports); len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// GeometryReports 返回全部区块的核对报告（按声明顺序），供仿真表格与报告使用。
func (s *Spec) GeometryReports(viewportH, heightTolPx int) []GeomReport {
	out := make([]GeomReport, 0, len(s.blocks))
	for _, b := range s.blocks {
		out = append(out, CheckGeom(b.Name, b.Geom, viewportH, heightTolPx))
	}
	return out
}

// PageView 是一个区块在一次页面渲染中的最终视图。
type PageView struct {
	Block Block
	State ViewState
	// HTML 是该区块要插入的片段：
	// Ready/Empty/Error 时为对应真实/空/错误片段；
	// SSR 的 Loading 时为骨架片段；CSR 的 Loading 可留空（RenderDocument 用 Block.Skeleton 放模板）。
	HTML string
}

// OrderViews 按区块优先级降序稳定排序视图，保证输出顺序即优先级顺序。
func OrderViews(views []PageView) []PageView {
	out := append([]PageView(nil), views...)
	rank := make(map[string]int, len(views))
	for _, v := range views {
		rank[v.Block.Name] = v.Block.Priority
	}
	sort.SliceStable(out, func(i, j int) bool {
		return rank[out[i].Block.Name] > rank[out[j].Block.Name]
	})
	return out
}
