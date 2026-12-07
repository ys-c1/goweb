// Package routecache 让首屏缓存跟着路由走：每个路由一份独立缓存。
// 缓存键里必须带路由身份，跨路由命中即事故来源（A 路由拿到 B 路由的首屏状态）。
package routecache

import (
	"strings"

	"goweb/internal/ssr"
)

// Entry 是一份首屏缓存。
type Entry struct {
	Route     string
	Path      string
	Key       string
	State     ssr.Snapshot
	CreatedMS int64 // 写入时刻（毫秒）
}

// Age 返回该条目在 now 时刻的年龄。
func (e Entry) Age(now int64) int64 { return now - e.CreatedMS }

// Cache 是按路由分区的首屏缓存。
type Cache struct {
	ttl int64
	m   map[string]Entry
}

// New 建缓存，ttl<=0 表示不过期。
func New(ttl int64) *Cache { return &Cache{ttl: ttl, m: map[string]Entry{}} }

// Put 写入某路由的首屏缓存；键由路由与状态共同决定。
// 空路由直接拒绝：没有路由身份的缓存无法保证不被别的路由读到。
func (c *Cache) Put(route, path string, state ssr.Snapshot, nowMS int64) (string, bool) {
	route = strings.TrimSpace(route)
	if route == "" {
		return "", false
	}
	key := Key(route, path, state)
	c.m[key] = Entry{Route: route, Path: path, Key: key, State: state, CreatedMS: nowMS}
	return key, true
}

// Get 取某路由的首屏缓存；只查该路由自己的命名空间。
func (c *Cache) Get(route, path string, state ssr.Snapshot, nowMS int64) (Entry, bool) {
	route = strings.TrimSpace(route)
	if route == "" {
		return Entry{}, false
	}
	key := Key(route, path, state)
	e, ok := c.m[key]
	if !ok {
		return Entry{}, false
	}
	if c.ttl > 0 && e.Age(nowMS) > c.ttl {
		delete(c.m, key)
		return Entry{}, false
	}
	return e, true
}

// Key 是带路由前缀的缓存键。
func Key(route, path string, state ssr.Snapshot) string {
	return route + "|" + ssr.CacheKey(path, state)
}

// Routes 返回当前有缓存的路由集合，用于核对是否串用。
func (c *Cache) Routes() []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range c.m {
		if !seen[e.Route] {
			seen[e.Route] = true
			out = append(out, e.Route)
		}
	}
	return out
}
