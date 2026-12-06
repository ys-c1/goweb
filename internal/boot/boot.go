// Package boot 解决 SSR 首屏与客户端水合的状态同源问题。
//
// 事故模型：首屏按钮在服务端按服务端状态源渲染为灰色（btn--gray），
// 水合时客户端改用自己的状态源（跨源标志服务 / 本地存储）把按钮染成蓝色
// （btn--blue），用户看到一次灰→蓝闪烁。
//
// 修复契约：
//  1. 只有“直接决定首屏 DOM/CSS”的状态叶子进入 MustShip 集合，
//     由服务端序列化为带版本号的信封，内联进页面（<script type="application/json">），
//     客户端水合前必须复用该快照，不得再用自有来源覆盖关键绑定；
//  2. 信封最外层带 v 版本号；老客户端读到不认识的版本 / 损坏结构时，
//     不信任内联状态，向服务端重取一次（RefetchPath）；
//  3. 重取仍不可读时，保留服务端渲染出的首屏 DOM，不做循环重试。
package boot

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	// Version 是当前序列化结构版本。结构变更（字段增删改、嵌套调整）时必须 +1，
	// 这样持有旧 Version 的客户端会走降级重取而不是误读新结构。
	Version = 1
	// Schema 是信封结构标识，便于日志与抓包辨认。
	Schema = "goweb.boot/v1"
	// TagID 是页面中内联状态标签的 id，必须与 boot.js 保持一致。
	TagID = "__BOOT_STATE__"
	// RuntimePath 是水合运行时脚本的同源分发路径。
	RuntimePath = "/boot.js"
	// RefetchPath 是内联状态不可读时的服务端重取端点。
	RefetchPath = "/api/boot-state"
)

// 版本/载荷错误用哨兵包装，调用方可用 errors.Is 判定降级原因。
var (
	ErrUnsupportedVersion = errors.New("boot: 不支持的状态版本")
	ErrBadPayload         = errors.New("boot: 状态载荷结构非法")
	ErrScriptNotFound     = errors.New("boot: 页面中未找到内联状态标签")
)

var (
	reBootTag = regexp.MustCompile(
		`<script\b[^>]*\bid=["']` + regexp.QuoteMeta(TagID) + `["'][^>]*>([\s\S]*?)</script\s*>`,
	)
	reBodyClose = regexp.MustCompile(`(?i)</body\s*>`)
)

// Envelope 是随首屏下发的版本化状态信封。
// V 放在最外层且为必填：旧客户端先看版本，不匹配就不碰 Data。
type Envelope struct {
	V      int            `json:"v"`
	Schema string         `json:"schema"`
	Data   map[string]any `json:"data"`
}

// NewEnvelope 用当前版本构造信封，并复制 data 以免调用方后续改写别名。
func NewEnvelope(data map[string]any) *Envelope {
	cp := make(map[string]any, len(data))
	for k, v := range data {
		cp[k] = v
	}
	if cp == nil {
		cp = map[string]any{}
	}
	return &Envelope{V: Version, Schema: Schema, Data: cp}
}

// Encode 把信封序列化为可安全内联进 <script> 的 JSON。
// encoding/json 默认转义 <、>、& 与 U+2028/2029，因此载荷里不会出现
// 可闭合 <script> 的字面量 </script>；这里再做一次防御性检查。
func Encode(env *Envelope) ([]byte, error) {
	if env == nil {
		return nil, fmt.Errorf("%w: 信封为空", ErrBadPayload)
	}
	if env.V != Version {
		return nil, fmt.Errorf("%w: 编码端版本=%d 当前=%d", ErrUnsupportedVersion, env.V, Version)
	}
	if env.Data == nil {
		return nil, fmt.Errorf("%w: data 为空", ErrBadPayload)
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("boot: 序列化失败: %w", err)
	}
	if strings.Contains(strings.ToLower(string(raw)), "</script") {
		return nil, fmt.Errorf("%w: 载荷含未转义的 script 闭合序列", ErrBadPayload)
	}
	return raw, nil
}

// Decode 解析内联/重取到的信封，并执行版本门控。
// 版本不匹配（典型：新服务端发 v2，老客户端只认得 v1）返回 ErrUnsupportedVersion；
// JSON 损坏或 data 不是对象返回 ErrBadPayload。两类错误都触发一次服务端重取。
func Decode(raw []byte) (*Envelope, error) {
	return DecodeSupported(raw, Version)
}

