package warmup

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// RenderFunc 渲染并预热一个页面；返回 nil 表示预热成功。
// 实现方通常是一次带超时的 SSR HTTP 调用，或本地渲染函数。
type RenderFunc func(ctx context.Context, t Target) error

// TrafficGauge 由线上服务路径上报当前在途的正常请求数，
// 预热让路策略据此决定是否暂停派发。
type TrafficGauge interface {
	OnlineInFlight() int
}

// TrafficCounter 是 TrafficGauge 的原子计数实现，供服务端在
// 正常请求进入/离开渲染环节时 Add(+1)/Add(-1)。
type TrafficCounter struct {
	n atomic.Int64
}

// Add 增减在途线上请求数。
func (c *TrafficCounter) Add(delta int64) { c.n.Add(delta) }

// OnlineInFlight 实现 TrafficGauge。
func (c *TrafficCounter) OnlineInFlight() int { return int(c.n.Load()) }

// YieldPolicy 是“预热给线上流量让路”的策略。
//
// 当线上在途请求数达到 Watermark 时，预热 worker 在派发下一页前阻塞等待，
// 不再新增预热渲染；已在途的预热请求不取消，跑完即止。线上回落到 Resume
// （滞回阈值，避免在水位附近反复抖动）以下后恢复派发。
type YieldPolicy struct {
	// Watermark 线上在途数 ≥ 该值即让路；<=0 表示关闭让路。
	Watermark int
	// Resume 线上在途数 < 该值才恢复；<=0 时取 Watermark。
	Resume int
	// Poll 轮询水位的间隔，默认 10ms。
	Poll time.Duration
	// OnYield 每次进入让路状态时回调（观测用），可为 nil。
	OnYield func(onlineInFlight int)
}

func (y *YieldPolicy) resumeThreshold() int {
	if y.Resume > 0 {
		return y.Resume
	}
	return y.Watermark
}

