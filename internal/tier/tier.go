// Package tier 描述投放端与屏幕档位，以及各档的首屏预算。
package tier

import "fmt"

// Platform 是投放端。
type Platform string

const (
	Web  Platform = "web"
	Mini Platform = "mini"
)

// Device 是屏幕档位。
type Device string

const (
	Large Device = "large"
	Small Device = "small"
)

// Profile 是端与屏的组合。
type Profile struct {
	Platform Platform
	Device   Device
}

func (p Profile) String() string { return string(p.Platform) + "/" + string(p.Device) }

// Interaction 是首屏之外、用户交互时才触发的动作。
type Interaction string

const (
	LoadSelectors Interaction = "load-selectors" // 展开下拉框时取枚举
	LoadDetail    Interaction = "load-detail"    // 点击商品时取详情
	LoadMore      Interaction = "load-more"      // 滚动到底时取下一页
)

// ActionList 是某档首屏允许挂载的交互动作清单。
type ActionList []Interaction

// Actions 按端分档给首屏动作：小程序端能力与预算都更窄，只挂最低限度。
func Actions(p Profile) ActionList {
	switch p.Platform {
	case Web:
		if p.Device == Large {
			return ActionList{LoadSelectors, LoadDetail, LoadMore}
		}
		return ActionList{LoadSelectors, LoadMore}
	case Mini:
		// 小程序端首屏不挂下拉加载，筛选直接走原生 picker 首页内置。
		return ActionList{LoadDetail}
	}
	return nil
}

// Policy 是某档的首屏预算。
// MaxFields 限制可选字段数（必需字段不参与裁剪）；
// MaxRows 限制首屏内联的行数；
// MaxInlineBytes 限制压缩后内联状态体积（按 base64 后的页面内串计）。
type Policy struct {
	Profile        Profile
	MaxFields      int
	MaxRows        int
	MaxInlineBytes int
}

// Defaults 返回分档表。同一屏幕下小程序端比 Web 端更窄；同一端下小屏比大屏更窄。
func Defaults() []Policy {
	return []Policy{
		{Profile: Profile{Web, Large}, MaxFields: 6, MaxRows: 100, MaxInlineBytes: 8 << 10},
		{Profile: Profile{Web, Small}, MaxFields: 4, MaxRows: 60, MaxInlineBytes: 4 << 10},
		{Profile: Profile{Mini, Large}, MaxFields: 3, MaxRows: 40, MaxInlineBytes: 2 << 10},
		{Profile: Profile{Mini, Small}, MaxFields: 1, MaxRows: 20, MaxInlineBytes: 1 << 10},
	}
}

// Lookup 按档位查预算。
func Lookup(p Profile) (Policy, bool) {
	for _, pol := range Defaults() {
		if pol.Profile == p {
			return pol, true
		}
	}
	return Policy{}, false
}

// Validate 检查预算是否合理。
func (p Policy) Validate() error {
	if p.MaxFields <= 0 || p.MaxRows <= 0 || p.MaxInlineBytes <= 0 {
		return fmt.Errorf("档位 %s 预算非法：MaxFields=%d MaxRows=%d MaxInlineBytes=%d",
			p.Profile, p.MaxFields, p.MaxRows, p.MaxInlineBytes)
	}
	return nil
}
