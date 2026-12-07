// Package auth 管访问令牌续期：单飞互斥、请求排队、队列上限与取消。
//
// 背景问题：页面同时发十路请求（其中一路是续期请求），续期完成前发出的请求
// 全部 401；续期没有互斥，也没有把请求排队。本包把这三件事收口到一处。
//
// 不变量：
//
//  1. 单飞：同一时刻至多一次续期在飞（m.inflight 由 m.mu 判定与写入）。
//     业务调用与续期共用同一把锁读写令牌状态，不会各自起一次续期。
//  2. 不等待健康令牌：令牌仍有效时直接返回；若已进入续期窗口，顺手在后台
//     起一次续期，但不阻塞调用方——首屏不为「提前续期」付等待代价。
//  3. 过期才排队：令牌已过期时请求排在同一份单飞结果上，拿到新令牌才发出，
//     因此不会带着过期令牌撞 401。
//  4. 有界：等待者最多 MaxWaiters 个，超出立刻 ErrQueueFull，不进队。
//  5. 可取消：ctx 取消即让出名额；Close 取消在飞续期并唤醒全部等待者，
//     页面关闭时不再占位。
//  6. 失败退避：续期失败后所有等待者收到同一错误，并在 RetryBackoff 内
//     不自动重试，避免失败期间每个请求各打一次续期。
package auth

import (
	"context"
	"errors"
	"sync"
	"time"
)

var (
	ErrNoToken     = errors.New("没有可用令牌")
	ErrRenewFailed = errors.New("续期失败")
	ErrQueueFull   = errors.New("等待队列已满")
	ErrCanceled    = errors.New("等待已取消")
	ErrClosed      = errors.New("续期器已关闭")
)

// 续期窗口的取值范围见 README「窗口推导」：
//   - 下限 MinRenewWindow：覆盖续期往返 + 时钟偏移 + 业务往返的 p95，
//     低于此值后台续期仍可能在过期后才完成；
//   - 上限 MaxRenewWindow：不超过 TTL 的 1/20，把额外续期流量控制在 5% 内；
//   - 默认 30s：TTL=1800s 时额外流量约 1.7%，且可容纳两次失败重试。
const (
	MinRenewWindow      = 10 * time.Second
	DefaultRenewWindow  = 30 * time.Second
	MaxRenewWindow      = 90 * time.Second
	DefaultMaxWaiters   = 16
	DefaultRetryBackoff = 2 * time.Second
)

// Token 是令牌快照。
type Token struct {
	Value string
	Exp   time.Time
}

// Usable 表示此刻令牌是否仍有效（可用）。
func (t Token) Usable(now time.Time) bool { return t.Value != "" && now.Before(t.Exp) }

// InWindow 表示此刻是否已进入续期窗口。
func (t Token) InWindow(now time.Time, window time.Duration) bool {
	return t.Usable(now) && !now.Before(t.Exp.Add(-window))
}

// Renewer 是续期实现，通常打一次续期接口。
type Renewer interface {
	Renew(ctx context.Context, old Token) (Token, error)
}

// RenewFunc 把函数适配成 Renewer。
type RenewFunc func(ctx context.Context, old Token) (Token, error)

// Renew 实现 Renewer。
func (f RenewFunc) Renew(ctx context.Context, old Token) (Token, error) { return f(ctx, old) }

// Options 是续期参数。
type Options struct {
	RenewWindow  time.Duration // 到期前多久开始后台续期，默认 30s
	MaxWaiters   int           // 等待队列上限，默认 16
	RetryBackoff time.Duration // 续期失败后的静默期，默认 2s
}

// clampWindow 把窗口限制在 [MinRenewWindow, MaxRenewWindow] 内，
// 并保证不越过到期时刻本身，让窗口始终是个可解释的区间而不是随手一个数。
func clampWindow(w, ttl time.Duration) time.Duration {
	if w < MinRenewWindow {
		w = MinRenewWindow
	}
	if w > MaxRenewWindow {
		w = MaxRenewWindow
	}
	if ttl > 0 && w > ttl {
		w = ttl
	}
	return w
}

func (o Options) withDefaults() Options {
	if o.RenewWindow <= 0 {
		o.RenewWindow = DefaultRenewWindow
	}
	o.RenewWindow = clampWindow(o.RenewWindow, 0)
	if o.MaxWaiters <= 0 {
		o.MaxWaiters = DefaultMaxWaiters
	}
	if o.RetryBackoff <= 0 {
		o.RetryBackoff = DefaultRetryBackoff
	}
	return o
}

// Manager 是令牌续期的唯一入口。
type Manager struct {
	opt     Options
	renewer Renewer
	now     func() time.Time

	base       context.Context
	cancelBase context.CancelFunc

	mu         sync.Mutex
	tok        Token
	inflight   *flight
	waiters    []*waiter
	retryAfter time.Time
	lastErr    error
	renewals   int
	closed     bool
}

type flight struct{ cancel context.CancelFunc }

type waiter struct{ ch chan tokenResult }

type tokenResult struct {
	tok Token
	err error
}

