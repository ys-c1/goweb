// Package mergesim 的报告输出。
package mergesim

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// pct 保留两位小数的百分比。
func pct(a, b int) string {
	if b == 0 {
		return "0.00%"
	}
	return fmt.Sprintf("%.2f%%", 100*float64(a)/float64(b))
}

// classOrder 固定输出列序。
var classOrder = []Class{ClassRace, ClassOutOfOrder, ClassPersisted, ClassStale, ClassTie, ClassQuiet}

// RenderMarkdown 生成对照表。
func RenderMarkdown(cfg Config, res []VariantResult, routes RouteResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== 合并时间字段消融 · 状态回退条数核对 ===\n")
	fmt.Fprintf(&b, "样本: %d 条会话；合并时刻 Now=%dms；新鲜度窗口 3000ms；时钟超前上限 2000ms\n\n", cfg.N, cfg.Now)

	fmt.Fprintf(&b, "%-18s %8s %10s %8s %10s %8s %10s %10s %8s\n",
		"策略", "回退条数", "回退占比", "应用", "跳过已落库", "丢弃过期", "拒绝旧/超前/缺戳", "落库重合", "会话数")
	for _, r := range res {
		fmt.Fprintf(&b, "%-18s %8d %10s %8d %10d %8d %10d %10d %8d\n",
			r.Name, r.Rollbacks, pct(r.Rollbacks, r.Sessions),
			r.Applied, r.Skipped, r.Dropped, r.Rejected, r.Remerged, r.Sessions)
	}

	fmt.Fprintf(&b, "\n[回退按会话类型拆分]\n")
	fmt.Fprintf(&b, "%-18s %6s %13s %10s %6s %8s %6s %7s\n",
		"策略", "race", "out_of_order", "persisted", "stale", "same_ms", "quiet", "合计")
	for _, r := range res {
		fmt.Fprintf(&b, "%-18s %6d %13d %10d %6d %8d %6d %7d\n", r.Name,
			r.RollbackByClass[ClassRace], r.RollbackByClass[ClassOutOfOrder],
			r.RollbackByClass[ClassPersisted], r.RollbackByClass[ClassStale],
			r.RollbackByClass[ClassTie], r.RollbackByClass[ClassQuiet], r.Rollbacks)
	}

	fmt.Fprintf(&b, "\n[首屏缓存 · 路由隔离]\n")
	fmt.Fprintf(&b, "路由: %s；总回读 %d 次\n",
		strings.Join(routes.Routes, " / "), routes.Lookups)
	fmt.Fprintf(&b, "带路由前缀的键 · 跨路由错误命中: %d / %d (%s)\n",
		routes.WrongRoute, routes.Lookups, pct(routes.WrongRoute, routes.Lookups))
	fmt.Fprintf(&b, "缺少路由前缀的键 · 串用其他路由缓存: %d / %d (%s)\n",
		routes.WithoutRoute, routes.Lookups, pct(routes.WithoutRoute, routes.Lookups))
	return b.String()
}

// Metrics 是机器可读产物。
type Metrics struct {
	N              int                  `json:"n"`
	Now            int64                `json:"now_ms"`
	StaleAfterMS   int64                `json:"stale_after_ms"`
	MaxSkewMS      int64                `json:"max_skew_ms"`
	Variants       []VariantResult      `json:"variants"`
	RouteIsolation RouteIsolationMetric `json:"route_isolation"`
}

// RouteIsolationMetric 是路由隔离数字。
type RouteIsolationMetric struct {
	Routes       []string `json:"routes"`
	Lookups      int      `json:"lookups"`
	WrongRoute   int      `json:"wrong_route"`
	WithoutRoute int      `json:"without_route"`
}

func metricsOf(cfg Config, res []VariantResult, routes RouteResult) Metrics {
	return Metrics{
		N: cfg.N, Now: cfg.Now, StaleAfterMS: 3000, MaxSkewMS: 2000,
		Variants: res,
		RouteIsolation: RouteIsolationMetric{
			Routes: routes.Routes, Lookups: routes.Lookups,
			WrongRoute: routes.WrongRoute, WithoutRoute: routes.WithoutRoute,
		},
	}
}

func ensureDir(path string) error {
	return os.MkdirAll(filepath.Dir(path), 0o755)
}

// WriteMetricsJSON 写 metrics.json。
func WriteMetricsJSON(path string, cfg Config, res []VariantResult, routes RouteResult) error {
	if err := ensureDir(path); err != nil {
		return err
	}
	m := metricsOf(cfg, res, routes)
	sort.SliceStable(m.Variants, func(i, j int) bool { return m.Variants[i].Name < m.Variants[j].Name })
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// WriteMarkdown 写 ablation-table.md。
func WriteMarkdown(path string, cfg Config, res []VariantResult, routes RouteResult) error {
	if err := ensureDir(path); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(RenderMarkdown(cfg, res, routes)), 0o644)
}

// ClassNames 返回固定列序的类名，供测试与输出核对。
func ClassNames() []string {
	out := make([]string, 0, len(classOrder))
	for _, c := range classOrder {
		out = append(out, string(c))
	}
	return out
}
