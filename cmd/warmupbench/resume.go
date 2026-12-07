package main

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"goweb/internal/warmup"
)

// errSimulatedFail 是续做演示里注入的批次失败。
var errSimulatedFail = errors.New("simulated batch render failure")

// ResumeStep 记录续做演示的一个阶段。
type ResumeStep struct {
	Phase          int      `json:"phase"`
	Concurrency    int      `json:"concurrency"`
	RenderCalls    int      `json:"render_calls"`
	Succeeded      int      `json:"succeeded"`
	Skipped        int      `json:"skipped"`
	Failed         []string `json:"failed"`
	MaxInFlight    int      `json:"max_in_flight"`
	CheckpointDone int      `json:"checkpoint_done"`
	CheckpointFail int      `json:"checkpoint_failed"`
}

// ResumeDemoResult 是断点续做演示的核对结果。
type ResumeDemoResult struct {
	CheckpointPath string       `json:"checkpoint_path"`
	Targets        int          `json:"targets"`
	BatchSize      int          `json:"batch_size"`
	FailBatchPaths []string     `json:"fail_batch_paths"`
	Steps          []ResumeStep `json:"steps"`
	// NoRedoDone 为 true 表示第二阶段没有重复渲染任何第一阶段已成功的页。
	NoRedoDone bool `json:"no_redo_done"`
	// AllRecovered 为 true 表示第二阶段结束后全部 12 页 done。
	AllRecovered bool `json:"all_recovered"`
}

