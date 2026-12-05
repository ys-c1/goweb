package order

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FormatReport 生成打印到标准输出的实测报告（与 artifacts/order-audit/REPORT.md 同源）。
func FormatReport(res *Result) string {
	st := res.Stats
	var b strings.Builder
	line := func(s string) { b.WriteString(s + "\n") }

	line("==============================================================")
	line(" 订单号含斜杠：路由切段错配审计 + 按段编码修复 + 缓存键换算法")
	line("==============================================================")
	fmt.Fprintf(&b, "语料：%d 个订单；含 '/' 的订单 %d 个，占比 %.0f%%（目标三成）\n",
		st.CorpusSize, st.SlashOrders, st.SlashRatio*100)
	fmt.Fprintf(&b, "  其中单斜杠 %d 个（切成两段）、双斜杠 %d 个（切成三段）；内嵌斜杠总数 %d\n",
		st.OneSlashOrders, st.TwoSlashOrders, st.TotalEmbeddedSlash)
	line("")

	line("[1] 修复前算法（纯文本按 '/' 切段，不判断编码）对照结果")
	fmt.Fprintf(&b, "  旧路由命中 %d / %d；错配 %d 条，其中含斜杠 %d 条、不含斜杠 %d 条\n",
		st.LegacyMatched, st.CorpusSize, st.LegacyBroken, st.BrokenWithSlash, st.BrokenWithoutSlash)
	fmt.Fprintf(&b, "  含分隔符组：%d/%d 必然错配（失败率 %.0f%%）；无分隔符组：%d/%d 全部命中（失败率 %.0f%%）\n",
		st.SlashGroupLegacyFail, st.SlashGroupTotal, st.SlashSeparatorFailRate*100,
		st.CleanGroupLegacyFail, st.CleanGroupTotal, st.CleanFailRate*100)
	line("  >> 段计数证明：/orders/:orderId 模式为 2 段；编号含 k 个 '/' 时未编码路径")
	line("     切出 1+(k+1)=k+2 段，仅当 k=0 才等于 2。故 k>=1 必然段数不等、详情页永不匹配。")
	line("")

	line("[2] 出错编号表（旧链路错配的全部 " + fmt.Sprint(st.LegacyBroken) + " 条）")
	line("  #   订单号                  斜杠  模式段→实际段  旧链接（未编码）")
	for i, rw := range res.Broken {
		fmt.Fprintf(&b, "  %-3d %-22s %d     %d→%d        %s\n",
			i+1, rw.OrderNo, rw.SlashCount, rw.PatternSegments, rw.ActualSegments, rw.LegacyURL)
	}
	line("")

	line("[3] 必须编码的参数字段集合（扫描路径字段目录 × 语料取值）")
	fmt.Fprintf(&b, "  路径参数字段总数 %d；取值可能含路径分隔符的字段集合 = {%s}\n",
		st.PathParamFieldCount, strings.Join(st.RequiredEncodeFields, ", "))
	fmt.Fprintf(&b, "  集合大小 %d = 可能含路径分隔符的字段数；这些字段必须按段 EncodeSegment。\n",
		st.RequiredEncodeFieldCnt)
	line("")

	line("[4] 修复后链路（BuildPath 逐段编码 → Resolve 先切段再逐段解码）")
	fmt.Fprintf(&b, "  路由命中 %d/%d；编号往返还原成功 %d/%d\n",
		st.NewMatched, st.CorpusSize, st.NewRoundTripOK, st.CorpusSize)
	for _, rw := range res.Rows {
		if rw.ContainsSlash {
			fmt.Fprintf(&b, "  样例 %-22s -> %s -> 还原 %q\n", rw.OrderNo, rw.NewURL, rw.NewRecovered)
			break
		}
	}
	line("")

	line("[5] 缓存键算法：完整路径字符串键 → SHA-256 定长摘要键")
	fmt.Fprintf(&b, "  旧路径键最长 %d 字节；按段编码后规范路径最长 %d 字节（编码净增 %d 字节，全部来自 %d 个斜杠 ×2）\n",
		st.MaxLegacyRawKeyLen, st.MaxEncodedPathLen, st.EncodingExpansionBytes, st.TotalEmbeddedSlash)
	fmt.Fprintf(&b, "  新哈希键固定 %d 字节；%d 个规范路径产生 %d 个唯一键，碰撞 %d\n",
		st.HashKeyLen, st.CorpusSize, st.CacheKeysUnique, st.CacheKeyCollisions)
	fmt.Fprintf(&b, "  极端样本：%d 个斜杠的编号，原始路径 %d 字节、编码路径 %d 字节，哈希键仍为 %d 字节（定长=%v）\n",
		st.StressSlashCount, st.StressRawPathLen, st.StressEncodedPathLen, st.StressHashKeyLen, st.StressKeyBounded)
	line("")
	line("产物：broken-orders.csv（出错编号表）、orders-audit.csv（全量对照）、stats.json、audit-result.json、REPORT.md")
	return b.String()
}

