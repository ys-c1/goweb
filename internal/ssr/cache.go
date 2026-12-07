package ssr

import (
	"sort"
	"sync"
	"time"
)

// CacheOptions 控制 Cache 行为。
type CacheOptions struct {
	TTL time.Duration // 条目默认存活时间，默认 10 分钟
	Now func() time.Time
}

// KeyMeta 记录一个缓存键的版本维度，供键集合清单与按版本失效使用。
type KeyMeta struct {
	Key       string
	Build     Build
	Tier      Tier
	Path      string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Entry 是一条缓存项。
type Entry struct {
	Body string
	Meta KeyMeta
	Hits int64
}

// Cache 是并发安全的首屏 HTML 缓存（进程内参考实现）。
//
// 生产部署可把它换成 Redis/CDN 边缘缓存：键形状与 Key 完全一致，
// 按构建号失效等价于删除前缀 BuildKeyPrefix(build) 匹配的全部键
// （或给键带构建世代、用版本指针切换后整体丢弃旧命名空间）。
// 这里额外维护 build/route 反查索引，使“必须随构建号失效的键集合”
// 可以被精确枚举与删除，而不必全表扫描。
type Cache struct {
	ttl time.Duration
	now func() time.Time

	mu         sync.Mutex
	entries    map[string]*Entry
	buildIndex map[string]map[string]struct{} // build number -> keys
	routeIndex map[string]map[string]struct{} // route version -> keys

	hits   int64
	misses int64
}

// NewCache 用默认选项建缓存。
func NewCache() *Cache { return NewCacheWithOptions(CacheOptions{}) }

// NewCacheWithOptions 建缓存。
func NewCacheWithOptions(o CacheOptions) *Cache {
	ttl := o.TTL
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	return &Cache{
		ttl:        ttl,
		now:        now,
		entries:    make(map[string]*Entry),
		buildIndex: make(map[string]map[string]struct{}),
		routeIndex: make(map[string]map[string]struct{}),
	}
}

// TTL 返回默认 TTL。
func (c *Cache) TTL() time.Duration { return c.ttl }

// Get 取缓存体；过期条目惰性删除并按未命中处理。
func (c *Cache) Get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		c.misses++
		return "", false
	}
	if c.now().After(e.Meta.ExpiresAt) {
		c.removeLocked(key)
		c.misses++
		return "", false
	}
	e.Hits++
	c.hits++
	return e.Body, true
}

// GetSpec 按 KeySpec 计算键并读取。
func (c *Cache) GetSpec(spec KeySpec) (string, bool) { return c.Get(Key(spec)) }

// Set 写入版本化键（键由 Key(spec) 计算），返回实际键。
func (c *Cache) Set(spec KeySpec, body string) string {
	key := Key(spec)
	now := c.now()
	meta := KeyMeta{
		Key:       key,
		Build:     spec.Build,
		Tier:      spec.Tier(),
		Path:      spec.Path,
		CreatedAt: now,
		ExpiresAt: now.Add(c.ttl),
	}
	c.storeLocked(key, body, meta)
	return key
}

// SetKey 写入任意键并附带元数据（消融实验/自定义键策略使用）。
// meta.Key 为空时用 key 填充；meta.ExpiresAt 为零值时按默认 TTL 补齐。
func (c *Cache) SetKey(key, body string, meta KeyMeta) {
	if meta.Key == "" {
		meta.Key = key
	}
	now := c.now()
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = now
	}
	if meta.ExpiresAt.IsZero() {
		meta.ExpiresAt = now.Add(c.ttl)
	}
	c.storeLocked(key, body, meta)
}

// Seed 以指定过期时间播种条目（时间线回放/测试用），同样登记版本索引。
func (c *Cache) Seed(key, body string, meta KeyMeta, expiresAt time.Time) {
	meta.Key = key
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = c.now()
	}
	meta.ExpiresAt = expiresAt
	c.storeLocked(key, body, meta)
}

func (c *Cache) storeLocked(key, body string, meta KeyMeta) {
	c.entries[key] = &Entry{Body: body, Meta: meta}
	if meta.Build.Number != "" {
		c.indexAdd(c.buildIndex, meta.Build.Number, key)
	}
	if meta.Build.RouteVersion != "" {
		c.indexAdd(c.routeIndex, meta.Build.RouteVersion, key)
	}
}

