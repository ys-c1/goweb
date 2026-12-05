// Package order 是订单详情链路的修复实证：
// 固定语料、修复前匹配算法复现、按段编解码对照、必须编码字段集合判定，
// 以及编码后路径变长所对应的哈希缓存键算法。
package order

import (
	"fmt"
	"strings"
)

// DetailPattern 是订单详情路由模式（与路由表注册处保持一致）。
const DetailPattern = "/orders/:orderId"

// CorpusSize 是审计语料规模。
const CorpusSize = 100

// SlashRatioTarget 是语料中订单号含路径分隔符的目标占比（三成）。
const SlashRatioTarget = 0.30

// Order 是订单记录；OrderNo 是对外业务编号，历史上允许包含 '/'。
type Order struct {
	Seq       int    `json:"seq"`
	ID        string `json:"id"`       // 内部主键，纯字母数字，不进路径
	OrderNo   string `json:"order_no"` // 订单号，可能含 '/'
	Customer  string `json:"customer"`
	Status    string `json:"status"`
	AmountFen int    `json:"amount_fen"`
	CreatedAt string `json:"created_at"`
}

// ContainsPathSeparator 报告字符串里是否出现路径分隔符 '/'。
func ContainsPathSeparator(s string) bool { return strings.ContainsRune(s, '/') }

// PathField 描述一个会被拼进路由路径的参数字段及其取值来源。
type PathField struct {
	// Key 对应路由模式里的 :name。
	Key string
	// Label 是中文字段名，用于报告。
	Label string
	// Value 从订单记录取该字段的原始值（未编码）。
	Value func(o Order) string
}

// DetailPathFields 是订单详情链路上【所有】进入路径的参数字段目录。
// 判定“哪些字段必须编码”时扫描这份目录，而不是拍脑袋指定。
var DetailPathFields = []PathField{
	{Key: "orderId", Label: "订单号", Value: func(o Order) string { return o.OrderNo }},
}

// DemoOrders 返回固定语料：100 个订单，其中恰好 30 个订单号含 '/'（30%）。
//
// 分布规则完全确定、可重复：每 10 个编号块里前 3 个（i%10 ∈ {0,1,2}）
// 含斜杠，共 10*3=30 个；偶数块（5 块 × 3 = 15 个）用单斜杠形态
// SO/2026NNNN，奇数块（15 个）用双斜杠形态 SO/2026/NNNN，
// 分别覆盖“被切成两段”和“被切成三段”。其余 70 个为无分隔符形态。
func DemoOrders() []Order {
	customers := []string{"安", "贝", "辰", "岱", "恩", "帆", "戈", "涵", "纪", "珂"}
	statuses := []string{"已下单", "待发货", "已发货", "已完成", "已取消"}

	orders := make([]Order, 0, CorpusSize)
	for i := 0; i < CorpusSize; i++ {
		seq := i + 1
		var no string
		switch {
		case i%10 < 3 && (i/10)%2 == 0:
			// 15 个：一个斜杠，编号被切成两段。
			no = formatOneSlash(seq)
		case i%10 < 3:
			// 15 个：两个斜杠，编号被切成三段。
			no = formatTwoSlash(seq)
		default:
			// 70 个：无分隔符。
			no = formatPlain(seq)
		}
		orders = append(orders, Order{
			Seq:       seq,
			ID:        fmt.Sprintf("ORD-INTERNAL-%04d", seq),
			OrderNo:   no,
			Customer:  customers[i%len(customers)] + "用户" + fmt.Sprintf("%04d", seq),
			Status:    statuses[i%len(statuses)],
			AmountFen: 9900 + seq*137,
			CreatedAt: fmt.Sprintf("2026-12-%02dT10:00:00+08:00", i%28+1),
		})
	}
	return orders
}

func formatPlain(seq int) string    { return fmt.Sprintf("SO2026%04d", seq) }
func formatOneSlash(seq int) string { return fmt.Sprintf("SO/2026%04d", seq) }
func formatTwoSlash(seq int) string { return fmt.Sprintf("SO/2026/%04d", seq) }

// SeparatorFields 扫描给定记录在各路径字段上的取值，返回“取值中出现过
// 路径分隔符”的字段键集合（按目录顺序、去重）。
//
// 这就是“必须编码的参数字段集合”的判定来源：字段是否必须按段编码，
// 取决于它的取值域是否可能含路径分隔符；集合大小等于这样的字段数。
func SeparatorFields(fields []PathField, orders []Order) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range fields {
		for _, o := range orders {
			if ContainsPathSeparator(f.Value(o)) {
				if !seen[f.Key] {
					seen[f.Key] = true
					out = append(out, f.Key)
				}
				break
			}
		}
	}
	return out
}

// RequiredEncodeFields 返回订单详情链路必须编码的路径参数字段集合。
func RequiredEncodeFields(orders []Order) []string {
	return SeparatorFields(DetailPathFields, orders)
}

// SlashCount 返回字符串中 '/' 的个数。
func SlashCount(s string) int { return strings.Count(s, "/") }
