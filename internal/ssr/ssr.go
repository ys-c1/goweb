// Package ssr 做首屏状态序列化与缓存键、预热。
package ssr

import (
	"crypto/sha1"
	"encoding/hex"
	"net/url"
	"sort"
	"strings"

	"goweb/internal/model"
)

// Snapshot 是首屏状态。
type Snapshot map[string]string

// Encode 按键排序序列化，保证同内容同串。
func Encode(s Snapshot) string {
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(s[k]))
	}
	return strings.Join(parts, "&")
}

// Decode 反序列化。
func Decode(raw string) (Snapshot, error) {
	out := Snapshot{}
	if strings.TrimSpace(raw) == "" {
		return out, nil
	}
	for _, seg := range strings.Split(raw, "&") {
		kv := strings.SplitN(seg, "=", 2)
		if len(kv) != 2 {
			return nil, model.ErrBadOption
		}
		k, err := url.QueryUnescape(kv[0])
		if err != nil {
			return nil, model.ErrBadOption
		}
		v, err := url.QueryUnescape(kv[1])
		if err != nil {
			return nil, model.ErrBadOption
		}
		out[k] = v
	}
	return out, nil
}

// CacheKey 计算缓存键：路径加状态摘要，与键序无关。
func CacheKey(path string, s Snapshot) string {
	h := sha1.New()
	_, _ = h.Write([]byte(path))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(Encode(s)))
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Warm 预热一批路径，返回成功数。
func Warm(paths []string, render func(string) error) int {
	if render == nil {
		return 0
	}
	ok := 0
	for _, p := range paths {
		if err := render(p); err == nil {
			ok++
		}
	}
	return ok
}
