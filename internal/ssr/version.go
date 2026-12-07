// 本文件给首屏状态加版本信封：v1 扁平键值（老客户端唯一能读的形态）
// 与 v2 JSON 信封（带 v 版本号，可携带嵌套 data 与 legacy 兼容视图）并存。
//
// 事故形态：结构升级后服务端直接输出嵌套 JSON 且不带版本号，老客户端仍按
// “&/=”扁平解析，解析失败后整页白屏。版本号是客户端判断“要不要碰这份状态”
// 的第一道门：没有版本号的状态一律不可信。
package ssr

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	// VersionLegacy 是扁平键值格式的结构版本（v1）。
	VersionLegacy = 1
	// VersionCurrent 是当前 JSON 信封的结构版本（v2）。
	VersionCurrent = 2
	// SchemaV1 / SchemaV2 是两种载荷的结构标识，便于日志与抓包辨认。
	SchemaV1 = "goweb.state/v1"
	SchemaV2 = "goweb.state/v2"
	// TagID 是页面中内联状态标签的 id。
	TagID = "__BOOT_STATE__"
	// VersionKey 是 v1 扁平载荷里的版本键。它排在最前，老客户端按普通键读取
	// （未知键会被忽略），因此降级下发也始终“可证明带版本号”。
	VersionKey = "__v"
)

var (
	// ErrMissingVersion 表示载荷里找不到版本号——不论结构新旧，均不可信。
	ErrMissingVersion = errors.New("ssr: 状态缺少版本号")
	// ErrUnsupportedVersion 表示版本号存在但本端不认识。
	ErrUnsupportedVersion = errors.New("ssr: 不支持的状态版本")
	// ErrBadPayload 表示版本号之外的载荷结构非法。
	ErrBadPayload = errors.New("ssr: 状态载荷结构非法")
)

// Envelope 是 v2 首屏状态信封。V 放在最外层且必填：
// 客户端先校验 V，不匹配就不碰 Data / Legacy。
//
// Data 是 v2 嵌套视图（新客户端按分组读取）；
// Legacy 是 v1 扁平字段的兼容副本（只会解析扁平叶子的客户端读取）。
// 两者按客户端能力位择一下发，不要求同时出现。
type Envelope struct {
	V      int            `json:"v"`
	Schema string         `json:"schema"`
	Data   map[string]any `json:"data,omitempty"`
	Legacy Snapshot       `json:"legacy,omitempty"`
}

// NewEnvelope 按当前版本构造信封。includeData / includeLegacy 决定携带哪一视图。
func NewEnvelope(st State, includeData, includeLegacy bool) *Envelope {
	env := &Envelope{V: VersionCurrent, Schema: SchemaV2}
	if includeData {
		env.Data = st.Nested()
	}
	if includeLegacy {
		env.Legacy = Flatten(st)
	}
	return env
}

// EncodeEnvelope 把信封序列化为可安全内联进 <script> 的 JSON。
// 编码端只允许当前版本，避免“手里拿着 v1 却盖 v2 章”。
func EncodeEnvelope(env *Envelope) (string, error) {
	if env == nil {
		return "", fmt.Errorf("%w: 信封为空", ErrBadPayload)
	}
	if env.V != VersionCurrent {
		return "", fmt.Errorf("%w: 编码端版本=%d 当前=%d", ErrUnsupportedVersion, env.V, VersionCurrent)
	}
	if env.Data == nil && env.Legacy == nil {
		return "", fmt.Errorf("%w: data 与 legacy 均为空", ErrBadPayload)
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return "", fmt.Errorf("%w: 序列化失败: %v", ErrBadPayload, err)
	}
	if strings.Contains(strings.ToLower(string(raw)), "</script") {
		return "", fmt.Errorf("%w: 载荷含未转义的 script 闭合序列", ErrBadPayload)
	}
	return string(raw), nil
}

// DecodeEnvelope 解析信封并执行版本门控。
// 默认只接受当前版本；多版本场景用 DecodeEnvelopeSupported。
func DecodeEnvelope(raw string) (*Envelope, error) {
	return DecodeEnvelopeSupported(raw, VersionCurrent)
}

