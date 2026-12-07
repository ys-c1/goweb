// Package warmup 实现发布后的页面预热编排。
//
// 针对事故场景（发布后同时预热 300 个页面、预热无并发上限、渲染服务被压满、
// 线上正常请求排队超时占比 19%），本包提供四项必须能力：
//
//   - 并发有上限：Options.Concurrency 限制同时在途的预热渲染数；
//     Concurrency <= 0 表示不限量（事故版“300 页齐发”，仅用于对照实验）。
//   - 给线上流量让路：YieldPolicy 配合 TrafficGauge，在线上在途请求升高时
//     暂停派发新的预热任务（已在途的不取消），回落滞回后恢复。
//   - 断点续做：Checkpoint 把每页状态原子落盘，重跑时已完成页跳过，
//     失败/在途页重试，失败一批不会从头再来。
//   - 热度排序 + 路由分组：同一路由分组内按 Heat 降序（冷页面排尾，
//     不占用前面的并发配额）；不同 Group 拆成独立批次，登录后页面
//     （GroupAuth）单独成批，不与公开页（GroupPublic）混批。
package warmup

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// Group 是路由分组。
type Group string

const (
	// GroupPublic 公开页：无需登录即可访问（首页、商品、营销页等）。
	GroupPublic Group = "public"
	// GroupAuth 登录后页面：路由挂了鉴权守卫，需要会话/登录态渲染。
	GroupAuth Group = "auth"
)

// Target 是一个待预热页面。
type Target struct {
	// Path 是页面路由路径，如 "/"、"/product/12"、"/account/orders"。
	Path string `json:"path"`
	// Group 是路由分组；为空时按 GroupPublic 处理。
	Group Group `json:"group"`
	// Heat 是页面热度（近 7 天 PV 或归一化权重），越大越先预热。
	Heat float64 `json:"heat"`
	// Cost 是单次渲染的相对耗时权重，仅用于估算，默认 1。
	Cost float64 `json:"cost,omitempty"`
}

// Normalize 补默认值并校验。
func (t Target) Normalize() (Target, error) {
	t.Path = strings.TrimSpace(t.Path)
	if t.Path == "" || !strings.HasPrefix(t.Path, "/") {
		return t, fmt.Errorf("%w: 预热路径必须以 / 开头，got %q", ErrBadTarget, t.Path)
	}
	if t.Group == "" {
		t.Group = GroupPublic
	}
	if t.Group != GroupPublic && t.Group != GroupAuth {
		return t, fmt.Errorf("%w: 未知路由分组 %q", ErrBadTarget, t.Group)
	}
	if t.Heat < 0 {
		return t, fmt.Errorf("%w: 热度不能为负: %s", ErrBadTarget, t.Path)
	}
	if t.Cost <= 0 {
		t.Cost = 1
	}
	return t, nil
}

// Batch 是同一分组内的一批页面；批次绝不跨分组。
type Batch struct {
	// Index 是批次在整个计划中的序号（从 0 开始）。
	Index int `json:"index"`
	// Group 是本批所属分组。
	Group Group `json:"group"`
	// Paths 是本批按热度降序排好的目标。
	Targets []Target `json:"targets"`
}

// Plan 是排序、分组、分批后的预热计划。
type Plan struct {
	Batches []Batch `json:"batches"`
	// Ordered 是跨批次的全局执行顺序（批次顺序即执行顺序）。
	Ordered []Target `json:"ordered"`
}

// GroupOrder 默认分组执行顺序：公开页先烘（发布后第一波流量主要打公开页，
// 且无需登录态），登录后页面作为独立第二波。
var DefaultGroupOrder = []Group{GroupPublic, GroupAuth}

// PlanOptions 控制规划。
type PlanOptions struct {
	// BatchSize 每批页数，默认 20。
	BatchSize int
	// GroupOrder 分组执行顺序，默认 [public, auth]；
	// 未列出的分组按名称字典序追加。
	GroupOrder []Group
}

func (o PlanOptions) normalized() PlanOptions {
	if o.BatchSize <= 0 {
		o.BatchSize = 20
	}
	if len(o.GroupOrder) == 0 {
		o.GroupOrder = append([]Group(nil), DefaultGroupOrder...)
	}
	return o
}

// BuildPlan 把目标按“分组 → 组内热度降序（同热度按路径字典序）”排序并切块。
// 每个 Batch 只含一个 Group，保证登录后页面不与公开页混批。
func BuildPlan(targets []Target, opts PlanOptions) (*Plan, error) {
	o := opts.normalized()

	seen := make(map[string]struct{}, len(targets))
	ts := make([]Target, 0, len(targets))
	for _, t := range targets {
		nt, err := t.Normalize()
		if err != nil {
			return nil, err
		}
		if _, dup := seen[nt.Path]; dup {
			return nil, fmt.Errorf("%w: 路径重复 %s", ErrBadTarget, nt.Path)
		}
		seen[nt.Path] = struct{}{}
		ts = append(ts, nt)
	}

	// 分组收集。
	byGroup := map[Group][]Target{}
	for _, t := range ts {
		byGroup[t.Group] = append(byGroup[t.Group], t)
	}
	for g := range byGroup {
		sort.SliceStable(byGroup[g], func(i, j int) bool {
			a, b := byGroup[g][i], byGroup[g][j]
			if a.Heat != b.Heat {
				return a.Heat > b.Heat // 热度高的在前；冷页面排尾
			}
			return a.Path < b.Path
		})
	}

	// 分组顺序：先按配置，再把未配置的分组按字典序补上。
	order := make([]Group, 0, len(byGroup))
	listed := map[Group]bool{}
	for _, g := range o.GroupOrder {
		if _, ok := byGroup[g]; ok && !listed[g] {
			order = append(order, g)
			listed[g] = true
		}
	}
	rest := make([]Group, 0)
	for g := range byGroup {
		if !listed[g] {
			rest = append(rest, g)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i] < rest[j] })
	order = append(order, rest...)

	p := &Plan{}
	idx := 0
	for _, g := range order {
		groupTargets := byGroup[g]
		for start := 0; start < len(groupTargets); start += o.BatchSize {
			end := start + o.BatchSize
			if end > len(groupTargets) {
				end = len(groupTargets)
			}
			chunk := append([]Target(nil), groupTargets[start:end]...)
			p.Batches = append(p.Batches, Batch{Index: idx, Group: g, Targets: chunk})
			p.Ordered = append(p.Ordered, chunk...)
			idx++
		}
	}
	return p, nil
}

// RunIDFor 根据目标集合内容生成稳定的断点运行 ID：
// 同一批页面清单重跑时自动复用同一份断点。
func RunIDFor(targets []Target) string {
	h := sha1.New()
	ps := make([]string, 0, len(targets))
	for _, t := range targets {
		nt, _ := t.Normalize()
		ps = append(ps, string(nt.Group)+"|"+nt.Path+"|"+formatHeat(nt.Heat))
	}
	sort.Strings(ps)
	for _, s := range ps {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{'\n'})
	}
	return "warm-" + hex.EncodeToString(h.Sum(nil))[:12]
}

func formatHeat(h float64) string {
	// 用固定精度，避免 0.1+0.2 之类的浮点噪声影响 RunID。
	return fmt.Sprintf("%.6f", h)
}
