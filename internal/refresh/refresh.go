// Package refresh 是续期排队主张的可证伪实验：同一份额外负载跑两版。
//
// 场景：令牌在页面打开后 ExpiresAt 处到期；页面同时发十路请求，第一路是
// 续期请求。两版差别只在「续期完成前发出的请求是否等待」：
//
//	Naive  —— 谁都不等：带旧令牌直接发，续期完成后也不重发；
//	Queued —— 单飞续期，其余请求排在同一份结果上；令牌仍可用时不阻塞，
//	          只提前在后台续期（这是真实首屏最该有的行为）。
package refresh

import (
	"errors"
	"sort"
	"time"
)

// Kind 区分两版。
type Kind int

const (
	Naive Kind = iota
	Queued
)

// ErrQueueFull 表示等待名额已满，请求未发出。
var ErrQueueFull = errors.New("等待队列已满")

// Env 是实验参数。
type Env struct {
	RenewLatency time.Duration   // 续期接口往返
	Latency      time.Duration   // 业务接口往返
	RenewWindow  time.Duration   // 到期前多久开始续期
	MaxWaiters   int             // 同时等待的上限
	Offsets      []time.Duration // 每路请求的发出时刻（相对页面打开）
	ExpiresAt    time.Duration   // 令牌在页面打开后多久到期
}

// DefaultEnv 是报告用的基准参数：续期往返 290ms，业务往返 8ms，
// 令牌在 400ms 到期，十路请求每 100ms 一发（第一路是续期请求）。
func DefaultEnv() Env {
	return Env{
		RenewLatency: 290 * time.Millisecond,
		Latency:      8 * time.Millisecond,
		RenewWindow:  0,
		MaxWaiters:   16,
		Offsets:      spread(10, 100*time.Millisecond),
		ExpiresAt:    400 * time.Millisecond,
	}
}

// Variants 只改窗口，其余同 DefaultEnv。
func Variants(windows []time.Duration) []Env {
	out := make([]Env, 0, len(windows))
	for _, w := range windows {
		e := DefaultEnv()
		e.RenewWindow = w
		out = append(out, e)
	}
	return out
}

func spread(n int, step time.Duration) []time.Duration {
	out := make([]time.Duration, n)
	for i := range out {
		out[i] = time.Duration(i) * step
	}
	return out
}

// Outcome 是一次请求的结局。
type Outcome struct {
	Status  int           // 200 / 401；0 表示未发出
	Latency time.Duration // 从发出到拿到结果，含排队
	Err     error
}

// Report 是一次模拟的汇总。
type Report struct {
	Requests  int
	Unauth    int     // 401 数
	UnauthPct float64 // 401 占比
	P50       time.Duration
	P95       time.Duration
	MaxLat    time.Duration
	Dropped   int // 队列满而未发出的请求数
}

// SimulateNaive 跑不排队版：第一个发现令牌进入窗口/已过期的请求去续期，
// 其余请求谁都不等它，带旧令牌直接发。续期完成前发出的请求若令牌已过期即 401。
//
// trigger 取请求时刻本身：任一路进入窗口就去续期。窗口为 0 时退化为「到期才续」，
// 此时 401 区间 [到期, 到期+续期往返) 平均覆盖 2.9 路请求。
func SimulateNaive(env Env) []Outcome {
	var trigger time.Duration = env.ExpiresAt
	for _, at := range env.Offsets {
		if at >= env.ExpiresAt-env.RenewWindow {
			trigger = at
			break
		}
	}
	done := trigger + env.RenewLatency
	out := make([]Outcome, len(env.Offsets))
	for i, at := range env.Offsets {
		// 只有「旧令牌已过期、新令牌尚未到手」这一区间里的请求才是 401。
		if at >= env.ExpiresAt && at < done {
			out[i] = Outcome{Status: 401, Latency: env.Latency}
			continue
		}
		out[i] = Outcome{Status: 200, Latency: env.Latency}
	}
	return out
}

