package boot

import (
	"fmt"
	"sort"
	"strings"
)

func sortKeyCounts(ks []KeyCount) {
	sort.SliceStable(ks, func(i, j int) bool {
		if ks[i].Critical != ks[j].Critical {
			return ks[i].Critical // 关键键排前面
		}
		if ks[i].Total != ks[j].Total {
			return ks[i].Total > ks[j].Total
		}
		return ks[i].Key < ks[j].Key
	})
}

// RenderMarkdown 把审计报告渲染成可直接阅读的 Markdown 查验报告。
func RenderMarkdown(r Report) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	w("# 首屏水合状态同源查验报告")
	w("")
	w("- 生成时间：%s", r.GeneratedAt.Format("2006-01-02 15:04:05 MST"))
	w("- 查验工具：`go run ./cmd/auditor`（语料确定性生成，无随机数，可复现）")
	w("- 查验范围：同源版 %d 条 + 不同源版 %d 条，共 **%d** 个页面样本",
		r.Arms[0].Records, r.Arms[1].Records, r.PooledRecords)
	w("- 现场结论复现：灰按钮→蓝按钮闪烁 **%d/%d = %.0f%%**",
		r.PooledFlickerEvents, r.PooledRecords, r.PooledFlickerRate*100)
	w("")

	w("## 1. 根因与查验模型")
	w("")
	w("主按钮 `#cta` 的颜色由状态键 `ui.cta.variant` 投影为 class：")
	w("")
	w("```go")
	w("boot.CTAClass(\"gray\") // => \"btn btn--gray\"  （首屏灰色）")
	w("boot.CTAClass(\"blue\") // => \"btn btn--blue\"  （水合后蓝色）")
	w("```")
	w("")
	w("服务端与客户端使用了不同状态来源：同源版两侧都读同一 origin 的状态源，快照一致；")
	w("不同源版服务端按来源 A 投影 `gray` 渲染，客户端水合前改用跨源标志/存储来源 B，")
	w("其中 %d 个样本命中蓝色队列，产生一次可见的灰→蓝闪烁。", CrossFlickerCohort)
	w("")

	w("## 2. 两版查验汇总（修复前）")
	w("")
	w("| 拓扑 | 样本数 | 叶子差异总数 | 集合内差异 | 集合外差异 | 闪烁次数 | 闪烁占比 |")
	w("|---|---:|---:|---:|---:|---:|---:|")
	for _, a := range r.Arms {
		w("| %s | %d | %d | %d | %d | %d | %.0f%% |",
			a.Topology, a.Records, a.DiffLeaves, a.CriticalDiffs, a.OutsideDiffs,
			a.FlickerEvents, a.FlickerRate*100)
	}
	w("| **合计** | **%d** | **%d** | **%d** | **%d** | **%d** | **%.0f%%** |",
		r.PooledRecords, sumArms(r.Arms, func(a ArmReport) int { return a.DiffLeaves }),
		sumArms(r.Arms, func(a ArmReport) int { return a.CriticalDiffs }),
		sumArms(r.Arms, func(a ArmReport) int { return a.OutsideDiffs }),
		r.PooledFlickerEvents, r.PooledFlickerRate*100)
	w("")
	w("结论：闪烁全部来自 MustShip 集合内的 `ui.cta.variant` 单一关键绑定；")
	w("集合外状态即便存在差异，也不绑定首屏 DOM/CSS，不产生闪烁。")
	w("")

	w("## 3. 必须随首屏下发的状态集合（MustShip）")
	w("")
	w("划分标准：**该状态叶子被服务端首屏 HTML/CSS 直接消费，且客户端自有来源可能给出不同值**。")
	w("集合共 %d 个叶子，全部进入版本化信封 `data` 并内联到页面：", len(r.CriticalKeys))
	w("")
	w("| # | 状态键 | 首屏绑定 | 服务端权威来源 | 不下发的后果 |")
	w("|---:|---|---|---|---|")
	n := 0
	for _, s := range r.Catalog {
		if !s.Critical {
			continue
		}
		n++
		w("| %d | `%s` | %s | `%s` | %s |", n, s.Key, s.Binding, s.Source, s.Why)
	}
	w("")
	w("> 关键纪律：下发的是**已投影的首屏视图值**（如 `ui.cta.variant`），")
	w("> 不是原始标志包 `flags.raw`。客户端水合时对这些键只能复用内联快照，")
	w("> 不得再用自有来源覆盖；原始标志的后续变化属于水合后的正常状态更新。")
	w("")

	w("## 4. 集合外状态的水合差异次数核对")
	w("")
	w("集合外共 %d 个叶子。下表逐键列出两版拓扑中的实际差异次数（由 `boot.Diff` 对语料逐样本比较统计）：",
		len(r.OutsideKeys))
	w("")
	w("| 状态键 | 同源差异 | 跨源差异 | 合计 | 首屏绑定 | 差异示例（服务端 → 客户端） |")
	w("|---|---:|---:|---:|---|---|")
	outTotal := 0
	for _, k := range r.KeyCounts {
		if k.Critical {
			continue
		}
		outTotal += k.Total
		ex := "—（语料中无差异）"
		if k.Total > 0 {
			ex = "`" + k.ExampleServer + " → " + k.ExampleClient + "`"
		}
		w("| `%s` | %d | %d | %d | %s | %s |",
			k.Key, k.SameOrigin, k.CrossOrigin, k.Total, dashIfEmpty(k.Binding), ex)
	}
	w("")
	w("**集合外差异合计 %d 次**，分布在异步区域、埋点/性能指标、原始标志叶子与瞬态 UI 上，", outTotal)
	w("均无首屏绑定节点，因此对首屏闪烁贡献为 0；其中 `flags.raw.ctaBlueExperiment` 的 40 次差异")
	w("正是灰→蓝事故的来源，但它已被投影键 `ui.cta.variant` 隔离在 MustShip 集合之外。")
	w("")

	w("## 5. 修复后核对：内联复用 + 版本降级")
	w("")
	w("对同一语料套用修复契约（信封仅含 MustShip 子集，`Encode → 页面内联 → Decode → PlanHydration`）：")
	w("")
	w("| 核对项 | 结果 |")
	w("|---|---:|")
	w("| 集合内状态水合差异次数 | **%d** |", r.AfterFix.CriticalDiffs)
	w("| 关键绑定闪烁事件 | **%d** |", r.AfterFix.FlickerEvents)
	w("| 集合外状态差异次数（保持现状，无首屏绑定） | %d |", r.AfterFix.OutsideDiffs)
	w("| 降级重取总调用次数（故障矩阵） | %d |", r.AfterFix.RefetchCalls)
	w("")
	w("降级矩阵（内联信封读不懂 → 同源 `/api/boot-state` 重取一次）：")
	w("")
	w("| 用例 | 内联故障 | 重取调用 | 最终处置 | 剩余关键差异 |")
	w("|---|---|---:|---|---:|")
	for _, c := range r.AfterFix.FallbackCases {
		w("| %s | %s | %d | `%s` | %d |", c.Name, c.InlineFault, c.RefetchCalls, c.Outcome, c.RemainingCriticalDiffs)
	}
	w("")
	w("契约要点：信封最外层字段 `v` 带版本号（当前 `v=1`）；版本不匹配/JSON 损坏/缺 `data`")
	w("都判为不可读，触发**恰好一次**重取；重取仍不可读则保留服务端首屏 DOM，不循环重试。")
	w("客户端运行时 `internal/boot/static/boot.js` 与 Go 决策器 `PlanHydration` 同构，")
	w("并由 `node --test internal/boot/static/boot.test.mjs` 真实执行验证。")
	w("")

	w("## 6. 落地实现")
	w("")
	w("- `internal/boot/boot.go`：版本化信封 `Envelope{v,schema,data}`、`Encode/Decode` 版本门控、")
	w("  `<script type=\"application/json\" id=\"__BOOT_STATE__\">` 标签生成/提取/注入、点分路径与 `CTAClass` 投影。")
	w("- `internal/boot/classify.go`：MustShip 集合目录（8 键）与集合外目录（7 键）、`CriticalSubset`。")
	w("- `internal/boot/diff.go`：嵌套状态逐叶子差异与分类计数。")
	w("- `internal/boot/audit.go` / `report.go`：确定性两版语料与本报告生成。")
	w("- `internal/boot/hydrate.go`：Go 侧水合降级决策参考实现。")
	w("- `internal/boot/static/boot.js`：浏览器水合运行时（绑定应用 + 版本门控 + 一次重取）。")
	w("- `api/boot.go`、`api/server.go`：`App.RenderWithBoot` 把状态注入首屏；HTTP 提供 `/`、")
	w("  `/api/boot-state`（重取端点）、`/boot.js`。")
	w("- `cmd/auditor/main.go`：生成本报告与 `hydration-audit.json`。")
	w("")
	return b.String()
}

func sumArms(arms []ArmReport, f func(ArmReport) int) int {
	n := 0
	for _, a := range arms {
		n += f(a)
	}
	return n
}

func dashIfEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}
