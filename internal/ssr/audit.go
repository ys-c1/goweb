// 本文件做“带版本 / 不带版本”两版首屏状态的摊开核对：
// 白屏占比、必须保留的字段集合、保留前后白屏次数与状态体积差值。
//
// 三条臂（同一份状态、同一批客户端样本）：
//
//	A 事故臂：新结构（嵌套 JSON）+ 不带版本号，一刀切下发。
//	          老端只会扁平解析，拿到 { 开头即失败且不能重取 → 白屏；
//	          新端能读 JSON 但缺版本号，按不可信处理，重取成功才算恢复。
//	B 仅带版本臂：新结构 + 最外层 v，仍一刀切下发，未保留上一版扁平字段。
//	          老端照旧读不了 JSON（版本号救不了不会解析的解析器），白屏不降。
//	C 修复臂：带版本 + 保留上一版字段 + 按客户端能力位分别下发
//	          （老端收 v1 扁平带 __v，新端收 v2 信封带 v 和 legacy 视图）。
//
// 白屏 = 客户端按自己的形态解析失败且无法重取；退回纯 SSR DOM 不算白屏。
package ssr

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
)

// ClientProfile 描述抽样中的一个客户端：名称、占比、能读扁平 / 信封 / 重取。
type ClientProfile struct {
	Name     string  `json:"name"`
	Share    float64 `json:"share"`    // 流量占比，合计为 1
	FlatV1   bool    `json:"flat_v1"`  // 能读 v1 扁平载荷
	Envelope bool    `json:"envelope"` // 能读 v2 JSON 信封
	Refetch  bool    `json:"refetch"`  // 内联状态不可读时可重取
	Version  string  `json:"version"`  // 自报版本，仅用于日志，不参与判定
}

// DefaultProfiles 是查验用的客户端分布：只认扁平且不能重取的老端占 19%，
// 对应线上“白屏占比一成九”；其余 81% 具备信封与重取能力。
func DefaultProfiles() []ClientProfile {
	return []ClientProfile{
		{Name: "legacy-v1", Share: 0.19, FlatV1: true, Envelope: false, Refetch: false, Version: "1.9.0"},
		{Name: "bridge-v2", Share: 0.30, FlatV1: true, Envelope: true, Refetch: true, Version: "2.1.0"},
		{Name: "modern-v2", Share: 0.51, FlatV1: true, Envelope: true, Refetch: true, Version: "2.6.3"},
	}
}

// ClientResult 是单个客户端在三条臂下的核对记录。
type ClientResult struct {
	Name         string  `json:"name"`
	Share        float64 `json:"share"`
	Samples      int     `json:"samples"`
	IncidentBad  int     `json:"incident_white_screens"`
	VersionedBad int     `json:"versioned_only_white_screens"`
	FixedBad     int     `json:"fixed_white_screens"`
	Shape        string  `json:"fixed_shape"`
}

// ArmResult 是一条臂的汇总。
type ArmResult struct {
	Name            string  `json:"name"`
	WhiteScreens    int     `json:"white_screens"`
	WhiteScreenRate float64 `json:"white_screen_rate"`
}

// TwoVersionReport 是“两版摊开”的汇总。
type TwoVersionReport struct {
	Samples int            `json:"samples"`
	Arms    []ArmResult    `json:"arms"`
	Clients []ClientResult `json:"clients"`

	// 体积口径：内联状态按压缩 + base64url 后的字节数计。
	IncidentBytes      int `json:"incident_payload_bytes"`
	IncidentCompressed int `json:"incident_compressed_bytes"`
	FlatBytes          int `json:"flat_payload_bytes"`
	FlatCompressed     int `json:"flat_compressed_bytes"`
	EnvelopeBytes      int `json:"envelope_payload_bytes"`
	EnvelopeCompressed int `json:"envelope_compressed_bytes"`
	// RetainDelta 是“保留上一版字段”让信封相对纯新结构多出的字节。
	EnvelopeMinusIncident           int     `json:"envelope_minus_incident_bytes"`
	EnvelopeMinusIncidentCompressed int     `json:"envelope_minus_incident_compressed_bytes"`
	EnvelopeMinusIncidentPct        float64 `json:"envelope_minus_incident_pct"`
	// ServedMaxBytes / ServedMinBytes 是按能力位实际下发的载荷体积区间：
	// 老端收 v1 扁平（更小），新端收 v2 信封（最大）。
	ServedMaxBytes int `json:"served_max_payload_bytes"`
	ServedMinBytes int `json:"served_min_payload_bytes"`
	// DataOnlyBytes / DataOnlyCompressed 是只带嵌套 data 的信封体积（新端实收）。
	DataOnlyBytes      int `json:"envelope_data_only_bytes"`
	DataOnlyCompressed int `json:"envelope_data_only_compressed_bytes"`

	FieldSet   []FieldSpec `json:"must_preserve_field_set"`
	FieldSetOK bool        `json:"field_set_preserved"`
}