// SimulateQueued 跑排队版：
//   - 令牌可用就立即放行，不阻塞首屏；若已进入窗口且无人续期，顺手在后台起续期。
//   - 令牌已过期就等唯一在飞续期；没有在飞就此刻起一次并等它。
//   - 同时等待数达上限的请求直接丢弃（ErrQueueFull），不排爆内存。
func SimulateQueued(env Env) []Outcome {
	renewStart := time.Duration(-1) // 在飞续期的开始时刻；窗口内由快路请求抢跑
	out := make([]Outcome, len(env.Offsets))
	var waitingUntil []time.Duration

	waitingAt := func(at time.Duration) int {
		n := 0
		for _, end := range waitingUntil {
			if end > at {
				n++
			}
		}
		return n
	}

	for i, at := range env.Offsets {
		// 快路：令牌仍可用，立即放行。
		if at < env.ExpiresAt {
			out[i] = Outcome{Status: 200, Latency: env.Latency}
			// 进入窗口且无人续期：后台起一次，不推迟本次请求。
			if env.ExpiresAt-at <= env.RenewWindow && renewStart < 0 {
				renewStart = at
			}
			continue
		}
		// 已过期；若窗口内已续期完成，后续请求拿新令牌，快路即可。
		if renewStart >= 0 && renewStart+env.RenewLatency <= at {
			out[i] = Outcome{Status: 200, Latency: env.Latency}
			continue
		}
		// 已过期：等续期结果。
		if waitingAt(at) >= env.MaxWaiters {
			out[i] = Outcome{Err: ErrQueueFull}
			continue
		}
		if renewStart < 0 {
			renewStart = at
		}
		done := renewStart + env.RenewLatency
		waitingUntil = append(waitingUntil, done)
		out[i] = Outcome{Status: 200, Latency: done - at + env.Latency}
	}
	return out
}

// Summarize 汇总结局。
func Summarize(out []Outcome) Report {
	r := Report{Requests: len(out)}
	durs := make([]time.Duration, 0, len(out))
	for _, o := range out {
		if o.Status == 401 {
			r.Unauth++
		}
		if o.Err != nil {
			r.Dropped++
			continue
		}
		durs = append(durs, o.Latency)
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	if len(durs) > 0 {
		r.P50 = durs[len(durs)*50/100]
		r.P95 = durs[minInt(len(durs)*95/100, len(durs)-1)]
		r.MaxLat = durs[len(durs)-1]
	}
	if r.Requests > 0 {
		r.UnauthPct = float64(r.Unauth) / float64(r.Requests) * 100
	}
	return r
}

// PhaseSweep 把到期时刻在一个请求间隔内平移，统计稳态 401 占比。
//
// 「两成九」的来源：续期未完成的窗口长度为 RenewLatency（290ms），
// 请求间隔 100ms，平均落入其中的请求数 = 290/100 = 2.9 路，占十路的 29%。
func PhaseSweep(env Env, steps int) (naive, queued Report) {
	if steps <= 0 {
		steps = 10
	}
	for k := 0; k < steps; k++ {
		e := env
		e.ExpiresAt = env.ExpiresAt + time.Duration(k)*100*time.Millisecond/time.Duration(steps)
		a := Summarize(SimulateNaive(e))
		b := Summarize(SimulateQueued(e))
		naive.Requests += a.Requests
		naive.Unauth += a.Unauth
		naive.Dropped += a.Dropped
		queued.Requests += b.Requests
		queued.Unauth += b.Unauth
		queued.Dropped += b.Dropped
	}
	if naive.Requests > 0 {
		naive.UnauthPct = float64(naive.Unauth) / float64(naive.Requests) * 100
	}
	if queued.Requests > 0 {
		queued.UnauthPct = float64(queued.Unauth) / float64(queued.Requests) * 100
	}
	return naive, queued
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
