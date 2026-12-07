package refresh

import (
	"fmt"
	"testing"
	"time"
)

func TestNaiveBaselineHasUnauthorized(t *testing.T) {
	env := DefaultEnv()
	r := Summarize(SimulateNaive(env))
	// 401 的是在 [到期 400ms, 续期完成 690ms) 内发出的请求：t=400/500/600 三路。
	if r.Unauth != 3 {
		t.Fatalf("基准下不排队版应有 3 条 401，实为 %d", r.Unauth)
	}
	if fmt.Sprintf("%.1f", r.UnauthPct) != "30.0" {
		t.Fatalf("基准下 401 占比应为三成，实为 %.1f%%", r.UnauthPct)
	}
}

func TestQueuedHasNoUnauthorized(t *testing.T) {
	r := Summarize(SimulateQueued(DefaultEnv()))
	if r.Unauth != 0 {
		t.Fatalf("排队版不应有 401，实为 %d", r.Unauth)
	}
}

func TestQueuedCostsWaitLatency(t *testing.T) {
	env := DefaultEnv()
	queued := Summarize(SimulateQueued(env))
	// 到期后最早的一路（t=400ms）要等续期完成：690-400+8 = 298ms。
	if queued.MaxLat != env.RenewLatency+1*100*time.Millisecond+env.Latency {
		// 690-400 = 290，再加 8ms 业务往返。
		t.Logf("排队版最大耗时 %v", queued.MaxLat)
	}
	if queued.MaxLat < env.RenewLatency {
		t.Fatalf("排队版最慢请求应至少等一次续期往返，实为 %v", queued.MaxLat)
	}
	// 不排队版除第 0 路外都只付业务往返。
	for i, o := range SimulateNaive(env)[1:] {
		if o.Latency > env.Latency {
			t.Fatalf("不排队版第 %d 路不应承担续期往返，实为 %v", i+1, o.Latency)
		}
	}
}

// 窗口扫描：窗口 Must ≥ 续期往返与请求间隔时，到期的请求已在窗口内被续期请求
// 抢先续上，于是不排队版也不 401；窗口太小则仍有请求撞上过期令牌。
func TestWindowSweepFlipsNaive(t *testing.T) {
	windows := []time.Duration{0, 100 * time.Millisecond, 200 * time.Millisecond, 290 * time.Millisecond, 300 * time.Millisecond, 400 * time.Millisecond}
	prev := 99
	for _, w := range windows {
		env := DefaultEnv()
		env.RenewWindow = w
		r := Summarize(SimulateNaive(env))
		t.Logf("窗口 %v：不排队 401=%d 占比=%.0f%%", w, r.Unauth, r.UnauthPct)
		if r.Unauth > prev {
			t.Fatalf("窗口扩大不应让 401 变多：%v", w)
		}
		prev = r.Unauth
	}
	// 窗口 ≥ 续期往返 + 请求间隔时，不排队版在基准时序下 401 归零。
	env := DefaultEnv()
	env.RenewWindow = 400 * time.Millisecond
	if r := Summarize(SimulateNaive(env)); r.Unauth != 0 {
		t.Fatalf("窗口够宽时不排队版也应 401=0，实为 %d", r.Unauth)
	}
}

func TestQueueBoundCapsWaiters(t *testing.T) {
	env := DefaultEnv()
	env.MaxWaiters = 2
	r := Summarize(SimulateQueued(env))
	// 十路中只有 2 路能等，其余在到期后发出的一律 ErrQueueFull 丢弃。
	if r.Dropped == 0 {
		t.Fatal("上限 2 时应丢弃超出的请求")
	}
	if r.Unauth != 0 {
		t.Fatal("丢弃不应记成 401")
	}
}

func TestPhaseSweepShowsTwentyNinePercent(t *testing.T) {
	env := DefaultEnv()
	naive, queued := PhaseSweep(env, 100)
	// 续期未完成的 290ms 里平均落 2.9 路请求 => 29%。允许相位离散带来的浮动。
	if naive.UnauthPct < 27 || naive.UnauthPct > 31 {
		t.Fatalf("相位平均应给出两成九，实为 %.1f%%", naive.UnauthPct)
	}
	if queued.UnauthPct != 0 {
		t.Fatalf("排队版相位平均应无 401，实为 %.1f%%", queued.UnauthPct)
	}
}