// AuditTwoVersions 用给定客户端分布对同一份状态跑三条臂。
// 样本按占比分配，末档补齐取整差，保证分母恒为 n。
func AuditTwoVersions(s State, profiles []ClientProfile, n int) (*TwoVersionReport, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if n <= 0 {
		n = 200
	}
	if len(profiles) == 0 {
		profiles = DefaultProfiles()
	}
	incident := incidentPayload(s)
	flat := EncodeFlatVersioned(Flatten(s))
	envelope, err := EncodeEnvelope(NewEnvelope(s, true, true))
	if err != nil {
		return nil, err
	}
	fieldSetOK, err := verifyFieldSet(s, envelope)
	if err != nil {
		return nil, err
	}

	rep := &TwoVersionReport{
		Samples:       n,
		FieldSet:      CompatibilityFieldSet(),
		FieldSetOK:    fieldSetOK,
		IncidentBytes: len(incident),
		FlatBytes:     len(flat),
		EnvelopeBytes: len(envelope),
	}
	rep.IncidentCompressed = compressedLenOf(incident)
	rep.FlatCompressed = compressedLenOf(flat)
	rep.EnvelopeCompressed = compressedLenOf(envelope)
	rep.EnvelopeMinusIncident = rep.EnvelopeBytes - rep.IncidentBytes
	rep.EnvelopeMinusIncidentCompressed = rep.EnvelopeCompressed - rep.IncidentCompressed
	rep.EnvelopeMinusIncidentPct = pct(rep.EnvelopeMinusIncident, rep.IncidentBytes)

	dataOnly, err := EncodeEnvelope(NewEnvelope(s, true, false))
	if err != nil {
		return nil, err
	}
	rep.DataOnlyBytes = len(dataOnly)
	rep.DataOnlyCompressed = compressedLenOf(dataOnly)
	rep.ServedMinBytes = len(flat)
	rep.ServedMaxBytes = len(flat)
	if b, err := Serve(s, NewClientInfo("modern", BitJSONEnvelope, BitNestedData)); err == nil {
		rep.ServedMaxBytes = len(b.Body)
	}

	armIncident := ArmResult{Name: "incident_unversioned_new_shape"}
	armVersioned := ArmResult{Name: "versioned_only_one_shape"}
	armFixed := ArmResult{Name: "versioned_retained_per_capability"}

	used := 0
	for i, p := range profiles {
		samples := int(float64(n) * p.Share)
		if i == len(profiles)-1 {
			samples = n - used // 末档吃下取整余数
		}
		used += samples
		cr := ClientResult{Name: p.Name, Share: p.Share, Samples: samples}

		// A：无版本 + 新结构，一刀切。
		if !incidentOK(p) {
			cr.IncidentBad = samples
			armIncident.WhiteScreens += samples
		}

		// B：带版本 + 新结构、但不保留上一版字段，仍一刀切。
		//    老端读不了 JSON，版本号救不了不会解析的解析器 → 白屏不降。
		if !p.Envelope {
			cr.VersionedBad = samples
			armVersioned.WhiteScreens += samples
		}

		// C：带版本 + 保留上一版字段 + 按能力位分别下发。
		d := decideForProfile(p)
		if pl, err := Serve(s, profileClient(p)); err == nil && len(pl.Body) > rep.ServedMaxBytes {
			rep.ServedMaxBytes = len(pl.Body)
		}
		cr.Shape = d.Shape.String()
		if !fixedOK(p, d) {
			cr.FixedBad = samples
			armFixed.WhiteScreens += samples
		}
		rep.Clients = append(rep.Clients, cr)
	}
	armIncident.WhiteScreenRate = pct(armIncident.WhiteScreens, n)
	armVersioned.WhiteScreenRate = pct(armVersioned.WhiteScreens, n)
	armFixed.WhiteScreenRate = pct(armFixed.WhiteScreens, n)
	rep.Arms = []ArmResult{armIncident, armVersioned, armFixed}
	return rep, nil
}