// wait 阻塞到允许派发或 ctx 取消。每次进入先读一次水位，避免无谓等待。
func (y *YieldPolicy) wait(ctx context.Context, g TrafficGauge) error {
	if y == nil || y.Watermark <= 0 || g == nil {
		return nil
	}
	poll := y.Poll
	if poll <= 0 {
		poll = 10 * time.Millisecond
	}
	resume := y.resumeThreshold()
	yielding := false
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		n := g.OnlineInFlight()
		if !yielding {
			if n >= y.Watermark {
				yielding = true
				if y.OnYield != nil {
					y.OnYield(n)
				}
			} else {
				return nil
			}
		} else if n < resume {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func updateMax(m *atomic.Int64, v int64) {
	for {
		old := m.Load()
		if v <= old || m.CompareAndSwap(old, v) {
			return
		}
	}
}

// EventType 标识预热过程事件。
type EventType string

const (
	EvRunStart   EventType = "run_start"
	EvBatchStart EventType = "batch_start"
	EvPageStart  EventType = "page_start"
	EvPageDone   EventType = "page_done"
	EvPageFail   EventType = "page_failed"
	EvBatchDone  EventType = "batch_done"
	EvYield      EventType = "yield"
	EvRunDone    EventType = "run_done"
)

// Event 是一次预热运行的观测事件。
type Event struct {
	Type        EventType
	RunID       string
	Batch       int
	Group       Group
	Path        string
	Attempt     int
	MaxInFlight int
	Elapsed     time.Duration
	Err         error
}

// Options 是 Runner 的参数。
type Options struct {
	// Concurrency 预热并发上限 C：同一时刻最多 C 个页面在渲染。
	// <=0 表示不限量（所有目标同时派发，复现事故版）。
	Concurrency int
	// PlanOptions 规划参数（批大小、分组顺序）。
	Plan PlanOptions
	// MaxAttempts 单页最大尝试次数（含首次），默认 3。
	MaxAttempts int
	// RetryBackoff 第 attempt 次失败后的退避；nil 用默认指数退避。
	RetryBackoff func(attempt int) time.Duration
	// Yield 让路策略；nil 或 Watermark<=0 表示不让路。
	Yield *YieldPolicy
	// Traffic 线上在途水位来源；Yield 开启时必传，否则让路不生效。
	Traffic TrafficGauge
	// Checkpoint 断点存储；nil 表示仅内存（不跨进程续做）。
	Checkpoint CheckpointStore
	// RunID 断点运行 ID；空则按目标内容哈希生成。
	RunID string
	// OnEvent 事件回调（CLI 进度/测试断言用），可为 nil。
	OnEvent func(Event)
	// Now 时钟注入（测试用）。
	Now func() time.Time
}

func (o Options) normalized() Options {
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = 3
	}
	if o.RetryBackoff == nil {
		o.RetryBackoff = func(attempt int) time.Duration {
			d := 50 * time.Millisecond << minInt(attempt-1, 4) // 50,100,200,400,800ms
			if d > 2*time.Second {
				d = 2 * time.Second
			}
			return d
		}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	o.Plan = o.Plan.normalized()
	return o
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Report 是一次运行的结果汇总。
type Report struct {
	RunID       string        `json:"run_id"`
	Total       int           `json:"total"`
	Skipped     int           `json:"skipped"` // 断点中已完成、本次跳过
	Succeeded   int           `json:"succeeded"`
	Failed      []string      `json:"failed"`
	Batches     int           `json:"batches"`
	Concurrency int           `json:"concurrency"` // 实际配置上限（0 表示不限）
	MaxInFlight int           `json:"max_in_flight"`
	StartedAt   time.Time     `json:"started_at"`
	FinishedAt  time.Time     `json:"finished_at"`
	Duration    time.Duration `json:"duration"`
}

// Runner 执行预热计划。
type Runner struct {
	opt Options
}

// NewRunner 建 Runner。
func NewRunner(opt Options) *Runner { return &Runner{opt: opt.normalized()} }

func (r *Runner) emit(ev Event) {
	if r.opt.OnEvent != nil {
		r.opt.OnEvent(ev)
	}
}

// Run 规划并执行预热；断点中的 done 页直接跳过。
// 页面级失败被收集进 Report.Failed（并落 failed 断点），
// 只有上下文取消/断点存储故障等基础设施错误才返回 error。
func (r *Runner) Run(ctx context.Context, targets []Target, render RenderFunc) (*Report, error) {
	if render == nil {
		return nil, ErrBadOption // 没有渲染函数无法预热
	}
	o := r.opt
	started := o.Now()

	plan, err := BuildPlan(targets, o.Plan)
	if err != nil {
		return nil, err
	}
	runID := o.RunID
	if runID == "" {
		runID = RunIDFor(targets)
	}

	// 载入/初始化断点。
	var prog *Progress
	if o.Checkpoint != nil {
		prog, err = o.Checkpoint.Load(ctx, runID)
		if err != nil {
			return nil, err
		}
	}
	if prog == nil {
		paths := make([]string, 0, len(plan.Ordered))
		for _, t := range plan.Ordered {
			paths = append(paths, t.Path)
		}
		prog = NewProgress(runID, paths, started)
		if o.Checkpoint != nil {
			if err := o.Checkpoint.Save(ctx, prog); err != nil {
				return nil, err
			}
		}
	}

	// prog 会被多个 worker 并发更新并序列化，用一把锁保护。
	var progMu sync.Mutex
	commit := func(pth string, st PageState) {
		progMu.Lock()
		prog.Pages[pth] = st
		prog.Revision++
		prog.UpdatedAt = o.Now()
		if o.Checkpoint != nil {
			if err := o.Checkpoint.Save(ctx, prog); err != nil {
				// 落盘失败不中断本次预热：内存状态仍在；经事件暴露。
				r.emit(Event{Type: EvPageFail, RunID: runID, Path: pth, Err: err})
			}
		}
		progMu.Unlock()
	}

	// 让路策略复制一份，挂上本 Run 的事件回调，避免改用户传入的策略对象。
	var yield *YieldPolicy
	if o.Yield != nil && o.Yield.Watermark > 0 {
		yp := *o.Yield
		yp.OnYield = func(n int) {
			r.emit(Event{Type: EvYield, RunID: runID, MaxInFlight: n})
		}
		yield = &yp
	}

	rep := &Report{RunID: runID, Total: len(plan.Ordered), Batches: len(plan.Batches),
		Concurrency: o.Concurrency, Failed: []string{}, StartedAt: started}

	var inFlight, maxFlight atomic.Int64
	var reportMu sync.Mutex

	// 并发闸门：cap<=0 时容量取目标数，即不限量（事故版）。
	capacity := o.Concurrency
	if capacity <= 0 || capacity > len(plan.Ordered) {
		capacity = len(plan.Ordered)
	}
	sem := make(chan struct{}, capacity)

	r.emit(Event{Type: EvRunStart, RunID: runID})

	for bi := range plan.Batches {
		batch := plan.Batches[bi]
		r.emit(Event{Type: EvBatchStart, RunID: runID, Batch: batch.Index, Group: batch.Group})

		var wg sync.WaitGroup
		for _, t := range batch.Targets {
			progMu.Lock()
			st := prog.Pages[t.Path]
			progMu.Unlock()
			if st.Status == StatusDone {
				rep.Skipped++
				r.emit(Event{Type: EvPageDone, RunID: runID, Batch: batch.Index,
					Group: batch.Group, Path: t.Path, Attempt: st.Attempts})
				continue
			}
			wg.Add(1)
			go func(t Target) {
				defer wg.Done()

				// 1) 让路：线上压力高时在派发前等待（不占并发闸门）。
				if yield != nil {
					if werr := yield.wait(ctx, o.Traffic); werr != nil {
						return // 上下文取消：该页保持 pending，下次续做。
					}
				}

				// 2) 并发上限闸门：拿到令牌才真正调用渲染。
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					return
				}
				// 令牌获取与取消可能同时就绪（select 随机选择），
				// 拿到令牌后再确认一次上下文，避免取消后仍发起渲染。
				if err := ctx.Err(); err != nil {
					<-sem
					return
				}
				cur := inFlight.Add(1)
				updateMax(&maxFlight, cur)
				defer func() {
					inFlight.Add(-1)
					<-sem
				}()

				// 3) 带重试的渲染。
				var lastErr error
				attempts := 0
				for attempt := 1; attempt <= o.MaxAttempts; attempt++ {
					attempts = attempt
					r.emit(Event{Type: EvPageStart, RunID: runID, Batch: batch.Index,
						Group: t.Group, Path: t.Path, Attempt: attempt, MaxInFlight: int(maxFlight.Load())})
					if rerr := render(ctx, t); rerr == nil {
						lastErr = nil
						break
					} else {
						lastErr = rerr
						if attempt < o.MaxAttempts {
							select {
							case <-time.After(o.RetryBackoff(attempt)):
							case <-ctx.Done():
								return
							}
						}
					}
				}

				// 4) 落断点 + 汇总。
				now := o.Now()
				commit(t.Path, PageState{
					Status:    pageStatus(lastErr == nil),
					Attempts:  attempts,
					LastError: errString(lastErr),
					UpdatedAt: now,
				})

				reportMu.Lock()
				if lastErr == nil {
					rep.Succeeded++
					r.emit(Event{Type: EvPageDone, RunID: runID, Batch: batch.Index,
						Group: t.Group, Path: t.Path, Attempt: attempts,
						MaxInFlight: int(maxFlight.Load()), Elapsed: now.Sub(started)})
				} else {
					rep.Failed = append(rep.Failed, t.Path)
					r.emit(Event{Type: EvPageFail, RunID: runID, Batch: batch.Index,
						Group: t.Group, Path: t.Path, Attempt: attempts,
						MaxInFlight: int(maxFlight.Load()), Err: lastErr, Elapsed: now.Sub(started)})
				}
				reportMu.Unlock()
			}(t)
		}
		wg.Wait()
		r.emit(Event{Type: EvBatchDone, RunID: runID, Batch: batch.Index, Group: batch.Group,
			Elapsed: o.Now().Sub(started)})
	}

	rep.MaxInFlight = int(maxFlight.Load())
	rep.FinishedAt = o.Now()
	rep.Duration = rep.FinishedAt.Sub(started)
	r.emit(Event{Type: EvRunDone, RunID: runID, Elapsed: rep.Duration, MaxInFlight: rep.MaxInFlight})
	return rep, nil
}

func pageStatus(ok bool) Status {
	if ok {
		return StatusDone
	}
	return StatusFailed
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
