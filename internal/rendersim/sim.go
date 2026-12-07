// Package rendersim 是渲染服务的离散事件队列模型，用来在不压真实集群的
// 情况下核对预热并发上下限。
//
// 模型口径（与事故复盘一致）：
//   - 渲染服务有 W 个渲染槽（有效并发渲染能力），任务进 FIFO 队列；
//   - 每个任务的渲染耗时围绕均值 s 做 seeded 扰动；
//   - 线上正常请求按泊松过程到达，带“排队起始截止” D：到点还没开始渲染即超时；
//   - 预热 N 页由 C 个客户端拉取槽驱动：同一时刻最多 C 个预热请求在途，
//     一个预热请求落定（完成/超时）后才派发下一页；C=0 或 C>=N 即不限量
//     （事故版 300 页在 t=0 全部涌入）；
//   - 可选 Yield：线上在途数达到水位时暂停预热派发（滞回恢复），与
//     warmup.YieldPolicy 同一语义。
//
// 所有随机数来自固定种子，同一 Config 的结果可复现。
package rendersim

import (
	"container/heap"
	"fmt"
	"math"
	"math/rand"
	"sort"
)

// Kind 标识请求来源。
type Kind int

const (
	// Online 线上正常流量。
	Online Kind = iota
	// Warm 预热流量。
	Warm
)

// YieldConfig 是预热让路水位（语义同 warmup.YieldPolicy）。
type YieldConfig struct {
	// Watermark 线上在途（队列+渲染）达到该值时暂停预热派发。
	Watermark int
	// Resume 回落到该值以下恢复；<=0 取 Watermark。
	Resume int
}

// Config 是一次仿真的参数。
type Config struct {
	Seed int64

	// Workers 渲染槽位数 W。
	Workers int
	// ServiceMean 单页渲染平均耗时 s（秒）。
	ServiceMean float64
	// ServiceCV 渲染耗时扰动变异系数（正态截断到 0.2s 以上），0 表示固定耗时。
	ServiceCV float64

	// OnlineRate 线上到达率 λ（req/s，泊松基线）。
	OnlineRate float64
	// Horizon 线上流量生成窗口（秒）。
	Horizon float64
	// OnlineDeadline 线上请求排队起始截止 D（秒）。
	OnlineDeadline float64
	// Bursts 是叠加在基线上的线上流量突增窗口（窗口内额外按 Rate 泊松到达），
	// 用于核对预热让路策略在大促/发布后流量尖峰下的效果。
	Bursts []Burst

	// WarmN 预热页数 N（事故场景 300）。
	WarmN int
	// Concurrency 预热客户端并发 C；<=0 或 >=WarmN 表示不限量。
	Concurrency int
	// WarmDeadline 预热请求排队起始截止（秒）；<=0 表示不设截止。
	WarmDeadline float64

	// Yield 让路配置；nil 表示不让路（事故版口径）。
	Yield *YieldConfig

	// Pages 为预热页有序清单（可由 warmup.BuildPlan 的 Ordered 转换）；
	// 为空时按 WarmN 合成 80/20 分组的页面。
	Pages []PageSpec

	// MaxTime 仿真兜底时长（秒），防止参数组合导致不结束。
	MaxTime float64
}

// PageSpec 是预热页面的仿真规格。
type PageSpec struct {
	Path  string
	Group string
	Cost  float64 // 相对渲染耗时权重，1 为标准页
}

// Burst 是一个线上流量突增窗口，Rate 为该窗口内的额外到达率（req/s）。
type Burst struct {
	Start float64
	End   float64
	Rate  float64
}

// Result 是一次仿真的指标。
type Result struct {
	Config Config

	OnlineArrived     int
	OnlineTimeout     int
	OnlineTimeoutRate float64
	// OnlineWaitP95 仅按“成功开始渲染”的线上请求统计排队等待。
	OnlineWaitP50 float64
	OnlineWaitP95 float64
	OnlineWaitP99 float64
	OnlineWaitMax float64
	// OnlineQueueP95All 对全部线上请求统计“排队驻留到开始/超时”的时间，
	// 超时请求按其等到截止的时长计入，避免幸存者偏差。
	OnlineQueueP50All float64
	OnlineQueueP95All float64
	OnlineQueueP99All float64
	OnlineQueueMaxAll float64

	WarmDispatched  int
	WarmDone        int
	WarmTimeout     int
	WarmTimeoutRate float64
	// MaxWarmActive 仿真期间预热在途（已提交未落定）的峰值，用于核对 C 上限。
	MaxWarmActive int
	// WarmMakespan 最后一个预热页成功渲染完成的逻辑时刻（秒）。
	WarmMakespan float64
	// WarmSettledAt 最后一个预热请求落定（含超时）的时刻。
	WarmSettledAt float64

	MaxOnlineActive int
	YieldPauses     int
	Events          int
}

// Job 是仿真中的一个渲染请求。
type Job struct {
	id       int
	kind     Kind
	path     string
	group    string
	arrive   float64
	service  float64
	deadline float64 // 绝对时刻：最迟开始渲染
	wait     float64
	start    float64
	end      float64
	state    jobState
}

