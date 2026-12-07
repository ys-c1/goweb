// 本文件定义首屏状态的结构升级契约：v1 扁平叶子字段的兼容清单，
// 以及 v2 新增字段的缺省迁移。升级不得删改 v1 字段（json 名与语义都不变），
// 只能在末尾追加；v2 只新增分组与字段，不搬走老字段。
package ssr

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// FieldSpec 描述一个首屏状态字段的兼容契约。
type FieldSpec struct {
	// Path 是点分路径，也是 v1 扁平载荷里的键名。
	Path string `json:"path"`
	// Since 该字段最早出现的结构版本。
	Since int `json:"since"`
	// Required 缺失是否影响首屏渲染（缺失按空值安全降级，但不得改名/改型）。
	Required bool `json:"required"`
	// Preserve 兼容期内是否必须原样保留（键名、类型、语义）。
	Preserve bool `json:"preserve"`
	// Strategy 老版本缺省/新版本缺失时的处理策略。
	Strategy string `json:"strategy"`
	// Meaning 字段含义。
	Meaning string `json:"meaning"`
}

// CompatibilityFieldSet 返回“必须兼容保留的字段集合”。
//
// 这是结构升级的兼容红线：v1 客户端只认这些扁平叶子，键名与语义不得变更。
// v2 信封的 data 与 legacy 都必须完整携带它们；报告与 README 的字段表以本清单为准。
func CompatibilityFieldSet() []FieldSpec {
	return []FieldSpec{
		{Path: "route.path", Since: VersionLegacy, Required: true, Preserve: true,
			Strategy: "缺失按当前请求路径补齐，不得改名", Meaning: "首屏路由路径，决定渲染哪一页。"},
		{Path: "route.params", Since: VersionLegacy, Required: false, Preserve: true,
			Strategy: "缺失按空对象；值仍以扁平字符串保留", Meaning: "动态路由参数，决定详情页数据。"},
		{Path: "session.authenticated", Since: VersionLegacy, Required: true, Preserve: true,
			Strategy: "缺失按 false", Meaning: "登录态，决定导航与页头结构。"},
		{Path: "session.user", Since: VersionLegacy, Required: false, Preserve: true,
			Strategy: "缺失按空串", Meaning: "当前用户名，首屏页头直接展示。"},
		{Path: "ui.theme", Since: VersionLegacy, Required: true, Preserve: true,
			Strategy: "缺省按 light", Meaning: "主题名，写入 <html data-theme> 决定首屏 CSS。"},
		{Path: "ui.cta.variant", Since: VersionLegacy, Required: true, Preserve: true,
			Strategy: "缺省按 gray（安全降级）", Meaning: "主按钮变体（gray/blue），历史闪烁源。"},
		{Path: "form.signup.values", Since: VersionLegacy, Required: false, Preserve: true,
			Strategy: "缺失按空对象；不得由嵌套对象改回其它类型", Meaning: "注册表单回填值。"},
		{Path: "form.signup.errors", Since: VersionLegacy, Required: false, Preserve: true,
			Strategy: "缺失按空对象", Meaning: "注册表单错误文案，首屏直接渲染。"},
	}
}

// AddedFieldSet 返回 v2 新增字段；它们对老客户端无意义，不下发给仅有 v1 能力位的端。
func AddedFieldSet() []FieldSpec {
	return []FieldSpec{
		{Path: "ui.locale", Since: VersionCurrent, Required: false, Preserve: true,
			Strategy: "老客户端缺省按 zh-CN；新客户端缺省同左", Meaning: "界面语言。"},
		{Path: "ui.density", Since: VersionCurrent, Required: false, Preserve: true,
			Strategy: "缺省按 comfortable", Meaning: "列表密度档位。"},
		{Path: "meta.build", Since: VersionCurrent, Required: false, Preserve: true,
			Strategy: "缺省按 dev", Meaning: "服务端构建号，用于排查与缓存失效。"},
	}
}

// MustPreservePaths 返回兼容清单里所有受保护路径。
func MustPreservePaths() []string {
	fs := CompatibilityFieldSet()
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		if f.Preserve {
			out = append(out, f.Path)
		}
	}
	return out
}

