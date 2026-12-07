package ssr

import (
	"errors"
	"strings"
	"testing"
)

func sampleState() State {
	return State{
		"route.path":            "/signup",
		"route.params":          "",
		"session.authenticated": "true",
		"session.user":          "ann",
		"ui.theme":              "light",
		"ui.cta.variant":        "blue",
		"form.signup.values":    "email=ann@example.com",
		"form.signup.errors":    "",
		"ui.locale":             "zh-CN",
		"ui.density":            "comfortable",
		"meta.build":            "b20261207",
	}
}

func TestCompatibilityFieldSetNonEmpty(t *testing.T) {
	fs := CompatibilityFieldSet()
	if len(fs) == 0 {
		t.Fatal("兼容字段集合不能为空")
	}
	for _, f := range fs {
		if f.Path == "" || f.Meaning == "" || f.Strategy == "" {
			t.Fatalf("字段 %+v 缺少必要描述", f)
		}
		if !f.Preserve {
			t.Fatalf("兼容清单字段 %s 必须 Preserve", f.Path)
		}
		if f.Since != VersionLegacy {
			t.Fatalf("兼容清单字段 %s 应来自 v1", f.Path)
		}
	}
}

func TestVersionRequiredForBothShapes(t *testing.T) {
	s := sampleState()
	flat := EncodeFlatVersioned(Flatten(s))
	env, err := EncodeEnvelope(NewEnvelope(s, true, true))
	if err != nil {
		t.Fatal(err)
	}

	if v, err := VersionOf(flat); err != nil || v != VersionLegacy {
		t.Fatalf("扁平载荷应可证明 v=1：v=%d err=%v", v, err)
	}
	if v, err := VersionOf(env); err != nil || v != VersionCurrent {
		t.Fatalf("信封应可证明 v=2：v=%d err=%v", v, err)
	}

	// 无版本号的新结构必须被拒绝，而不是被猜成某个版本。
	if _, err := VersionOf(`{"route":{"path":"/signup"}}`); !errors.Is(err, ErrMissingVersion) {
		t.Fatalf("无 v 信封应返回 ErrMissingVersion，实为 %v", err)
	}
	if _, _, err := DecodeFlatVersioned("route.path=%2Fsignup"); !errors.Is(err, ErrMissingVersion) {
		t.Fatalf("无 __v 扁平应返回 ErrMissingVersion，实为 %v", err)
	}
}

func TestLegacyFieldsSurviveInEnvelope(t *testing.T) {
	s := sampleState()
	env, err := EncodeEnvelope(NewEnvelope(s, true, true))
	if err != nil {
		t.Fatal(err)
	}
	ok, err := verifyFieldSet(s, env)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("legacy 字段应逐字段保留")
	}

	// 删除一个必保字段后校验必须失败，不能静默通过。
	bad := sampleState()
	delete(bad, "ui.cta.variant")
	if err := bad.Validate(); !errors.Is(err, ErrBadPayload) {
		t.Fatalf("缺必保字段应报错，实为 %v", err)
	}
	if _, err := AuditTwoVersions(bad, nil, 100); err == nil {
		t.Fatal("缺必保字段的状态不应通过查验")
	}
}

func TestVersionGate(t *testing.T) {
	env, err := EncodeEnvelope(&Envelope{V: VersionCurrent, Schema: SchemaV2, Data: map[string]any{"a": "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeEnvelope(env); err != nil {
		t.Fatal(err)
	}
	// 只支持 v1 的客户端遇到 v2 必须走版本不支持，而不是硬读。
	if _, err := DecodeEnvelopeSupported(env, VersionLegacy); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("应返回 ErrUnsupportedVersion，实为 %v", err)
	}
	// 编码端不得给旧结构盖当前版本章。
	if _, err := EncodeEnvelope(&Envelope{V: VersionLegacy, Schema: SchemaV1, Data: map[string]any{}}); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("编码端版本不符应报错，实为 %v", err)
	}
}

func TestNegotiateUsesBitsNotVersion(t *testing.T) {
	// 两个客户端版本号完全不同、能力位相同 → 下发形态必须一致。
	a := NewClientInfo("1.0.0", BitFlatV1)
	b := NewClientInfo("9.9.9", BitFlatV1)
	pa, err := Serve(sampleState(), a)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := Serve(sampleState(), b)
	if err != nil {
		t.Fatal(err)
	}
	if pa.Shape != pb.Shape || pa.Version != pb.Version {
		t.Fatalf("能力位相同应同一下发：%v vs %v", pa.Shape, pb.Shape)
	}
	if pa.Shape != ShapeFlatV1 || pa.Version != VersionLegacy {
		t.Fatalf("只认扁平的端应收到 v1 扁平，实为 %v v=%d", pa.Shape, pa.Version)
	}

	// 自报“新版本”但没有任何能力位 → 仍按老端处理，不能只按版本号猜。
	none := FromHeader("v=3.0.0")
	if _, ok := none.Bits[BitJSONEnvelope]; ok {
		t.Fatal("无 bits 声明的端不应获得信封能力")
	}
	if !none.Bits[BitFlatV1] {
		t.Fatal("无 bits 声明的端应按保守的扁平能力位处理")
	}
	p, err := Serve(sampleState(), none)
	if err != nil {
		t.Fatal(err)
	}
	if p.Shape != ShapeFlatV1 {
		t.Fatalf("无能力声明的端不应收到 v2，实为 %v", p.Shape)
	}
}

