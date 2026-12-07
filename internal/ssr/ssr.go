// Package ssr 做首屏状态序列化、压缩、缓存键与预热。
package ssr

import (
	"bytes"
	"compress/flate"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"io"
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

// CompressOf 用 flate 压缩序列化后的状态，返回压缩字节数。
// 内联进页面时体积按压缩后计，这是"状态要能压缩"的落点。
func CompressOf(raw string) int {
	if raw == "" {
		return 0
	}
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestSpeed)
	if err != nil {
		return len(raw)
	}
	if _, err := w.Write([]byte(raw)); err != nil {
		return len(raw)
	}
	if err := w.Close(); err != nil {
		return len(raw)
	}
	return buf.Len()
}

// Inline 生成可直接塞进页面的压缩内联串（deflate + base64url），体积按返回串计。
func Inline(s Snapshot) string {
	raw := Encode(s)
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestSpeed)
	if err != nil {
		return ""
	}
	if _, err := w.Write([]byte(raw)); err != nil {
		return ""
	}
	if err := w.Close(); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(buf.Bytes())
}

// Uninline 解回内联串。
func Uninline(blob string) (Snapshot, error) {
	if blob == "" {
		return Snapshot{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(blob)
	if err != nil {
		return nil, model.ErrBadOption
	}
	r := flate.NewReader(bytes.NewReader(b))
	defer r.Close()
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, model.ErrBadOption
	}
	return Decode(string(raw))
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
