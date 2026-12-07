// 本文件把“客户端能力位”落成可判定的集合：下发哪种状态形态，只由能力位决定，
// 不由版本号推断。版本号只能说明“像哪一版”，不能证明“读得懂什么”。
package ssr

// Bit 是一位能力位，对应客户端对某种载荷/交互的真实支持。
type Bit string

const (
	// BitFlatV1 能解析 v1 扁平键值载荷（老客户端唯一可用的形态）。
	BitFlatV1 Bit = "flat_v1"
	// BitJSONEnvelope 能解析 v2 JSON 信封（含最外层 v 版本号）。
	BitJSONEnvelope Bit = "json_envelope"
	// BitLegacyView 能读 v2 信封里的 legacy 兼容视图。
	BitLegacyView Bit = "legacy_view"
	// BitNestedData 能读 v2 信封里的嵌套 data 分组。
	BitNestedData Bit = "nested_data"
	// BitRefetch 内联状态不可读时可调用 /api/boot-state 重取。
	BitRefetch Bit = "refetch"
)

// Shape 是服务端可下发的状态形态。
type Shape int

const (
	// ShapeNone 表示无法下发任何状态，只能保留纯 SSR DOM。
	ShapeNone Shape = iota
	// ShapeFlatV1 下发 v1 扁平载荷（带 __v 版本键）。
	ShapeFlatV1
	// ShapeEnvelopeV2 下发 v2 JSON 信封（带 v 版本号）。
	ShapeEnvelopeV2
)

// String 返回形态名。
func (s Shape) String() string {
	switch s {
	case ShapeFlatV1:
		return "flat_v1"
	case ShapeEnvelopeV2:
		return "envelope_v2"
	default:
		return "none"
	}
}

// Decision 是协商结果：下发形态、是否附带 legacy 视图/嵌套数据、能否重取。
type Decision struct {
	Shape      Shape  `json:"shape"`
	WithLegacy bool   `json:"with_legacy"`
	WithNested bool   `json:"with_nested"`
	CanRefetch bool   `json:"can_refetch"`
	Reason     string `json:"reason"`
}

// Negotiate 按能力位决定形态。判定顺序：
//  1. 能读 JSON 信封且至少能读一种视图 → v2；能读嵌套 data 就只发 data，
//     只能读 legacy 视图就只发 legacy（两份同时发只是重复体积，没有信息增量）；
//     只声明信封、两种视图都读不了时退回扁平，不发送它读不懂的信封；
//  2. 只能读扁平 → v1 扁平（带 __v）；
//  3. 两者都不会 → 不下发（ShapeNone），退回纯 SSR DOM。
//
// 决策只看 Bits，不看版本号：版本号不同但能力位相同的客户端得到同一下发。
func Negotiate(bits map[Bit]bool) Decision {
	if bits[BitJSONEnvelope] && (bits[BitNestedData] || bits[BitLegacyView]) {
		// 两种视图择一：都声明时优先嵌套 data（新结构本体），不重复携带。
		withNested := bits[BitNestedData]
		withLegacy := bits[BitLegacyView] && !withNested
		return Decision{
			Shape:      ShapeEnvelopeV2,
			WithLegacy: withLegacy,
			WithNested: withNested,
			CanRefetch: bits[BitRefetch],
			Reason:     "客户端声明可解析 v2 信封且至少能读一种视图",
		}
	}
	if bits[BitFlatV1] {
		return Decision{
			Shape:      ShapeFlatV1,
			CanRefetch: bits[BitRefetch],
			Reason:     "客户端仅声明可解析 v1 扁平载荷",
		}
	}
	return Decision{Shape: ShapeNone, Reason: "客户端未声明任何可用形态"}
}