// DecodeSupported 用指定的受支持版本集合解码，主要供多版本协商与测试使用。
func DecodeSupported(raw []byte, supported ...int) (*Envelope, error) {
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("%w: JSON 解析失败: %v", ErrBadPayload, err)
	}
	if env.V == 0 {
		return nil, fmt.Errorf("%w: 缺少版本号 v", ErrBadPayload)
	}
	ok := false
	for _, v := range supported {
		if env.V == v {
			ok = true
			break
		}
	}
	if !ok {
		return nil, fmt.Errorf("%w: 载荷 v=%d，本客户端支持 %v", ErrUnsupportedVersion, env.V, supported)
	}
	if env.Schema != "" && env.Schema != Schema && env.V == Version {
		// 同版本但结构标识不符，视为结构未知，交给降级。
		return nil, fmt.Errorf("%w: schema=%q 不是 %s", ErrBadPayload, env.Schema, Schema)
	}
	if env.Data == nil {
		return nil, fmt.Errorf("%w: data 不是对象", ErrBadPayload)
	}
	return &env, nil
}

// ScriptTag 生成内联状态标签：<script id="__BOOT_STATE__" type="application/json">...</script>。
func ScriptTag(env *Envelope) (string, error) {
	raw, err := Encode(env)
	if err != nil {
		return "", err
	}
	return `<script id="` + TagID + `" type="application/json">` + string(raw) + `</script>`, nil
}

// RuntimeScriptTag 生成水合运行时的同源引用标签。
func RuntimeScriptTag() string {
	return `<script src="` + RuntimePath + `" defer></script>`
}

// ExtractTag 从渲染后的 HTML 中取出内联状态标签的 JSON 原文。
// 供服务端测试与审计核对“状态确实随首屏下发且可往返解析”。
func ExtractTag(html string) ([]byte, error) {
	m := reBootTag.FindStringSubmatch(html)
	if m == nil {
		return nil, ErrScriptNotFound
	}
	return []byte(m[1]), nil
}

// MustExtractTag 是 ExtractTag 的测试/演示辅助版本，失败直接 panic。
func MustExtractTag(html string) []byte {
	raw, err := ExtractTag(html)
	if err != nil {
		panic(err)
	}
	return raw
}

// InjectBeforeBody 把若干 HTML 片段插到 </body> 之前；没有闭合标签则追加到文末。
// 使用字面量替换，避免片段里的 $ 被当作正则替换引用。
func InjectBeforeBody(html string, fragments ...string) string {
	join := strings.Join(fragments, "")
	if reBodyClose.MatchString(html) {
		return reBodyClose.ReplaceAllLiteralString(html, join+"</body>")
	}
	return html + join
}

// GetPath 按点分路径读取嵌套 map，例如 "ui.cta.variant"。
func GetPath(m map[string]any, path string) (any, bool) {
	cur := m
	parts := strings.Split(path, ".")
	for i, p := range parts {
		v, ok := cur[p]
		if !ok {
			return nil, false
		}
		if i == len(parts)-1 {
			return v, true
		}
		next, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		cur = next
	}
	return nil, false
}

// SetPath 按点分路径写入嵌套 map，中间缺层自动创建。
func SetPath(m map[string]any, path string, v any) {
	parts := strings.Split(path, ".")
	cur := m
	for i, p := range parts {
		if i == len(parts)-1 {
			cur[p] = v
			return
		}
		next, ok := cur[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[p] = next
		}
		cur = next
	}
}

// CTAClass 是“按钮变体 -> 首屏 class”的唯一纯投影函数。
// 服务端拼按钮 HTML 与信封里的 ui.cta.variant 必须来自同一个值，
// 这样首屏 class 与内联状态在构造上就不可能不一致。
func CTAClass(variant string) string {
	switch variant {
	case "blue":
		return "btn btn--blue"
	case "gray":
		fallthrough
	default:
		return "btn btn--gray"
	}
}

// CTABindMap 给出 JS data-bind-map 使用的变体到 class 的映射，
// 与 CTAClass 保持同一组取值。
func CTABindMap() map[string]string {
	return map[string]string{"gray": "btn--gray", "blue": "btn--blue"}
}