// DecodeEnvelopeSupported 用显式的受支持版本集合解码，供多版本协商与测试使用。
func DecodeEnvelopeSupported(raw string, supported ...int) (*Envelope, error) {
	var env Envelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return nil, fmt.Errorf("%w: JSON 解析失败: %v", ErrBadPayload, err)
	}
	if env.V == 0 {
		return nil, fmt.Errorf("%w: 缺少最外层 v", ErrMissingVersion)
	}
	ok := false
	for _, v := range supported {
		if env.V == v {
			ok = true
			break
		}
	}
	if !ok {
		return nil, fmt.Errorf("%w: 载荷 v=%d，本端支持 %v", ErrUnsupportedVersion, env.V, supported)
	}
	if env.Data == nil && env.Legacy == nil {
		return nil, fmt.Errorf("%w: v=%d 但 data 与 legacy 均为空", ErrBadPayload, env.V)
	}
	return &env, nil
}

// EncodeFlatVersioned 生成带版本号的 v1 扁平载荷。
// 老客户端不认得 __v 也会当成普通键忽略，不会因此白屏；
// 新端则可以用 VersionOf 证明“这份状态属于哪一版”。
// 调用方自带的 __v 键会被丢弃，避免与版本头冲突后造成“版本号可被业务覆盖”。
func EncodeFlatVersioned(s Snapshot) string {
	clean := make(Snapshot, len(s))
	for k, v := range s {
		if k == VersionKey {
			continue
		}
		clean[k] = v
	}
	body := Encode(clean)
	if body == "" {
		return VersionKey + "=1"
	}
	return VersionKey + "=1&" + body
}

// DecodeFlatVersioned 解析 v1 扁平载荷并剥离 __v 键。
// 无 __v 的旧载荷返回 ErrMissingVersion（v1 之外的结构必须有版本）。
func DecodeFlatVersioned(raw string) (int, Snapshot, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, Snapshot{}, fmt.Errorf("%w: 空载荷", ErrMissingVersion)
	}
	if strings.HasPrefix(raw, "{") {
		return 0, nil, fmt.Errorf("%w: 扁平解析器读到 JSON", ErrBadPayload)
	}
	version := 0
	out := Snapshot{}
	for _, seg := range strings.Split(raw, "&") {
		kv := strings.SplitN(seg, "=", 2)
		if len(kv) != 2 {
			return 0, nil, fmt.Errorf("%w: 段 %q 缺等号", ErrBadPayload, seg)
		}
		k, err := unescape(kv[0])
		if err != nil {
			return 0, nil, fmt.Errorf("%w: 键解码失败", ErrBadPayload)
		}
		v, err := unescape(kv[1])
		if err != nil {
			return 0, nil, fmt.Errorf("%w: 值解码失败", ErrBadPayload)
		}
		if k == VersionKey {
			if v != "1" {
				return 0, nil, fmt.Errorf("%w: 扁平载荷版本=%q", ErrUnsupportedVersion, v)
			}
			version = VersionLegacy
			continue
		}
		out[k] = v
	}
	if version == 0 {
		return 0, nil, fmt.Errorf("%w: 扁平载荷缺少 %s", ErrMissingVersion, VersionKey)
	}
	return version, out, nil
}

// VersionOf 只读最外层版本号，不解析内容。用于“先看版本再决定是否碰状态”。
func VersionOf(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("%w: 空载荷", ErrMissingVersion)
	}
	if strings.HasPrefix(raw, "{") {
		var head struct {
			V int `json:"v"`
		}
		if err := json.Unmarshal([]byte(raw), &head); err != nil {
			return 0, fmt.Errorf("%w: JSON 头解析失败: %v", ErrBadPayload, err)
		}
		if head.V == 0 {
			return 0, fmt.Errorf("%w: 信封缺少最外层 v", ErrMissingVersion)
		}
		return head.V, nil
	}
	_, _, err := DecodeFlatVersioned(raw)
	if err != nil {
		return 0, err
	}
	return VersionLegacy, nil
}