// State 是首屏状态的全部叶子，键为点分路径（与 v1 扁平键一一对应）。
type State map[string]string

// Validate 检查兼容必保字段是否齐全；缺 Required 字段直接报错，
// 缺可选字段不做拦截（由 Flatten 补缺省）。
func (s State) Validate() error {
	for _, f := range CompatibilityFieldSet() {
		if !f.Required {
			continue
		}
		if _, ok := s[f.Path]; !ok {
			return fmt.Errorf("%w: 首屏状态缺少必保字段 %s", ErrBadPayload, f.Path)
		}
	}
	return nil
}

// flattenDefaults 是兼容清单的缺省值；只用于 Flatten 补齐，不用于伪造业务数据。
var flattenDefaults = map[string]string{
	"route.path":            "/",
	"route.params":          "",
	"session.authenticated": "false",
	"session.user":          "",
	"ui.theme":              "light",
	"ui.cta.variant":        "gray",
	"form.signup.values":    "",
	"form.signup.errors":    "",
	"ui.locale":             "zh-CN",
	"ui.density":            "comfortable",
	"meta.build":            "dev",
}

// Flatten 返回 v1 兼容视图：只含兼容清单里的叶子（另加已存在的 v2 字段），
// 缺省字段按 flattenDefaults 补齐。键与 v1 完全一致，老客户端可直接读。
func Flatten(s State) Snapshot {
	out := Snapshot{}
	for _, f := range CompatibilityFieldSet() {
		if v, ok := s[f.Path]; ok {
			out[f.Path] = v
			continue
		}
		if d, ok := flattenDefaults[f.Path]; ok {
			out[f.Path] = d
		}
	}
	// 保留调用方额外携带、但已登记的 v2 字段，不改变 v1 键名。
	for _, f := range AddedFieldSet() {
		if v, ok := s[f.Path]; ok {
			out[f.Path] = v
		}
	}
	return out
}

// LegacyView 返回只含兼容清单叶子的 v1 视图（不下发 v2 新增字段）。
func LegacyView(s State) Snapshot {
	out := Snapshot{}
	for _, f := range CompatibilityFieldSet() {
		if v, ok := s[f.Path]; ok {
			out[f.Path] = v
		} else if d, ok := flattenDefaults[f.Path]; ok {
			out[f.Path] = d
		}
	}
	return out
}

// Nested 返回 v2 嵌套视图：按点分路径逐层建 map，末段为字符串叶子。
// 兼容字段与新增字段都在这里，保证“v2 保留上一版字段”可被结构核对。
func (s State) Nested() map[string]any {
	root := map[string]any{}
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		segs := strings.Split(k, ".")
		cur := root
		for i := 0; i < len(segs)-1; i++ {
			next, ok := cur[segs[i]].(map[string]any)
			if !ok {
				next = map[string]any{}
				cur[segs[i]] = next
			}
			cur = next
		}
		cur[segs[len(segs)-1]] = s[k]
	}
	return root
}

// ReadFlat 从 v1 扁平视图按键取值。
func ReadFlat(s Snapshot, path string) (string, bool) {
	v, ok := s[path]
	return v, ok
}

// unescape 是 v1 扁平解析的解码步，独立出来便于版本解析复用。
func unescape(s string) (string, error) { return url.QueryUnescape(s) }

// escape 是 v1 扁平序列化的编码步。
func escape(s string) string { return url.QueryEscape(s) }

// FlattenNested 把 v2 嵌套视图还原成点分扁平键值，供只需要扁平读法的调用方复用。
// 只展平字符串叶子；空 map 与 nil 忽略。键名与 v1 扁平键一致。
func FlattenNested(data map[string]any) Snapshot {
	out := Snapshot{}
	var walk func(prefix string, m map[string]any)
	walk = func(prefix string, m map[string]any) {
		for k, v := range m {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			switch x := v.(type) {
			case map[string]any:
				walk(key, x)
			case nil:
				// 忽略
			case string:
				out[key] = x
			default:
				out[key] = fmt.Sprint(x)
			}
		}
	}
	walk("", data)
	return out
}
