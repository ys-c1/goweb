// Package draft 是按 会话+页面 键控的表单草稿表。
// 草稿只负责暂存原始输入值；恢复时是否可信、要不要重跑校验，由 api 层决定。
package draft

import "sync"

// Store 存草稿。
type Store struct {
	mu sync.Mutex
	m  map[string]map[string]string
}

// New 建草稿表。
func New() *Store { return &Store{m: map[string]map[string]string{}} }

// Key 拼草稿键：同一会话在不同页面的草稿互不覆盖。
func Key(sessionID, page string) string { return sessionID + ":" + page }

// Save 覆盖写入一份草稿（存的是拷贝，避免调用方后续改 map 影响存根）。
func (s *Store) Save(key string, vals map[string]string) {
	cp := make(map[string]string, len(vals))
	for k, v := range vals {
		cp[k] = v
	}
	s.mu.Lock()
	s.m[key] = cp
	s.mu.Unlock()
}

// Get 取草稿；不存在返回 ok=false。返回拷贝，调用方改动不影响存根。
func (s *Store) Get(key string) (map[string]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.m[key]
	if !ok {
		return nil, false
	}
	cp := make(map[string]string, len(d))
	for k, v := range d {
		cp[k] = v
	}
	return cp, true
}

// Drop 在提交成功后删除草稿，避免下次进入页面恢复陈旧数据。
func (s *Store) Drop(key string) {
	s.mu.Lock()
	delete(s.m, key)
	s.mu.Unlock()
}

// Len 返回当前草稿份数。
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}
