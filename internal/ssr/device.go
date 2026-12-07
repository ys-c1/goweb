package ssr

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"goweb/internal/model"
)

// ErrInvalidKeySpec 表示缓存键材料不合法。
var ErrInvalidKeySpec = errors.New("SSR 缓存键材料非法")

// Tier 是 SSR 设备档位。同一份首屏状态必须按档位裁剪后再渲染与缓存，
// 不能让手机/平板/桌面共用同一个全量状态与同一份 HTML。
type Tier string

const (
	TierMobile  Tier = "mobile"  // 手机：砍重区块、列表短截断
	TierTablet  Tier = "tablet"  // 平板：保留主要区块、列表中等长度
	TierDesktop Tier = "desktop" // 桌面：全量状态
)

// NormalizeTier 把 UA 解析/配置里的档位写法归一化。
func NormalizeTier(s string) (Tier, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "mobile", "m", "phone", "h5", "wap", "android", "iphone", "ios", "mobile-web":
		return TierMobile, nil
	case "tablet", "pad", "ipad", "android-tablet":
		return TierTablet, nil
	case "desktop", "pc", "web", "default", "":
		return TierDesktop, nil
	default:
		return "", fmt.Errorf("%w: 未知设备档位 %q", model.ErrBadOption, s)
	}
}

// Device 描述一次请求的设备。UA 仅用于 DeviceFromUA 判定，不进入缓存键
// （键只绑定归一化后的档位，否则同一档位的不同 UA 会制造大量等价键）。
type Device struct {
	Tier Tier
	UA   string
}

// DeviceFromUA 按常见 User-Agent 关键字粗分档位；识别不到按桌面处理。
// 生产环境可替换为更完整的设备识别（如 Client Hints / 设备服务），
// 只要最终归一到 Tier 即可。
func DeviceFromUA(ua string) Device {
	low := strings.ToLower(ua)
	switch {
	case strings.Contains(low, "ipad") || strings.Contains(low, "tablet") ||
		(strings.Contains(low, "android") && !strings.Contains(low, "mobile")):
		return Device{Tier: TierTablet, UA: ua}
	case strings.Contains(low, "iphone") || strings.Contains(low, "ipod") ||
		strings.Contains(low, "android") || strings.Contains(low, "mobile") ||
		strings.Contains(low, "windows phone"):
		return Device{Tier: TierMobile, UA: ua}
	default:
		return Device{Tier: TierDesktop, UA: ua}
	}
}

// Profile 是一个设备档位的 SSR 裁剪策略。
type Profile struct {
	Tier  Tier
	Label string
	// MaxListItems 是列表类状态键（值为 JSON 数组）在该档位的最大条数；
	// <=0 表示不截断。
	MaxListItems int
	// DropPrefixes 命中前缀的状态键整体不下发（重区块/桌面专属数据）。
	DropPrefixes []string
	// DropKeys 是精确丢弃的状态键。
	DropKeys []string
}

// listKeySuffixes 约定承载 JSON 数组的状态键后缀。
var listKeySuffixes = []string{".items", ".nodes", ".edges", ".rows", ".cards"}

// profiles 是三档的默认裁剪策略。
//
// 裁剪依据是首屏信息架构的重量分布：图谱/地图/审计事件流这类重区块
// 在手机端直接不下发（客户端也没有对应插槽），列表按档位截断；
// 平板保留图谱摘要但仍丢弃地图瓦片流；桌面全量。
var profiles = map[Tier]Profile{
	TierMobile: {
		Tier:         TierMobile,
		Label:        "手机档：丢弃 graph/map/audit 重区块，列表截断到 5 条",
		MaxListItems: 5,
		DropPrefixes: []string{"graph.", "map.", "audit."},
		DropKeys:     []string{"recommend.wall"},
	},
	TierTablet: {
		Tier:         TierTablet,
		Label:        "平板档：丢弃 map 瓦片流，列表截断到 12 条",
		MaxListItems: 12,
		DropPrefixes: []string{"map."},
		DropKeys:     []string{"audit.events"},
	},
	TierDesktop: {
		Tier:         TierDesktop,
		Label:        "桌面档：全量状态",
		MaxListItems: 1000,
	},
}

// ProfileFor 返回档位策略；未知档位回落桌面全量（键校验阶段通常已拒绝未知值）。
func ProfileFor(t Tier) Profile {
	if p, ok := profiles[t]; ok {
		return p
	}
	return profiles[TierDesktop]
}

// Trim 按策略裁剪快照，返回新 map，不修改入参。
func (p Profile) Trim(s Snapshot) Snapshot {
	out := make(Snapshot, len(s))
	for k, v := range s {
		if p.dropped(k) {
			continue
		}
		if p.isListKey(k) && p.MaxListItems > 0 {
			v = truncateJSONList(v, p.MaxListItems)
		}
		out[k] = v
	}
	return out
}

func (p Profile) dropped(k string) bool {
	for _, dk := range p.DropKeys {
		if k == dk {
			return true
		}
	}
	for _, pre := range p.DropPrefixes {
		if strings.HasPrefix(k, pre) {
			return true
		}
	}
	return false
}

func (p Profile) isListKey(k string) bool {
	for _, suf := range listKeySuffixes {
		if strings.HasSuffix(k, suf) {
			return true
		}
	}
	return false
}

// truncateJSONList 把 JSON 数组字符串截断到 max 条并重新序列化；
// 非数组或解析失败时原样返回（裁剪器不应对非约定值做破坏性处理）。
func truncateJSONList(v string, max int) string {
	var arr []any
	if err := json.Unmarshal([]byte(v), &arr); err != nil || len(arr) <= max {
		return v
	}
	b, err := json.Marshal(arr[:max])
	if err != nil {
		return v
	}
	return string(b)
}

// ListLen 返回 JSON 数组状态值的元素数；非数组返回 -1。测试与报告用。
func ListLen(v string) int {
	var arr []any
	if err := json.Unmarshal([]byte(v), &arr); err != nil {
		return -1
	}
	return len(arr)
}