func (c *Cache) indexAdd(idx map[string]map[string]struct{}, bucket, key string) {
	set, ok := idx[bucket]
	if !ok {
		set = make(map[string]struct{})
		idx[bucket] = set
	}
	set[key] = struct{}{}
}

// Delete 删除单个键，返回是否存在。
func (c *Cache) Delete(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[key]; !ok {
		return false
	}
	c.removeLocked(key)
	return true
}

func (c *Cache) removeLocked(key string) {
	e, ok := c.entries[key]
	if !ok {
		return
	}
	delete(c.entries, key)
	if e.Meta.Build.Number != "" {
		c.indexRemove(c.buildIndex, e.Meta.Build.Number, key)
	}
	if e.Meta.Build.RouteVersion != "" {
		c.indexRemove(c.routeIndex, e.Meta.Build.RouteVersion, key)
	}
}

func (c *Cache) indexRemove(idx map[string]map[string]struct{}, bucket, key string) {
	set, ok := idx[bucket]
	if !ok {
		return
	}
	delete(set, key)
	if len(set) == 0 {
		delete(idx, bucket)
	}
}

// InvalidateBuild 删除某构建号下的全部键，返回被删除的键集合（排序）。
// 这就是“必须随构建号失效的键集合”的精确枚举。
func (c *Cache) InvalidateBuild(buildNumber string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.invalidateBucketLocked(c.buildIndex, buildNumber)
}

// InvalidateRoute 删除某路由版本下的全部键，返回被删除的键集合。
func (c *Cache) InvalidateRoute(routeVersion string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.invalidateBucketLocked(c.routeIndex, routeVersion)
}

// InvalidateRelease 删除旧发布版本关联的全部键：构建号或路由版本任一命中即删，
// 去重后排序返回。发布切换时调用它，保证旧文案/旧路由/旧档位的缓存体不可再被命中。
func (c *Cache) InvalidateRelease(from Build) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := make(map[string]struct{})
	for _, k := range c.invalidateBucketLocked(c.buildIndex, from.Number) {
		seen[k] = struct{}{}
	}
	for _, k := range c.invalidateBucketLocked(c.routeIndex, from.RouteVersion) {
		seen[k] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// invalidateBucketLocked 删除索引桶里的键；调用方持锁。
func (c *Cache) invalidateBucketLocked(idx map[string]map[string]struct{}, bucket string) []string {
	set, ok := idx[bucket]
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	for _, k := range keys {
		c.removeLocked(k)
	}
	sort.Strings(keys)
	return keys
}

// Keys 返回当前未过期的全部键（排序）。
func (c *Cache) Keys() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.purgeLocked()
	out := make([]string, 0, len(c.entries))
	for k := range c.entries {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Manifest 返回全部条目的元数据清单（按键排序），用于键集合核对与报告。
func (c *Cache) Manifest() []KeyMeta {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.purgeLocked()
	out := make([]KeyMeta, 0, len(c.entries))
	for _, e := range c.entries {
		out = append(out, e.Meta)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Len 返回条目数（顺带惰性清理过期）。
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.purgeLocked()
	return len(c.entries)
}

// PurgeExpired 清理全部过期条目，返回删除数。
func (c *Cache) PurgeExpired() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.purgeLocked()
}

func (c *Cache) purgeLocked() int {
	now := c.now()
	var dead []string
	for k, e := range c.entries {
		if now.After(e.Meta.ExpiresAt) {
			dead = append(dead, k)
		}
	}
	for _, k := range dead {
		c.removeLocked(k)
	}
	return len(dead)
}

// Stats 是缓存命中统计。
type Stats struct {
	Entries int
	Hits    int64
	Misses  int64
}

// Stats 返回条目数与累计命中/未命中。
func (c *Cache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Stats{Entries: len(c.entries), Hits: c.hits, Misses: c.misses}
}

// GetOrRender 是首屏读路径：命中直接返回缓存体；未命中时用【按设备裁剪后】
// 的快照调用 render 生成 HTML 并写回。render 失败不写缓存。
func (c *Cache) GetOrRender(spec KeySpec, render func(trimmed Snapshot) (string, error)) (string, bool, error) {
	key := Key(spec)
	if body, ok := c.Get(key); ok {
		return body, true, nil
	}
	body, err := render(spec.Trimmed())
	if err != nil {
		return "", false, err
	}
	c.Set(spec, body)
	return body, false, nil
}