func TestServeShapesAndRoundTrip(t *testing.T) {
	s := sampleState()
	legacy := NewClientInfo("1.9.0", BitFlatV1)
	modern := NewClientInfo("2.6.0", BitFlatV1, BitJSONEnvelope, BitLegacyView, BitNestedData, BitRefetch)

	pl, err := Serve(s, legacy)
	if err != nil {
		t.Fatal(err)
	}
	v, snap, shape, err := Read(legacy, pl.Body)
	if err != nil || v != VersionLegacy || shape != ShapeFlatV1 {
		t.Fatalf("老端往返失败：v=%d shape=%v err=%v", v, shape, err)
	}
	if snap["ui.cta.variant"] != "blue" {
		t.Fatalf("老端应读到兼容字段，实为 %q", snap["ui.cta.variant"])
	}
	// 老端读 v2 信封必须报错（它没有能力位），而不是碰巧读懂。
	if _, _, _, err := Read(legacy, mustEnvelope(t, s)); err == nil {
		t.Fatal("老端不应能读 v2 信封")
	}

	pm, err := Serve(s, modern)
	if err != nil {
		t.Fatal(err)
	}
	if pm.Shape != ShapeEnvelopeV2 || pm.Version != VersionCurrent {
		t.Fatalf("新端应收到 v2，实为 %v v=%d", pm.Shape, pm.Version)
	}
	if v, snap, shape, err := Read(modern, pm.Body); err != nil || v != VersionCurrent || shape != ShapeEnvelopeV2 {
		t.Fatalf("新端往返失败：v=%d shape=%v err=%v", v, shape, err)
	} else if snap["route.path"] != "/signup" {
		t.Fatalf("新端应能从 legacy 视图读到老字段，实为 %q", snap["route.path"])
	}
}

func mustEnvelope(t *testing.T, s State) string {
	t.Helper()
	raw, err := EncodeEnvelope(NewEnvelope(s, true, true))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestNoCapabilityFallsBackToSSRDOM(t *testing.T) {
	c := NewClientInfo("0.9.0") // 只保留空能力集
	c.Bits = map[Bit]bool{}
	pl, err := Serve(sampleState(), c)
	if !errors.Is(err, ErrUnsupportedClient) {
		t.Fatalf("无能力位应返回 ErrUnsupportedClient，实为 %v", err)
	}
	if pl.Body != "" || pl.Version != 0 {
		t.Fatal("无能力位时不应下发状态")
	}
}

func TestFromHeaderParsing(t *testing.T) {
	c := FromHeader(" v=2.3.0 ; bits=flat_v1,json_envelope,legacy_view,refetch ")
	if c.Version != "2.3.0" {
		t.Fatalf("版本解析错误：%q", c.Version)
	}
	for _, b := range []Bit{BitFlatV1, BitJSONEnvelope, BitLegacyView, BitRefetch} {
		if !c.Bits[b] {
			t.Fatalf("能力位 %s 未解析到", b)
		}
	}
	if c.Bits[BitNestedData] {
		t.Fatal("未声明的能力位不应被置位")
	}
	// 空头 → 保守扁平。
	if c := FromHeader(""); !c.Bits[BitFlatV1] {
		t.Fatal("空头应按扁平能力位处理")
	}
}

func TestAuditTwoVersionsNumbers(t *testing.T) {
	s := sampleState()
	rep, err := AuditTwoVersions(s, nil, 200)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.FieldSetOK {
		t.Fatal("兼容字段集合应完整保留")
	}
	if len(rep.Arms) != 3 {
		t.Fatalf("应有三条臂，实为 %d", len(rep.Arms))
	}
	// 事故臂：老端 19%（不能重取）+ 新端可重取恢复 → 白屏恰为 19%。
	if rep.Arms[0].WhiteScreens != 38 || rep.Arms[0].WhiteScreenRate != 0.19 {
		t.Fatalf("事故臂白屏应为 38/200=19%%，实为 %d/%d", rep.Arms[0].WhiteScreens, rep.Samples)
	}
	// 只带版本不保留老字段、仍一刀切：老端依旧白屏 19%。
	if rep.Arms[1].WhiteScreens != 38 {
		t.Fatalf("仅加版本号不应降低老端白屏：%d", rep.Arms[1].WhiteScreens)
	}
	// 修复臂：按能力位下发 → 0 白屏。
	if rep.Arms[2].WhiteScreens != 0 {
		t.Fatalf("按能力位下发应零白屏，实为 %d", rep.Arms[2].WhiteScreens)
	}
	// 保留上一版字段带来的体积增量必须可量化。
	if rep.EnvelopeMinusIncident <= 0 {
		t.Fatalf("信封相对事故载荷的体积增量应为正（多带 legacy），实为 %d", rep.EnvelopeMinusIncident)
	}
	if rep.EnvelopeMinusIncidentPct <= 0 {
		t.Fatalf("体积增量比例应为正，实为 %v", rep.EnvelopeMinusIncidentPct)
	}
}

func TestInlineRoundTrip(t *testing.T) {
	s := sampleState()
	raw := mustEnvelope(t, s)
	blob, err := InlineState(raw)
	if err != nil {
		t.Fatal(err)
	}
	back, err := UninlineState(blob)
	if err != nil {
		t.Fatal(err)
	}
	if back != raw {
		t.Fatal("内联压缩往返应逐字一致")
	}
}

func TestEnvelopeCannotCloseScript(t *testing.T) {
	s := sampleState()
	s["session.user"] = "x</script><script>alert(1)</script>"
	if _, err := EncodeEnvelope(NewEnvelope(s, true, true)); err != nil {
		t.Fatalf("安全载荷不应被误拒：%v", err)
	}
	raw, _ := EncodeEnvelope(NewEnvelope(s, true, true))
	if strings.Contains(strings.ToLower(raw), "</script") {
		t.Fatal("JSON 编码应转义 </script")
	}
}
