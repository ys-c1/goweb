package auth

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// countingRenewer 记录续期次数，可延迟返回，用来观察单飞。
type countingRenewer struct {
	n    atomic.Int32
	slow time.Duration
	fail bool
}

func (c *countingRenewer) Renew(ctx context.Context, old Token) (Token, error) {
	c.n.Add(1)
	if c.slow > 0 {
		select {
		case <-time.After(c.slow):
		case <-ctx.Done():
			return Token{}, ctx.Err()
		}
	}
	if c.fail {
		return Token{}, ErrRenewFailed
	}
	return Token{Value: old.Value + "+", Exp: time.Now().Add(time.Hour)}, nil
}

func expired() Token { return Token{Value: "old", Exp: time.Now().Add(-time.Second)} }

func TestSingleFlightOnExpiredToken(t *testing.T) {
	r := &countingRenewer{slow: 30 * time.Millisecond}
	m, err := New(Options{MaxWaiters: 32}, r, expired())
	if err != nil {
		t.Fatal(err)
	}
	const n = 10 // 页面同时发十个请求

	var wg sync.WaitGroup
	errs := make([]error, n)
	vals := make([]string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			vals[i], errs[i] = m.Get(context.Background())
		}(i)
	}
	wg.Wait()

	if got := r.n.Load(); got != 1 {
		t.Fatalf("十个并发应只续期一次，实为 %d", got)
	}
	for i := 0; i < n; i++ {
		if errs[i] != nil || vals[i] != "old+" {
			t.Fatalf("第 %d 个请求应拿到新令牌：val=%q err=%v", i, vals[i], errs[i])
		}
	}
}

// 首屏关键：续期窗口内令牌仍有效，Get 不等待，但会后台起续期。
func TestWindowTokenDoesNotBlock(t *testing.T) {
	r := &countingRenewer{slow: 50 * time.Millisecond}
	tok := Token{Value: "ok", Exp: time.Now().Add(10 * time.Second)}
	m, err := New(Options{RenewWindow: 30 * time.Second}, r, tok)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	v, err := m.Get(context.Background())
	if err != nil || v != "ok" {
		t.Fatalf("窗口内有效令牌应直接放行：%q %v", v, err)
	}
	if d := time.Since(start); d > 5*time.Millisecond {
		t.Fatalf("首屏不应为窗口续期等待，耗时 %v", d)
	}
	// 后台续期已发起。
	deadline := time.Now().Add(time.Second)
	for m.Renewals() != 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if m.Renewals() != 1 {
		t.Fatal("窗口内应顺手起一次后台续期")
	}
}

func TestHealthyTokenSkipsRenew(t *testing.T) {
	r := &countingRenewer{}
	m, err := New(Options{}, r, Token{Value: "ok", Exp: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	v, err := m.Get(context.Background())
	if err != nil || v != "ok" {
		t.Fatalf("健康令牌应直接放行：%q %v", v, err)
	}
	if r.n.Load() != 0 {
		t.Fatal("窗口外不应续期")
	}
}

func TestQueueFullRejectsWithoutQueueing(t *testing.T) {
	release := make(chan struct{})
	r := RenewFunc(func(ctx context.Context, old Token) (Token, error) {
		<-release
		return Token{Value: "new", Exp: time.Now().Add(time.Hour)}, nil
	})
	m, err := New(Options{MaxWaiters: 3}, r, expired())
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.Get(context.Background()); err != nil {
				t.Errorf("占住名额的请求不应失败：%v", err)
			}
		}()
	}
	deadline := time.Now().Add(time.Second)
	for m.Waiters() < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if _, err := m.Get(context.Background()); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("队列满时应立刻失败，实为 %v", err)
	}
	close(release)
	wg.Wait()
}