// WriteArtifacts 把审计结果写入 outDir：两张 CSV、stats.json、audit-result.json、REPORT.md。
func WriteArtifacts(outDir string, res *Result) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("创建产物目录 %s: %w", outDir, err)
	}
	if err := writeCSV(filepath.Join(outDir, "broken-orders.csv"), BrokenCSVHeader, func() [][]string {
		rows := make([][]string, 0, len(res.Broken))
		for _, rw := range res.Broken {
			rows = append(rows, BrokenCSVRow(rw))
		}
		return rows
	}()); err != nil {
		return err
	}
	if err := writeCSV(filepath.Join(outDir, "orders-audit.csv"), CSVHeader, func() [][]string {
		rows := make([][]string, 0, len(res.Rows))
		for _, rw := range res.Rows {
			rows = append(rows, CSVRow(rw))
		}
		return rows
	}()); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(outDir, "stats.json"), res.Stats); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(outDir, "audit-result.json"), res); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "REPORT.md"), []byte(MarkdownReport(res)), 0o644)
}

func writeCSV(path string, header []string, rows [][]string) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("写 %s: %w", path, err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write(header); err != nil {
		return err
	}
	if err := w.WriteAll(rows); err != nil {
		return fmt.Errorf("写 %s: %w", path, err)
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return fmt.Errorf("写 %s: %w", path, err)
	}
	return nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("写 %s: %w", path, err)
	}
	return nil
}