// RunResumeDemo 用真实 warmup.Runner + FileCheckpoint 跑两阶段：
// 第一阶段让一个完整批次（规划中的第 2 批，4 页）渲染失败（MaxAttempts=1），
// 断点落盘；第二阶段换一个新 Runner 实例（模拟进程重启）、同一断点文件、渲染恢复，
// 核对已成功页被跳过、失败批只重跑一次。
func RunResumeDemo(dir string) (*ResumeDemoResult, error) {
	const batchSize = 4
	// 16 页：公开 8 + 登录后 8；批大小 4 时每组恰好切成两个完整批次，
	// plan.Batches[1] 是公开组的尾部完整批（4 页），用作注入失败批。
	targets := []warmup.Target{
		{Path: "/public/home", Group: warmup.GroupPublic, Heat: 100},
		{Path: "/public/hot-1", Group: warmup.GroupPublic, Heat: 90},
		{Path: "/public/hot-2", Group: warmup.GroupPublic, Heat: 80},
		{Path: "/public/blog/a", Group: warmup.GroupPublic, Heat: 30},
		{Path: "/public/blog/b", Group: warmup.GroupPublic, Heat: 20},
		{Path: "/public/blog/c", Group: warmup.GroupPublic, Heat: 18},
		{Path: "/public/blog/d", Group: warmup.GroupPublic, Heat: 12},
		{Path: "/public/cold-1", Group: warmup.GroupPublic, Heat: 10},
		{Path: "/auth/orders", Group: warmup.GroupAuth, Heat: 70},
		{Path: "/auth/account", Group: warmup.GroupAuth, Heat: 60},
		{Path: "/auth/wallet", Group: warmup.GroupAuth, Heat: 40},
		{Path: "/auth/settings", Group: warmup.GroupAuth, Heat: 25},
		{Path: "/auth/messages", Group: warmup.GroupAuth, Heat: 15},
		{Path: "/auth/support", Group: warmup.GroupAuth, Heat: 10},
		{Path: "/auth/audit", Group: warmup.GroupAuth, Heat: 8},
		{Path: "/auth/admin", Group: warmup.GroupAuth, Heat: 5},
	}
	plan, err := warmup.BuildPlan(targets, warmup.PlanOptions{BatchSize: batchSize})
	if err != nil {
		return nil, err
	}
	// 找一个包含 4 页的批次作为“失败批”（默认规划下 batch1 即第 2 批）。
	failBatch := plan.Batches[1]
	failSet := map[string]bool{}
	failPaths := make([]string, 0, len(failBatch.Targets))
	for _, t := range failBatch.Targets {
		failSet[t.Path] = true
		failPaths = append(failPaths, t.Path)
	}

	ckptPath := filepath.Join(dir, "warmup-resume-checkpoint.json")
	_ = removeFile(ckptPath)

	res := &ResumeDemoResult{CheckpointPath: ckptPath, Targets: len(targets),
		BatchSize: batchSize, FailBatchPaths: failPaths}

	var (
		mu        sync.Mutex
		callCount = map[string]int{}
	)
	makeRender := func(flaky bool) warmup.RenderFunc {
		return func(_ context.Context, t warmup.Target) error {
			mu.Lock()
			callCount[t.Path]++
			mu.Unlock()
			// 模拟极小渲染耗时，让并发峰值可观测。
			time.Sleep(2 * time.Millisecond)
			if flaky && failSet[t.Path] {
				return errSimulatedFail
			}
			return nil
		}
	}

	// ---- 阶段 1：失败一批 ----
	ck1 := warmup.NewFileCheckpoint(ckptPath)
	r1 := warmup.NewRunner(warmup.Options{
		Concurrency:  2,
		Plan:         warmup.PlanOptions{BatchSize: batchSize},
		MaxAttempts:  1,
		RetryBackoff: func(int) time.Duration { return 0 },
		Checkpoint:   ck1,
	})
	rep1, err := r1.Run(context.Background(), targets, makeRender(true))
	if err != nil {
		return nil, err
	}
	prog1, err := ck1.Load(context.Background(), rep1.RunID)
	if err != nil {
		return nil, err
	}
	res.Steps = append(res.Steps, ResumeStep{
		Phase: 1, Concurrency: 2, RenderCalls: totalCalls(callCount),
		Succeeded: rep1.Succeeded, Skipped: rep1.Skipped, Failed: append([]string(nil), rep1.Failed...),
		MaxInFlight:    rep1.MaxInFlight,
		CheckpointDone: prog1.Done(),
		CheckpointFail: countStatus(prog1, warmup.StatusFailed),
	})

	// ---- 阶段 2：新进程实例 + 同一断点文件，渲染恢复 ----
	// 记录阶段 1 已成功的页：这些页在阶段 2 绝不能再被渲染。
	doneAfterPhase1 := map[string]bool{}
	for pth, ps := range prog1.Pages {
		if ps.Status == warmup.StatusDone {
			doneAfterPhase1[pth] = true
		}
	}
	callsBeforePhase2 := snapshotCalls(callCount)
	ck2 := warmup.NewFileCheckpoint(ckptPath) // 全新 store 实例，模拟进程重启
	r2 := warmup.NewRunner(warmup.Options{
		Concurrency:  4,
		Plan:         warmup.PlanOptions{BatchSize: batchSize},
		MaxAttempts:  3,
		RetryBackoff: func(int) time.Duration { return 0 },
		Checkpoint:   ck2,
	})
	rep2, err := r2.Run(context.Background(), targets, makeRender(false))
	if err != nil {
		return nil, err
	}
	prog2, err := ck2.Load(context.Background(), rep2.RunID)
	if err != nil {
		return nil, err
	}
	res.Steps = append(res.Steps, ResumeStep{
		Phase: 2, Concurrency: 4, RenderCalls: totalCalls(callCount) - totalCalls(callsBeforePhase2),
		Succeeded: rep2.Succeeded, Skipped: rep2.Skipped, Failed: append([]string(nil), rep2.Failed...),
		MaxInFlight:    rep2.MaxInFlight,
		CheckpointDone: prog2.Done(),
		CheckpointFail: countStatus(prog2, warmup.StatusFailed),
	})

	// 核对：阶段 2 只应渲染阶段 1 失败的页；阶段 1 已成功的页调用次数不增加。
	res.NoRedoDone = true
	for p := range doneAfterPhase1 {
		if callCount[p] != callsBeforePhase2[p] {
			res.NoRedoDone = false
		}
	}
	res.AllRecovered = prog2.Done() == len(targets) && len(rep2.Failed) == 0
	return res, nil
}

func totalCalls(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

func snapshotCalls(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func countStatus(p *warmup.Progress, st warmup.Status) int {
	n := 0
	for _, ps := range p.Pages {
		if ps.Status == st {
			n++
		}
	}
	return n
}