// New 建续期管理器；initial 为当前令牌（零值表示尚未登录）。
func New(opt Options, renewer Renewer, initial Token) (*Manager, error) {
	if renewer == nil {
		return nil, ErrRenewFailed
	}
	base, cancel := context.WithCancel(context.Background())
	return &Manager{
		opt: opt.withDefaults(), renewer: renewer, now: time.Now,
		base: base, cancelBase: cancel, tok: initial,
	}, nil
}

// Close 关闭管理器：取消在飞续期，以 ErrClosed 唤醒全部等待者。
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.closed = true
	m.cancelBase()
	if m.inflight != nil {
		m.inflight.cancel()
	}
	m.wakeLocked(tokenResult{err: ErrClosed})
}

// SetToken 登录/换号后写入令牌，并以新令牌唤醒等待者。
func (m *Manager) SetToken(tok Token) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tok = tok
	m.lastErr = nil
	// 登录/换号取代旧令牌：在飞续期及其结果一并作废。
	if m.inflight != nil {
		m.inflight.cancel()
		m.inflight = nil
	}
	if len(m.waiters) > 0 {
		m.wakeLocked(tokenResult{tok: tok})
	}
}

// Token 返回当前令牌快照。
func (m *Manager) Token() Token {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tok
}

// Waiters 返回当前等待者数量。
func (m *Manager) Waiters() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.waiters)
}

// Renewals 返回已发起的续期次数，用来核对单飞。
func (m *Manager) Renewals() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.renewals
}

// Get 取一个可用令牌。
//
// 快路：令牌仍有效——直接返回；若在窗口内且无在飞续期，则后台起一次，
// 调用方不为它等待。
//
// 慢路：令牌已过期——排进等待队列，必要时触发唯一一次续期，等它完成。
// 队列已满立刻 ErrQueueFull；ctx 取消立刻 ErrCanceled 并让出名额。
func (m *Manager) Get(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", ErrCanceled
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return "", ErrClosed
	}
	now := m.now()

	// 快路：令牌有效，直接放行；窗口内顺手后台续期，不阻塞。
	if m.tok.Usable(now) {
		v := m.tok.Value
		if m.tok.InWindow(now, m.opt.RenewWindow) && m.inflight == nil && !now.Before(m.retryAfter) {
			m.startRenewLocked()
		}
		m.mu.Unlock()
		return v, nil
	}

	// 已过期。从未登录且没有在飞续期，无从续起。
	if m.tok.Value == "" && m.inflight == nil {
		m.mu.Unlock()
		return "", ErrNoToken
	}
	// 失败退避期内不重试，直接给出上次错误，避免每个请求各打一次续期。
	if m.inflight == nil && now.Before(m.retryAfter) {
		err := m.lastErr
		if err == nil {
			err = ErrRenewFailed
		}
		m.mu.Unlock()
		return "", err
	}
	// 队列已满：立刻失败，不进队。
	if len(m.waiters) >= m.opt.MaxWaiters {
		m.mu.Unlock()
		return "", ErrQueueFull
	}

	w := &waiter{ch: make(chan tokenResult, 1)}
	m.waiters = append(m.waiters, w)
	if m.inflight == nil {
		m.startRenewLocked()
	}
	m.mu.Unlock()

	select {
	case r := <-w.ch:
		if r.err != nil {
			return "", r.err
		}
		return r.tok.Value, nil
	case <-ctx.Done():
		m.removeWaiter(w)
		return "", ErrCanceled
	}
}

// Do 在拿到令牌后执行一次业务调用。Get 与续期状态判定共用 m.mu，
// 业务侧读到的令牌不会与续期写入并发；需要刷新时也只会并入同一个单飞。
func (m *Manager) Do(ctx context.Context, fn func(ctx context.Context, token string) error) error {
	tok, err := m.Get(ctx)
	if err != nil {
		return err
	}
	return fn(ctx, tok)
}

// startRenewLocked 起唯一一次续期；调用方须持 m.mu。
func (m *Manager) startRenewLocked() {
	ctx, cancel := context.WithCancel(m.base)
	f := &flight{cancel: cancel}
	m.inflight = f
	m.renewals++
	old := m.tok
	go m.runRenew(ctx, f, old)
}

// runRenew 在锁外打续期接口，回到锁内一次性发布结果并唤醒全部等待者。
func (m *Manager) runRenew(ctx context.Context, f *flight, old Token) {
	tok, err := m.renewer.Renew(ctx, old)

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inflight != f {
		return // Close 接管，等待者已收到 ErrClosed
	}
	m.inflight = nil
	if err != nil {
		m.lastErr = err
		if m.opt.RetryBackoff > 0 {
			m.retryAfter = m.now().Add(m.opt.RetryBackoff)
		}
		m.wakeLocked(tokenResult{err: err})
		return
	}
	m.tok = tok
	m.lastErr = nil
	m.retryAfter = time.Time{}
	m.wakeLocked(tokenResult{tok: tok})
}

// wakeLocked 用同一结果唤醒全部等待者；调用方须持 m.mu。
func (m *Manager) wakeLocked(r tokenResult) {
	ws := m.waiters
	m.waiters = nil
	for _, w := range ws {
		w.ch <- r
	}
}

// removeWaiter 把取消的等待者从队列摘掉，让出名额。
func (m *Manager) removeWaiter(target *waiter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, w := range m.waiters {
		if w == target {
			m.waiters = append(m.waiters[:i], m.waiters[i+1:]...)
			return
		}
	}
}