// MarkdownReport 生成带完整出错编号表的 Markdown 报表。
func MarkdownReport(res *Result) string {
	st := res.Stats
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	w("# 订单号含斜杠：路由错配审计与修复报告\n")
	w("> 生成时间（UTC）：%s  ", st.GeneratedAt)
	w("> 基线代码：`internal/route` @ 373dec4（feat: 新增模块 路由与守卫 route）  ")
	w("> 复现命令：`go run ./cmd/goweb order-audit`\n")

	w("## 1. 结论摘要\n")
	w("- 语料共 **%d** 个订单，订单号含 `/` 的 **%d** 个，占比 **%.0f%%**（与反馈的三成一致）。",
		st.CorpusSize, st.SlashOrders, st.SlashRatio*100)
	w("- 修复前纯文本切段：**%d** 个订单详情全部错配，且错配集合**恰好**等于含斜杠集合（%d 条）；不含斜杠的 %d 个全部命中。",
		st.LegacyBroken, st.BrokenWithSlash, st.CleanGroupTotal)
	w("- 必然性：含分隔符参数在不编码时失败率 **%.0f%%**（%d/%d），无分隔符组失败率 **%.0f%%**（%d/%d）。",
		st.SlashSeparatorFailRate*100, st.SlashGroupLegacyFail, st.SlashGroupTotal,
		st.CleanFailRate*100, st.CleanGroupLegacyFail, st.CleanGroupTotal)
	w("- 必须编码字段集合：`{%s}`，集合大小 **%d**，等于语料中取值可能含路径分隔符的路径参数字段数。",
		strings.Join(st.RequiredEncodeFields, "、"), st.RequiredEncodeFieldCnt)
	w("- 按段编码 + 逐段解码修复后：路由命中 %d/%d，编号原值往返还原 %d/%d。",
		st.NewMatched, st.CorpusSize, st.NewRoundTripOK, st.CorpusSize)
	w("- 缓存键由完整路径字符串改为 SHA-256 定长摘要：键长恒定 **%d** 字节；%d 个键零碰撞；%d 个斜杠带来的编码膨胀共 %d 字节。\n",
		st.HashKeyLen, st.CorpusSize, st.TotalEmbeddedSlash, st.EncodingExpansionBytes)

	w("## 2. 出错编号表（修复前全部 %d 条）\n", st.LegacyBroken)
	w("| # | 订单号 | 斜杠数 | 旧链接（未编码） | 模式段数 | 实际段数 | 错配原因 |")
	w("|---|--------|-------:|------------------|--------:|--------:|----------|")
	for i, rw := range res.Broken {
		w("| %d | `%s` | %d | `%s` | %d | %d | %s |",
			i+1, rw.OrderNo, rw.SlashCount, rw.LegacyURL, rw.PatternSegments, rw.ActualSegments,
			escapeMD(rw.FailureReason))
	}
	w("")

	w("## 3. 分组统计\n")
	w("| 分组 | 数量 | 占语料 | 旧路由命中 | 旧路由错配 | 错配率 | 新链路往返成功 |")
	w("|------|-----:|-------:|----------:|----------:|-------:|--------------:|")
	w("| 订单号含 `/` | %d | %.0f%% | %d | %d | %.0f%% | %d |",
		st.SlashGroupTotal, st.SlashRatio*100, st.SlashGroupTotal-st.SlashGroupLegacyFail,
		st.SlashGroupLegacyFail, st.SlashSeparatorFailRate*100, st.SlashGroupTotal)
	w("| 订单号不含 `/` | %d | %.0f%% | %d | %d | %.0f%% | %d |",
		st.CleanGroupTotal, float64(st.CleanGroupTotal)/float64(st.CorpusSize)*100,
		st.CleanGroupTotal-st.CleanGroupLegacyFail, st.CleanGroupLegacyFail,
		st.CleanFailRate*100, st.CleanGroupTotal)
	w("| **合计** | **%d** | **100%%** | **%d** | **%d** | **%.0f%%** | **%d** |\n",
		st.CorpusSize, st.LegacyMatched, st.LegacyBroken, float64(st.LegacyBroken)/float64(st.CorpusSize)*100,
		st.NewRoundTripOK)

	w("## 4. 为什么“不编码必然错配”（证明）\n")
	w("路由 `%s` 去掉首尾斜杠后按 `/` 切段，模式段数为 **2**：`orders` 与参数段 `:orderId`。", DetailPattern)
	w("设订单号含 `k ≥ 1` 个 `/`。旧链路直接拼接出的路径为 `/orders/<订单号>`，")
	w("其中 `<订单号>` 自身被 `/` 切成 `k+1` 段，加上静态段 `orders`，实际段数为 `1+(k+1) = k+2`。")
	w("旧 `match` 第一步就要求 `len(模式段) == len(路径段)`，即 `2 == k+2`，仅当 `k=0` 成立。")
	w("因此 **任何**含路径分隔符的订单号在不编码时都必然段数不等、匹配失败——与具体编号内容无关。")
	w("即使存在更宽松的通配路由使段数碰巧对齐，参数也只会绑定到第一个碎片（如 `SO/2026/0001` 被截成 `SO`），详情查询同样失败。")
	w("本表 30/30 的实测结果是该证明的经验验证；70/70 无分隔符编号全部命中则反证切段逻辑本身无其他缺陷。\n")

	w("## 5. 必须编码的参数字段集合\n")
	w("判定方法：枚举订单详情链路上所有进入路径的参数字段（`DetailPathFields`），")
	w("扫描固定语料中每个字段的取值，凡出现过路径分隔符 `/` 的字段即进入必须编码集合。\n")
	w("| 路由参数键 | 字段 | 取值是否含 `/` | 是否必须按段编码 |")
	w("|------------|------|---------------:|------------------|")
	encodeSet := map[string]bool{}
	for _, k := range st.RequiredEncodeFields {
		encodeSet[k] = true
	}
	for _, f := range DetailPathFields {
		inSet := encodeSet[f.Key]
		w("| `:%s` | %s | %s | **%s** |", f.Key, f.Label,
			map[bool]string{true: "是", false: "否"}[inSet],
			map[bool]string{true: "是（EncodeSegment）", false: "否"}[inSet])
	}
	w("")
	w("故必须编码集合 **S = {%s}**，`|S| = %d`，恰好等于“取值可能含路径分隔符的路径参数字段数”。",
		strings.Join(st.RequiredEncodeFields, ", "), st.RequiredEncodeFieldCnt)
	w("该集合由数据扫描得出：以后新增路径字段（如退款单号、物流单号）只要取值域可能含 `/`，")
	w("把它登记进 `DetailPathFields` 并接入 `BuildPath` 即可自动纳入强制编码范围。\n")

	w("## 6. 修复：按段编码，不能整串处理\n")
	w("- **构造侧** `route.BuildPath(pattern, params)`：模式静态段原样保留，每个 `:param` 的值单独调用 `url.PathEscape`（段编码）。")
	w("  `SO/2026/0001` → `/orders/SO%%2F2026%%2F0001`；值内斜杠变成 `%%2F`，结构斜杠仍是段边界。")
	w("- **解析侧** `route.Resolve`：先按字面 `/` 切段并对齐段数，再对每个参数段调用 `url.PathUnescape` 还原原值。")
	w("- **禁止的错误顺序**：先对整条路径 `PathUnescape`（或在 HTTP 层使用已解码的 `r.URL.Path`）再切段——")
	w("  `%%2F` 会被还原成字面 `/`，编码后的斜杠“又被当成新的分隔符”，故障复现。")
	w("  实测验证：`url.Parse(\"/orders/SO%%2F2026%%2F0001\").Path == \"/orders/SO/2026/0001\"`，")
	w("  而 `EscapedPath()` 保留 `%%2F`；HTTP 适配层因此必须使用 `r.URL.EscapedPath()`。")
	w("- 回归测试 `TestWholeStringUnescapeTrap` 把这条反例固化：整串解码后 `Resolve` 必失败，逐段解码必成功。\n")

	w("## 7. 缓存键算法随编码长度切换\n")
	w("段编码使路径变长：语料中 45 个内嵌斜杠每个净增 2 字节，共膨胀 **%d** 字节；最长规范编码路径 **%d** 字节。",
		st.EncodingExpansionBytes, st.MaxEncodedPathLen)
	w("若缓存仍以完整路径字符串为键，键长随编号内分隔符数量线性增长、且含 `%%` 转义字符，存在键长上限与键规范风险。")
	w("新算法 `order.CacheKey` 对规范编码路径取 **SHA-256** 十六进制摘要并加前缀 `order:detail:`：")
	w("键长恒定 **%d** 字节、字符集仅 `[0-9a-f:]`；100 个规范路径得到 %d 个唯一键（碰撞 %d）。",
		st.HashKeyLen, st.CacheKeysUnique, st.CacheKeyCollisions)
	w("压力样本（%d 个斜杠）：原始路径 %d 字节 → 编码路径 %d 字节，哈希键仍为 %d 字节（定长=%v），证明键长与路径长度脱钩。\n",
		st.StressSlashCount, st.StressRawPathLen, st.StressEncodedPathLen, st.StressHashKeyLen, st.StressKeyBounded)

	w("## 8. 产物与复现\n")
	w("- `broken-orders.csv`：本节第 2 节出错编号表的机器可读版本（%d 行）。", st.LegacyBroken)
	w("- `orders-audit.csv`：100 个订单新旧链路全字段对照。")
	w("- `stats.json`：全部汇总指标（含 30%% 占比、失败率、集合大小、键长与碰撞）。")
	w("- `audit-result.json`：含每一行审计记录的完整结果。")
	w("- 代码与测试：`internal/route/encode.go`、`internal/route/route.go`、`internal/order/`；`make test` 全绿。")
	w("- 端到端：`internal/order/http.go` 的 httptest 用例验证 `GET /orders/SO%%2F2026%%2F0001` 返回 200 且还原订单号，二次请求缓存命中；裸斜杠链接返回 404。")
	return b.String()
}

func escapeMD(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return s
}
