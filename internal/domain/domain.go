// Package domain 维护可热更的子域清单，作为会话 cookie 作用域与子域准入的唯一事实来源。
// 清单来自配置而非硬编码：新业务上线只需更新配置源并触发热更，不改代码、不重启。
package domain

import (
	"strings"
	"sync/atomic"
)

// Entry 是清单里的一个子域。
type Entry struct {
	// Host 是完整主机名，小写、不带端口与协议，例如 form.example.co。
	Host string `json:"host"`
	// Biz 是业务标记，仅用于清单可读性与审计，不参与匹配。
	Biz string `json:"biz,omitempty"`
}

// Config 是配置源里的完整结构。
type Config struct {
	// ParentDomain 是可下发域 cookie 的父域（通常是注册域），例如 example.co。
	ParentDomain string  `json:"parentDomain"`
	Subdomains   []Entry `json:"subdomains"`
}

// Registry 是只读快照 + 原子替换的子域清单，热更过程对读路径无锁。
type Registry struct {
	v atomic.Pointer[snapshot]
}

type snapshot struct {
	parent string
	hosts  map[string]struct{}
	list   []Entry
}

// New 建清单。父域与每个子域都会做合法性校验，非法即报错，避免脏配置静默生效。
func New(cfg Config) (*Registry, error) {
	snap, err := build(cfg)
	if err != nil {
		return nil, err
	}
	r := &Registry{}
	r.v.Store(snap)
	return r, nil
}

// Replace 用新配置整体替换快照，热更只走这一个入口。
func (r *Registry) Replace(cfg Config) error {
	snap, err := build(cfg)
	if err != nil {
		return err
	}
	r.v.Store(snap)
	return nil
}

func build(cfg Config) (*snapshot, error) {
	parent, err := normalizeParent(cfg.ParentDomain)
	if err != nil {
		return nil, err
	}
	hosts := make(map[string]struct{}, len(cfg.Subdomains))
	list := make([]Entry, 0, len(cfg.Subdomains))
	seen := map[string]bool{}
	for _, e := range cfg.Subdomains {
		h, err := normalizeHost(e.Host)
		if err != nil {
			return nil, err
		}
		if !isSubdomain(h, parent) {
			return nil, &ScopeError{Host: h, Parent: parent}
		}
		if seen[h] {
			continue
		}
		seen[h] = true
		hosts[h] = struct{}{}
		list = append(list, Entry{Host: h, Biz: e.Biz})
	}
	return &snapshot{parent: parent, hosts: hosts, list: list}, nil
}

// ParentDomain 返回当前父域。
func (r *Registry) ParentDomain() string { return r.v.Load().parent }

// Allowed 判断主机是否在清单内（精确匹配，不含父域本身，除非清单显式收录）。
func (r *Registry) Allowed(host string) bool {
	s := r.v.Load()
	h := strings.ToLower(strings.TrimSpace(host))
	_, ok := s.hosts[h]
	return ok
}

// InScope 判断主机是否会携带父域 cookie：父域自身及其任意层级子域都算。
// 注意这是 cookie 真实的浏览器作用域，范围大于 Allowed 的精确清单。
func (r *Registry) InScope(host string) bool {
	s := r.v.Load()
	h := strings.ToLower(strings.TrimSpace(host))
	return h == s.parent || isSubdomain(h, s.parent)
}

// Snapshot 返回当前清单的拷贝，供审计与暴露面核对，调用方可任意修改。
func (r *Registry) Snapshot() Config {
	s := r.v.Load()
	subs := make([]Entry, len(s.list))
	copy(subs, s.list)
	return Config{ParentDomain: s.parent, Subdomains: subs}
}

// isSubdomain 判断 host 是否为 parent 的子域（多一段及以上，大小写不敏感）。
func isSubdomain(host, parent string) bool {
	return host != parent && strings.HasSuffix(host, "."+parent)
}

// ScopeError 表示子域不属于声明的父域。
type ScopeError struct {
	Host   string
	Parent string
}

func (e *ScopeError) Error() string {
	return "子域 " + e.Host + " 不属于父域 " + e.Parent
}
