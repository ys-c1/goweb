package order

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
)

// CacheKeyPrefix 是缓存键前缀，便于在共享缓存命名空间里识别订单详情键。
const CacheKeyPrefix = "order:detail:"

// HashKeyLen 是新算法键的固定长度：前缀 13 字节 + SHA-256 十六进制 64 字符。
const HashKeyLen = len(CacheKeyPrefix) + 64

// CacheKey 把【规范化的编码后路径】映射成定长缓存键。
//
// 算法演进的原因：修复按段编码后，含分隔符的订单号会让路径变长
// （每个 '/' 从 1 字节变成 %2F 3 字节，净增 2 字节），且键里出现
// '%' 等转义字符。若继续用整条路径当键：
//   - 键长随订单号内分隔符数量无界增长，可能顶到下游缓存的键长上限；
//   - 同一订单的不同路径写法可能产生多个键；
//   - 键字符集含保留符号，不利于部分缓存后端。
//
// 换成 SHA-256 摘要后键长恒定（HashKeyLen），字符集只剩 [0-9a-f:]，
// 且同一规范路径恒定映射同一键；碰撞概率可忽略（语料测试要求零碰撞）。
func CacheKey(canonicalEncodedPath string) string {
	sum := sha256.Sum256([]byte(canonicalEncodedPath))
	return CacheKeyPrefix + hex.EncodeToString(sum[:])
}

// Cache 是并发安全的订单详情缓存（键为 CacheKey 的结果）。
// 这里只负责“键算法 + 存取”，TTL/淘汰可由外层包装。
type Cache struct {
	mu sync.Mutex
	m  map[string]string
}

// NewCache 建空缓存。
func NewCache() *Cache { return &Cache{m: make(map[string]string)} }

// key 统一走哈希算法，调用方传入的是规范化编码路径。
func (c *Cache) key(canonicalPath string) string { return CacheKey(canonicalPath) }

// Get 按规范路径取缓存值；第二个返回值表示是否命中。
func (c *Cache) Get(canonicalPath string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[c.key(canonicalPath)]
	return v, ok
}

// Set 按规范路径写缓存。
func (c *Cache) Set(canonicalPath, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[c.key(canonicalPath)] = value
}

// Delete 删一个键。
func (c *Cache) Delete(canonicalPath string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, c.key(canonicalPath))
}

// Len 返回缓存条目数。
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}