// incidentPayload 模拟事故形态：v2 嵌套 JSON，最外层没有 v。
func incidentPayload(s State) string {
	raw, _ := json.Marshal(s.Nested())
	return string(raw)
}

// incidentOK 判断事故形态下某客户端是否恢复：
// 老端只会扁平解析，遇到 JSON 必失败且不能重取；新端能读 JSON，但缺版本号
// 按不可信处理，必须重取一次；能重取才恢复。
func incidentOK(p ClientProfile) bool {
	if p.Envelope {
		return p.Refetch
	}
	return false
}

// fixedOK 判断按能力位下发后客户端能否恢复（白屏的反面）。
func fixedOK(p ClientProfile, d Decision) bool {
	switch d.Shape {
	case ShapeEnvelopeV2:
		return p.Envelope // 信封里嵌套 data 与 legacy 至少有一份可读
	case ShapeFlatV1:
		return p.FlatV1 // 扁平形态下老端与新端都能读
	case ShapeNone:
		return true // 没有状态可下发：退回纯 SSR DOM，不算白屏
	default:
		return false
	}
}

func decideForProfile(p ClientProfile) Decision {
	return Negotiate(profileClient(p).Bits)
}

func profileClient(p ClientProfile) ClientInfo {
	bits := map[Bit]bool{}
	if p.FlatV1 {
		bits[BitFlatV1] = true
	}
	if p.Envelope {
		bits[BitJSONEnvelope] = true
		bits[BitLegacyView] = true
		bits[BitNestedData] = true
	}
	if p.Refetch {
		bits[BitRefetch] = true
	}
	return ClientInfo{Version: p.Version, Bits: bits}
}

// verifyFieldSet 核对“保留上一版字段”在两种 v2 视图里都成立：
// 嵌套 data 必须携全部兼容字段；附带的 legacy 视图若存在，也必须逐键逐值一致。
func verifyFieldSet(s State, envelope string) (bool, error) {
	env, err := DecodeEnvelope(envelope)
	if err != nil {
		return false, err
	}
	flat := Flatten(s)
	for _, path := range MustPreservePaths() {
		want, ok := flat[path]
		if !ok {
			return false, fmt.Errorf("兼容字段 %s 未进入扁平视图", path)
		}
		// v2 嵌套 data 里同一字段必须存在且值一致（键名按末段）。
		if !nestedHas(env.Data, path, want) {
			return false, fmt.Errorf("兼容字段 %s 在 v2 嵌套视图中缺失或改值", path)
		}
		if env.Legacy == nil {
			continue // 只下发 data 的端，legacy 视图按能力位省略
		}
		got, ok := env.Legacy[path]
		if !ok {
			return false, fmt.Errorf("兼容字段 %s 未进入 legacy 视图", path)
		}
		if got != want {
			return false, fmt.Errorf("兼容字段 %s 在 legacy 视图中被改写：%q -> %q", path, want, got)
		}
	}
	return true, nil
}

func nestedHas(data map[string]any, path, want string) bool {
	segs := splitPath(path)
	cur := data
	for i := 0; i < len(segs)-1; i++ {
		next, ok := cur[segs[i]].(map[string]any)
		if !ok {
			return false
		}
		cur = next
	}
	v, ok := cur[segs[len(segs)-1]]
	if !ok {
		return false
	}
	return fmt.Sprint(v) == want
}