type jobState int

const (
	jsQueued jobState = iota
	jsRunning
	jsDone
	jsTimeout
)

type eventType int

const (
	evComplete eventType = iota
	evTimeout
	evArrival
)

type Event struct {
	t   float64
	seq int
	typ eventType
	job *Job
}

type eventHeap []*Event

func (h eventHeap) Len() int { return len(h) }
func (h eventHeap) Less(i, j int) bool {
	if h[i].t != h[j].t {
		return h[i].t < h[j].t
	}
	return h[i].seq < h[j].seq
}
func (h eventHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *eventHeap) Push(x any)   { *h = append(*h, x.(*Event)) }
func (h *eventHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

// Run 执行一次离散事件仿真。
func Run(cfg Config) *Result {
	if cfg.Workers <= 0 {
		cfg.Workers = 1
	}
	if cfg.ServiceMean <= 0 {
		cfg.ServiceMean = 0.05
	}
	if cfg.Horizon <= 0 {
		cfg.Horizon = 60
	}
	if cfg.MaxTime <= 0 {
		cfg.MaxTime = cfg.Horizon + 300
	}
	if cfg.WarmN < 0 {
		cfg.WarmN = 0
	}

	rng := rand.New(rand.NewSource(cfg.Seed))
	res := &Result{Config: cfg}

	// 预热页清单：优先用传入的真实规划顺序，否则合成。
	pages := cfg.Pages
	if len(pages) == 0 {
		pages = make([]PageSpec, cfg.WarmN)
		for i := range pages {
			pages[i] = PageSpec{Path: fmt.Sprintf("/warm/%03d", i), Group: warmGroup(i, cfg.WarmN), Cost: 1}
		}
	}
	warmN := len(pages)
	cfg.WarmN = warmN // 统一以清单长度为准

	var evs eventHeap
	seq := 0
	schedule := func(t float64, typ eventType, j *Job) {
		heap.Push(&evs, &Event{t: t, seq: seq, typ: typ, job: j})
		seq++
	}

	var queue []*Job
	busy := 0
	nextID := 0
	onlineSeq := 0

	warmDispatched := 0
	warmInflight := 0
	onlineActive := 0
	maxOnlineActive := 0
	yieldPaused := false
	yieldPauseCount := 0

	waitCap := int(cfg.OnlineRate*cfg.Horizon) + 16
	onlineWaits := make([]float64, 0, waitCap)    // 成功开始渲染的等待
	onlineQueueAll := make([]float64, 0, waitCap) // 全部请求的排队驻留

	warmActivePeak := 0

	sampleService := func() float64 {
		s := cfg.ServiceMean
		if cfg.ServiceCV > 0 {
			s = cfg.ServiceMean * (1 + cfg.ServiceCV*rng.NormFloat64())
			if floor := cfg.ServiceMean * 0.2; s < floor {
				s = floor
			}
		}
		return s
	}

	newJob := func(kind Kind, path, group string, arrive, deadlineOffset, cost float64) *Job {
		j := &Job{
			id:       nextID,
			kind:     kind,
			path:     path,
			group:    group,
			arrive:   arrive,
			service:  sampleService() * cost,
			deadline: math.Inf(1),
		}
		nextID++
		if deadlineOffset > 0 {
			j.deadline = arrive + deadlineOffset
		}
		return j
	}

	// schedulePoisson 在 [start,end] 内按 rate 生成泊松到达并排入事件。
	schedulePoisson := func(start, end, rate float64, label string) {
		t := start
		for rate > 0 {
			t += rng.ExpFloat64() / rate
			if t > end {
				break
			}
			onlineSeq++
			j := newJob(Online, fmt.Sprintf("/online/%s-%d", label, onlineSeq), "public",
				t, cfg.OnlineDeadline, 1)
			schedule(t, evArrival, j)
		}
	}

	// ---- 在线到达流：基线泊松 + 各突增窗口的额外泊松 ----
	schedulePoisson(0, cfg.Horizon, cfg.OnlineRate, "base")
	for _, b := range cfg.Bursts {
		if b.End <= b.Start || b.Rate <= 0 {
			continue
		}
		schedulePoisson(b.Start, b.End, b.Rate, "burst")
	}

	startJob := func(j *Job, t float64) {
		j.state = jsRunning
		j.start = t
		j.wait = t - j.arrive
		busy++
		if j.kind == Online {
			onlineWaits = append(onlineWaits, j.wait)
			onlineQueueAll = append(onlineQueueAll, j.wait)
		}
		schedule(t+j.service, evComplete, j)
	}

	// yieldAllows 实现带滞回的让路状态机。
	yieldAllows := func() bool {
		y := cfg.Yield
		if y == nil || y.Watermark <= 0 {
			return true
		}
		resume := y.Resume
		if resume <= 0 {
			resume = y.Watermark
		}
		if yieldPaused {
			if onlineActive < resume {
				yieldPaused = false
				return true
			}
			return false
		}
		if onlineActive >= y.Watermark {
			yieldPaused = true
			yieldPauseCount++
			return false
		}
		return true
	}

	// tryDispatchWarm 模拟 C 个预热客户端 worker 的拉取：
	// 已派发 N 页或在途达到 C 时停止；让路关闭时也停止，等在线/预热落定事件重试。
	tryDispatchWarm := func(t float64) {
		warmC := cfg.Concurrency
		if warmC <= 0 || warmC > warmN {
			warmC = warmN
		}
		for warmDispatched < warmN && warmInflight < warmC {
			if !yieldAllows() {
				return
			}
			spec := pages[warmDispatched]
			cost := spec.Cost
			if cost <= 0 {
				cost = 1
			}
			j := newJob(Warm, spec.Path, spec.Group, t, cfg.WarmDeadline, cost)
			warmDispatched++
			warmInflight++
			if warmInflight > warmActivePeak {
				warmActivePeak = warmInflight
			}
			res.WarmDispatched = warmDispatched
			if busy < cfg.Workers {
				startJob(j, t)
			} else {
				j.state = jsQueued
				queue = append(queue, j)
				if !math.IsInf(j.deadline, 1) {
					schedule(j.deadline, evTimeout, j)
				}
			}
		}
	}

	expire := func(j *Job, t float64) {
		j.state = jsTimeout
		if j.kind == Online {
			res.OnlineTimeout++
			onlineActive--
			onlineQueueAll = append(onlineQueueAll, t-j.arrive) // 等到截止仍未开始
		} else {
			res.WarmTimeout++
			warmInflight--
			if t > res.WarmSettledAt {
				res.WarmSettledAt = t
			}
		}
	}

	pump := func(t float64) {
		for busy < cfg.Workers && len(queue) > 0 {
			j := queue[0]
			queue = queue[1:]
			if j.state != jsQueued {
				continue
			}
			if t >= j.deadline {
				expire(j, t)
				continue
			}
			startJob(j, t)
		}
	}

	complete := func(j *Job, t float64) {
		j.state = jsDone
		j.end = t
		busy--
		if j.kind == Online {
			onlineActive--
		} else {
			res.WarmDone++
			warmInflight--
			if t > res.WarmSettledAt {
				res.WarmSettledAt = t
			}
			if t > res.WarmMakespan {
				res.WarmMakespan = t
			}
		}
		pump(t)
		tryDispatchWarm(t)
	}

	submitOnline := func(j *Job, t float64) {
		res.OnlineArrived++
		onlineActive++
		if onlineActive > maxOnlineActive {
			maxOnlineActive = onlineActive
		}
		if busy < cfg.Workers {
			startJob(j, t)
		} else {
			j.state = jsQueued
			queue = append(queue, j)
			if !math.IsInf(j.deadline, 1) {
				schedule(j.deadline, evTimeout, j)
			}
		}
	}

	// t=0 先派预热：不限量时即 300 页同时涌入（事故版）。
	tryDispatchWarm(0)

	for evs.Len() > 0 {
		e := heap.Pop(&evs).(*Event)
		res.Events++
		t := e.t
		if t > cfg.MaxTime {
			break
		}
		switch e.typ {
		case evArrival:
			submitOnline(e.job, t)
			pump(t)
			tryDispatchWarm(t)
		case evComplete:
			complete(e.job, t)
		case evTimeout:
			j := e.job
			if j.state == jsQueued {
				expire(j, t)
				pump(t)
				tryDispatchWarm(t)
			}
		}
	}

	// ---- 指标汇总 ----
	res.OnlineTimeoutRate = rate(res.OnlineTimeout, res.OnlineArrived)
	res.WarmTimeoutRate = rate(res.WarmTimeout, res.WarmDispatched)
	res.MaxOnlineActive = maxOnlineActive
	res.MaxWarmActive = warmActivePeak
	res.YieldPauses = yieldPauseCount

	sort.Float64s(onlineWaits)
	if len(onlineWaits) > 0 {
		res.OnlineWaitP50 = percentile(onlineWaits, 0.50)
		res.OnlineWaitP95 = percentile(onlineWaits, 0.95)
		res.OnlineWaitP99 = percentile(onlineWaits, 0.99)
		res.OnlineWaitMax = onlineWaits[len(onlineWaits)-1]
	}
	sort.Float64s(onlineQueueAll)
	if len(onlineQueueAll) > 0 {
		res.OnlineQueueP50All = percentile(onlineQueueAll, 0.50)
		res.OnlineQueueP95All = percentile(onlineQueueAll, 0.95)
		res.OnlineQueueP99All = percentile(onlineQueueAll, 0.99)
		res.OnlineQueueMaxAll = onlineQueueAll[len(onlineQueueAll)-1]
	}
	return res
}

// warmGroup 按 80/20 把预热页划成公开/登录后两组（与 300 页清单口径一致）：
// 前 80% 公开页，后 20% 登录后页。仅用于仿真内记录分组标签；
// 调度不跨组混合是 warmup.Plan 的职责。
func warmGroup(idx, n int) string {
	if n <= 0 {
		return "public"
	}
	if float64(idx) >= float64(n)*0.8 {
		return "auth"
	}
	return "public"
}

func rate(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}
