package ssr

import (
	"strings"
	"testing"
)

// 只声明 json_envelope、两种视图都读不了：退回扁平，不发读不懂的信封。
func TestEnvelopeWithoutViewFallsBackToFlat(t *testing.T) {
	c := NewClientInfo("2.0.0", BitJSONEnvelope, BitFlatV1)
	p, err := Serve(sampleState(), c)
	if err != nil {
		t.Fatal(err)
	}
	if p.Shape != ShapeFlatV1 {
		t.Fatalf("读不了任何视图的信封端应退回扁平，实为 %v", p.Shape)
	}
}

// 只认 legacy 视图、不认嵌套 data 的混合端：信封只带 legacy，不带重复的 data。
func TestLegacyOnlyView(t *testing.T) {
	c := NewClientInfo("2.1.0", BitJSONEnvelope, BitLegacyView)
	p, err := Serve(sampleState(), c)
	if err != nil {
		t.Fatal(err)
	}
	if p.Decision.WithNested || !p.Decision.WithLegacy {
		t.Fatalf("应只带 legacy 视图：%+v", p.Decision)
	}
	if !strings.Contains(p.Body, `"legacy"`) || strings.Contains(p.Body, `"data"`) {
		t.Fatalf("载荷应只含 legacy：%s", p.Body)
	}
	if _, snap, _, err := Read(c, p.Body); err != nil || snap["route.path"] != "/signup" {
		t.Fatalf("混合端应能从 legacy 视图读回状态：%v", err)
	}
}

// 新建会话对象不得沿调用方 map 别名。
func TestClientInfoDoesNotAliasBits(t *testing.T) {
	bits := []Bit{BitFlatV1}
	c := NewClientInfo("1.0", bits...)
	bits[0] = BitJSONEnvelope
	if c.Bits[BitJSONEnvelope] || !c.Bits[BitFlatV1] {
		t.Fatalf("NewClientInfo 不应与入参共享底层数组：%v", c.Bits)
	}
}

// 编码端必须能证明体版本；伪造 __v 的业务键不得覆盖版本头。
func TestFlatVersionHeaderNotOverridable(t *testing.T) {
	raw := EncodeFlatVersioned(Snapshot{VersionKey: "99", "route.path": "/x"})
	if !strings.HasPrefix(raw, VersionKey+"=1&") {
		t.Fatalf("版本头应固定为 1 且在最前：%s", raw)
	}
	if strings.Count(raw, VersionKey+"=") != 1 {
		t.Fatalf("业务键里的 %s 应被丢弃：%s", VersionKey, raw)
	}
	v, snap, err := DecodeFlatVersioned(raw)
	if err != nil || v != VersionLegacy || snap["route.path"] != "/x" {
		t.Fatalf("往返失败：v=%d snap=%v err=%v", v, snap, err)
	}
}

// 版本猜测对照：按版本号猜会白屏，按能力位不会。
func TestVersionGuessVsCapability(t *testing.T) {
	rep, err := AuditVersionGuess(nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	if rep.WhiteByVersion != 40 || rep.WhiteByCapability != 0 {
		t.Fatalf("按版本号猜应白屏 40/100、按能力位应 0，实为 %d/%d",
			rep.WhiteByVersion, rep.WhiteByCapability)
	}
}