func splitPath(path string) []string {
	out := make([]string, 0, 4)
	start := 0
	for i := 0; i < len(path); i++ {
		if path[i] == '.' {
			out = append(out, path[start:i])
			start = i + 1
		}
	}
	return append(out, path[start:])
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func rawOf(v any) ([]byte, error) {
	switch x := v.(type) {
	case string:
		return []byte(x), nil
	default:
		return json.Marshal(v)
	}
}

// compressedLenOf 返回压缩 + base64url 后的字节数；内联状态按这个口径计体积。
func compressedLenOf(v any) int {
	raw, err := rawOf(v)
	if err != nil {
		return 0
	}
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestSpeed)
	if err != nil {
		return len(raw)
	}
	if _, err := w.Write(raw); err != nil {
		return len(raw)
	}
	if err := w.Close(); err != nil {
		return len(raw)
	}
	return len(base64.RawURLEncoding.EncodeToString(buf.Bytes()))
}

// InlineState 生成可直接塞进页面的压缩内联串，体积口径与报告一致。
func InlineState(v any) (string, error) {
	raw, err := rawOf(v)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestSpeed)
	if err != nil {
		return "", err
	}
	if _, err := w.Write(raw); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf.Bytes()), nil
}

// UninlineState 解压缩内联串。
func UninlineState(blob string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(blob)
	if err != nil {
		return "", err
	}
	r := flate.NewReader(bytes.NewReader(b))
	defer r.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// VersionGuessResult 是“只按版本号猜”与“按能力位判定”的对照结果。
type VersionGuessResult struct {
	Samples           int     `json:"samples"`
	WhiteByVersion    int     `json:"white_by_version_number"`
	WhiteByCapability int     `json:"white_by_capability_bits"`
	RateByVersion     float64 `json:"white_rate_by_version"`
	RateByCapability  float64 `json:"white_rate_by_capability"`
}

// GuessByVersion 模拟“不看能力位、只看自报版本号”的下发：
// 版本号 >= 2 一律发 v2 信封，否则发 v1 扁平。这正是要避免的推断方式。
func GuessByVersion(version string) Shape {
	if versionMajor(version) >= 2 {
		return ShapeEnvelopeV2
	}
	return ShapeFlatV1
}

// versionMajor 取版本号第一段数字；解析失败按 0（保守）。
func versionMajor(v string) int {
	n := 0
	seen := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
			seen = true
			continue
		}
		break
	}
	if !seen {
		return 0
	}
	return n
}

// AuditVersionGuess 对一组“自报版本号与实际能力不符”的客户端，
// 分别按版本号猜、按能力位判定，统计白屏次数。
func AuditVersionGuess(profiles []ClientProfile, n int) (VersionGuessResult, error) {
	if len(profiles) == 0 {
		profiles = VersionMismatchProfiles()
	}
	if n <= 0 {
		n = 100
	}
	rep := VersionGuessResult{Samples: n}
	used := 0
	for i, p := range profiles {
		samples := int(float64(n) * p.Share)
		if i == len(profiles)-1 {
			samples = n - used
		}
		used += samples

		// 按版本号猜：发出去的形态由自报版本决定。
		switch GuessByVersion(p.Version) {
		case ShapeEnvelopeV2:
			if !p.Envelope {
				rep.WhiteByVersion += samples
			}
		case ShapeFlatV1:
			if !p.FlatV1 {
				rep.WhiteByVersion += samples
			}
		}

		// 按能力位：协商后下发，客户端按自己的形态读。
		if !fixedOK(p, decideForProfile(p)) {
			rep.WhiteByCapability += samples
		}
	}
	rep.RateByVersion = pct(rep.WhiteByVersion, n)
	rep.RateByCapability = pct(rep.WhiteByCapability, n)
	return rep, nil
}

// VersionMismatchProfiles 是一组“自报版本号不可信”的客户端：
// 都自称 >= 2.x，但实际能读的形态各不相同。
func VersionMismatchProfiles() []ClientProfile {
	return []ClientProfile{
		{Name: "envelope-ok", Share: 0.60, FlatV1: true, Envelope: true, Refetch: true, Version: "2.2.0"},
		{Name: "flat-only", Share: 0.30, FlatV1: true, Envelope: false, Refetch: true, Version: "2.7.0"},
		{Name: "flat-only-no-refetch", Share: 0.10, FlatV1: true, Envelope: false, Refetch: false, Version: "2.9.0"},
	}
}
