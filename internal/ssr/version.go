package ssr

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
)

// KeySchemaV2 是版本化首屏缓存键的模式标识。
// 键结构本身再演进时递增该常量，新旧键天然不互相命中。
const KeySchemaV2 = "ssr-key-v2"

// Build 是一次发布的版本身份。两个维度都必须进入缓存键：
//
//   - Number：构建号，每次发布唯一且递增。按钮文案、模板、静态资源、
//     数据版本都随构建切换；只按路径+状态做键时，新构建会命中旧构建缓存，
//     于是“按钮还写着上一版文案”。
//   - RouteVersion：SPA 路由表版本。前端路由的模式/参数/守卫/导航变化
//     不一定与构建号同节律（路由清单可能单独发布），必须作为独立维度入键。
type Build struct {
	Number       string // 构建号，如 "20261208.1" / "142"
	RouteVersion string // 路由版本，如 "route-v4"，通常取自 route.Router.Version
}

var versionPartRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Valid 要求两个版本维度非空且字符集可直接放进键的明文段。
func (b Build) Valid() bool {
	return b.Number != "" && b.RouteVersion != "" &&
		versionPartRe.MatchString(b.Number) && versionPartRe.MatchString(b.RouteVersion)
}

// String 返回 "构建号/路由版本"。
func (b Build) String() string { return b.Number + "/" + b.RouteVersion }

// Part 是键材料里的一个具名段。
type Part struct {
	Name  string
	Value string
}

// CanonicalHash 用带长度前缀的确定性编码拼接各段后取 SHA-256，返回 64 位 hex。
// 长度前缀消除 "ab"+"c" 与 "a"+"bc" 之类的拼接歧义；段顺序由调用方固定。
// 生产键与消融对照键共用这一份编码，保证实验对比的是“维度集合”而非编码差异。
func CanonicalHash(parts ...Part) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", KeySchemaV2)
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s=%d:%s;", len(p.Name), p.Name, len(p.Value), p.Value)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// KeySpec 是一次首屏缓存查找/写入的完整键材料。
// Snapshot 传全量状态；Key 会按 Device 的档位先裁剪再摘要，
// 因此同一份全量状态在不同设备档位下得到不同的键与不同的缓存体。
type KeySpec struct {
	Build    Build
	Device   Device
	Path     string
	Snapshot Snapshot
}

// Tier 返回设备档位，零值按桌面档处理。
func (s KeySpec) Tier() Tier {
	if s.Device.Tier == "" {
		return TierDesktop
	}
	return s.Device.Tier
}

// Profile 返回该请求对应的设备裁剪档位。
func (s KeySpec) Profile() Profile { return ProfileFor(s.Tier()) }

// Trimmed 返回按设备档位裁剪后的快照（键摘要与渲染都应使用它）。
func (s KeySpec) Trimmed() Snapshot { return s.Profile().Trim(s.Snapshot) }

// Validate 校验键材料。
func (s KeySpec) Validate() error {
	if !s.Build.Valid() {
		return fmt.Errorf("%w: 构建号与路由版本必须非空且仅含 [A-Za-z0-9._-]", ErrInvalidKeySpec)
	}
	if s.Path == "" {
		return fmt.Errorf("%w: 路径为空", ErrInvalidKeySpec)
	}
	if _, err := NormalizeTier(string(s.Tier())); err != nil {
		return err
	}
	return nil
}

// Key 生成生产环境使用的版本化缓存键：
//
//	ssr:v2:b<build>:r<routeVersion>:d<tier>:p<pathHash12>:h<stateHash16>
//
// 版本维度以明文出现在键里，运维可直接按前缀圈定/删除某构建的键集合
// （如 Redis SCAN MATCH `ssr:v2:b20261208.1:*`）；路径与裁剪后状态只保留摘要，
// 键长恒定且不含转义字符。
func Key(spec KeySpec) string {
	tier := spec.Tier()
	trimmed := ProfileFor(tier).Trim(spec.Snapshot)
	pathHash := CanonicalHash(Part{Name: "path", Value: spec.Path})[:12]
	stateHash := CanonicalHash(
		Part{Name: "schema", Value: KeySchemaV2},
		Part{Name: "build", Value: spec.Build.Number},
		Part{Name: "route", Value: spec.Build.RouteVersion},
		Part{Name: "device", Value: string(tier)},
		Part{Name: "path", Value: spec.Path},
		Part{Name: "state", Value: Encode(trimmed)},
	)[:16]
	return fmt.Sprintf("ssr:v2:b%s:r%s:d%s:p%s:h%s",
		spec.Build.Number, spec.Build.RouteVersion, tier, pathHash, stateHash)
}

// BuildKeyPrefix 返回某构建号下全部键的前缀（路由版本/设备/路径任意）。
// 这就是“必须随构建号失效的键集合”在共享缓存后端上的匹配模式。
func BuildKeyPrefix(buildNumber string) string {
	return "ssr:v2:b" + buildNumber + ":"
}
