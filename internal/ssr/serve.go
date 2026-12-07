// 本文件是 SSR 下发入口：同一份首屏状态，按客户端能力位决定下发形态。
// 关键约束：
//   - 不允许一刀切：不管什么客户端都发同一份新结构，正是白屏事故的成因；
//   - 老端收到带版本号的 v1 扁平载荷，新端收到带版本号的 v2 信封（含 legacy 视图）；
//   - 连扁平都读不了的端，宁可不下发状态、保留服务端渲染的 DOM，也不塞不可读的载荷。
package ssr

import (
	"fmt"
	"strings"
)

// ClientInfo 是请求侧客户端的声明：版本号仅供日志，能力位才参与判定。
type ClientInfo struct {
	Version string       `json:"version"`
	Bits    map[Bit]bool `json:"bits"`
}

// Payload 是一次下发的产物。
type Payload struct {
	// Client 是判定所依据的客户端描述。
	Client ClientInfo `json:"client"`
	// Shape 是实际下发的形态。
	Shape Shape `json:"shape"`
	// Version 是下发的结构版本（0 表示未下发）。
	Version int `json:"version"`
	// Body 是可直接内联进页面的状态串。
	Body string `json:"body"`
	// Decision 记录协商依据，便于审计。
	Decision Decision `json:"decision"`
}

// NewClientInfo 构造客户端描述。
func NewClientInfo(version string, bits ...Bit) ClientInfo {
	m := make(map[Bit]bool, len(bits))
	for _, b := range bits {
		m[b] = true
	}
	return ClientInfo{Version: version, Bits: m}
}

// FromHeader 解析客户端能力声明头。
// 形如 "v=2.3.0;bits=flat_v1,json_envelope,legacy_view,refetch"。
// bits 缺失说明客户端从未实现声明：按“只认扁平”的保守能力位处理，绝不乐观假设它能读 v2；
// 但会记下版本号，供日志与灰度排查。
func FromHeader(raw string) ClientInfo {
	c := ClientInfo{Version: "", Bits: map[Bit]bool{}}
	seenBitsField := false
	for _, part := range splitSemis(raw) {
		kv := splitOnce(part, '=')
		if kv == nil {
			continue
		}
		switch trimSpace(kv[0]) {
		case "v":
			c.Version = trimSpace(kv[1])
		case "bits":
			seenBitsField = true
			for _, b := range splitCommas(kv[1]) {
				if b = trimSpace(b); b != "" {
					c.Bits[Bit(b)] = true
				}
			}
		}
	}
	if !seenBitsField || len(c.Bits) == 0 {
		c.Bits[BitFlatV1] = true
	}
	return c
}

// Serve 按客户端能力位生成下发载荷。s 必须已通过 Validate（必保字段齐全）。
func Serve(s State, c ClientInfo) (Payload, error) {
	d := Negotiate(c.Bits)
	p := Payload{Client: c, Shape: d.Shape, Decision: d}
	switch d.Shape {
	case ShapeEnvelopeV2:
		env, err := EncodeEnvelope(NewEnvelope(s, d.WithNested, d.WithLegacy))
		if err != nil {
			return p, err
		}
		p.Version = VersionCurrent
		p.Body = env
	case ShapeFlatV1:
		p.Version = VersionLegacy
		p.Body = EncodeFlatVersioned(Flatten(s))
	case ShapeNone:
		p.Version = 0
		p.Body = ""
		return p, fmt.Errorf("%w: 客户端能力位 %v", ErrUnsupportedClient, c.Bits)
	default:
		return p, fmt.Errorf("%w: 未知形态 %d", ErrBadPayload, d.Shape)
	}
	return p, nil
}

// Read 按客户端能力位读回状态，供两端共用同一份兼容判定。
// 返回读到的版本、扁平兼容视图（v2 优先取 legacy 视图，否则把嵌套 data 还原成
// 同键扁平视图）、以及实际形态。
// 客户端能力位读不了的形态直接报错——不允许“碰巧能解析”就当成兼容。
func Read(c ClientInfo, raw string) (int, Snapshot, Shape, error) {
	d := Negotiate(c.Bits)
	v, err := VersionOf(raw)
	if err != nil {
		return 0, nil, ShapeNone, err
	}
	if v == VersionCurrent {
		if d.Shape != ShapeEnvelopeV2 {
			return v, nil, ShapeEnvelopeV2, fmt.Errorf("%w: v2 信封需要 %s 能力位", ErrUnsupportedClient, BitJSONEnvelope)
		}
		env, err := DecodeEnvelopeSupported(raw, VersionCurrent)
		if err != nil {
			return 0, nil, ShapeEnvelopeV2, err
		}
		switch {
		case env.Legacy != nil:
			return v, env.Legacy, ShapeEnvelopeV2, nil
		case env.Data != nil:
			// 只发了嵌套视图：还原成同键扁平视图，调用方可按老键读取。
			return v, FlattenNested(env.Data), ShapeEnvelopeV2, nil
		default:
			return v, nil, ShapeEnvelopeV2, nil
		}
	}
	if v == VersionLegacy {
		if d.Shape == ShapeNone {
			return v, nil, ShapeFlatV1, fmt.Errorf("%w: 客户端无可用形态", ErrUnsupportedClient)
		}
		_, snap, err := DecodeFlatVersioned(raw)
		return v, snap, ShapeFlatV1, err
	}
	return v, nil, ShapeNone, fmt.Errorf("%w: v=%d", ErrUnsupportedVersion, v)
}

// ErrUnsupportedClient 表示客户端连扁平载荷都读不了，服务端只能退回纯 SSR DOM。
var ErrUnsupportedClient = fmt.Errorf("ssr: 客户端无可用状态形态")

// 以下为解析能力声明头用的极简字符串工具。
func splitSemis(s string) []string { return strings.Split(s, ";") }

func splitCommas(s string) []string { return strings.Split(s, ",") }

func splitOnce(s string, sep byte) []string {
	i := strings.IndexByte(s, sep)
	if i < 0 {
		return nil
	}
	return []string{s[:i], s[i+1:]}
}

func trimSpace(s string) string { return strings.TrimSpace(s) }