func TestCancelFreesSlot(t *testing.T) {
	release := make(chan struct{})
	r := RenewFunc(func(ctx context.Context, old Token) (Token, error) {
		<-release
		return Token{Value: "new", Exp: time.Now().Add(time.Hour)}, nil
	})
	m, err := New(Options{MaxWaiters: 1}, r, expired())
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan error, 1)
	go func() { _, err := m.Get(ctx); got <- err }()

	deadline := time.Now().Add(time.Second)
	for m.Waiters() < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-got; !errors.Is(err, ErrCanceled) {
		t.Fatalf("取消应返回 ErrCanceled，实为 %v", err)
	}
	// 名额已让出：下一个请求能进队（而不是 ErrQueueFull），并最终拿到令牌。
	got2 := make(chan error, 1)
	go func() { _, err := m.Get(context.Background()); got2 <- err }()
	for m.Waiters() < 1 {
		time.Sleep(time.Millisecond)
	}
	close(release)
	if err := <-got2; err != nil {
		t.Fatalf("取消后名额应已释放，实为 %v", err)
	}
}

func TestCloseWakesWaiters(t *testing.T) {
	started := make(chan struct{}, 1)
	r := RenewFunc(func(ctx context.Context, old Token) (Token, error) {
		started <- struct{}{}
		<-ctx.Done()
		return Token{}, ctx.Err()
	})
	m, err := New(Options{}, r, expired())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := m.Get(context.Background()); done <- err }()
	<-started
	m.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("关闭后等待者应收到错误")
		}
	case <-time.After(time.Second):
		t.Fatal("关闭应立刻唤醒等待者")
	}
	if m.Waiters() != 0 {
		t.Fatalf("关闭后不应残留等待者：%d", m.Waiters())
	}
}

func TestRenewFailureWakesAllOnce(t *testing.T) {
	r := &countingRenewer{slow: 10 * time.Millisecond, fail: true}
	m, err := New(Options{MaxWaiters: 16}, r, expired())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.Get(context.Background()); !errors.Is(err, ErrRenewFailed) {
				t.Errorf("应收到续期失败：%v", err)
			}
		}()
	}
	wg.Wait()
	if got := r.n.Load(); got != 1 {
		t.Fatalf("失败也只应续期一次，实为 %d", got)
	}
	// 退避期内再来请求，不应再打续期。
	if _, err := m.Get(context.Background()); !errors.Is(err, ErrRenewFailed) {
		t.Fatalf("退避期内应直接返回上次错误，实为 %v", err)
	}
	if got := r.n.Load(); got != 1 {
		t.Fatalf("退避期内不应再续期，实为 %d", got)
	}
}

func TestNoToken(t *testing.T) {
	r := &countingRenewer{}
	m, err := New(Options{}, r, Token{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get(context.Background()); !errors.Is(err, ErrNoToken) {
		t.Fatalf("无令牌应 ErrNoToken，实为 %v", err)
	}
}

func TestRenewWindowClamped(t *testing.T) {
	// 越界窗口被夹到区间内：低于 10s 提到 10s，高于 90s 压到 90s。
	if got := (Options{RenewWindow: time.Second}).withDefaults().RenewWindow; got != MinRenewWindow {
		t.Fatalf("过小窗口应夹到下限，实为 %v", got)
	}
	if got := (Options{RenewWindow: 10 * time.Minute}).withDefaults().RenewWindow; got != MaxRenewWindow {
		t.Fatalf("过大窗口应夹到上限，实为 %v", got)
	}
	if got := (Options{}).withDefaults().RenewWindow; got != DefaultRenewWindow {
		t.Fatalf("默认窗口应为 %v，实为 %v", DefaultRenewWindow, got)
	}
}

func TestRenewWindowBoundary(t *testing.T) {
	tok := Token{Value: "v", Exp: time.Now().Add(15 * time.Second)}
	if !tok.InWindow(time.Now(), 30*time.Second) {
		t.Fatal("距到期 15s、窗口 30s 时应判定已进入窗口")
	}
	if tok.InWindow(time.Now(), 10*time.Second) {
		t.Fatal("距到期 15s、窗口 10s 时不应进入窗口")
	}
}

func TestDoSharesRenew(t *testing.T) {
	r := &countingRenewer{slow: 20 * time.Millisecond}
	m, err := New(Options{}, r, expired())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Do(context.Background(), func(ctx context.Context, tok string) error {
		if tok != "old+" {
			t.Errorf("业务应拿到新令牌：%q", tok)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if r.n.Load() != 1 {
		t.Fatalf("Do 应并入单飞，实为 %d 次续期", r.n.Load())
	}
}
