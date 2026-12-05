// Package session 是带 TTL 的服务端会话表。
package session

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"goweb/internal/model"
)

// Store 存会话。
type Store struct {
	ttl time.Duration
	mu  sync.Mutex
	m   map[string]model.Session
}

// New 建会话表。
func New(ttl time.Duration) *Store { return &Store{ttl: ttl, m: map[string]model.Session{}} }

func token() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Create 建会话并返回 ID。
func (s *Store) Create(user string) string {
	id := token()
	s.mu.Lock()
	s.m[id] = model.Session{ID: id, User: user, Expires: time.Now().Add(s.ttl)}
	s.mu.Unlock()
	return id
}

// Get 取会话；过期即删并报错。
func (s *Store) Get(id string) (model.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[id]
	if !ok {
		return model.Session{}, model.ErrNoSession
	}
	if time.Now().After(sess.Expires) {
		delete(s.m, id)
		return model.Session{}, model.ErrNoSession
	}
	return sess, nil
}

// Renew 续期，滑动过期。
func (s *Store) Renew(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[id]
	if !ok || time.Now().After(sess.Expires) {
		delete(s.m, id)
		return model.ErrNoSession
	}
	sess.Expires = time.Now().Add(s.ttl)
	s.m[id] = sess
	return nil
}

// Len 返回当前会话数。
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

// Delete 手动结束会话；不存在也视为成功。
func (s *Store) Delete(id string) {
	s.mu.Lock()
	delete(s.m, id)
	s.mu.Unlock()
}
