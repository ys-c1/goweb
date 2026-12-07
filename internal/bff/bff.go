// Package bff 并发聚合多路下游，允许部分失败，整体受预算约束。
package bff

import (
	"context"
	"time"

	"goweb/internal/model"
)

// Aggregate 并发跑全部调用，超出预算的记为超时失败，已完成的照常返回。
func Aggregate(calls []model.Call, budget time.Duration) []model.Result {
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	type slot struct {
		idx int
		res model.Result
	}
	ch := make(chan slot, len(calls))
	for i, c := range calls {
		go func(i int, c model.Call) {
			type out struct {
				s string
				e error
			}
			done := make(chan out, 1)
			go func() {
				s, err := c.Fn()
				done <- out{s: s, e: err}
			}()
			select {
			case o := <-done:
				ch <- slot{idx: i, res: model.Result{Name: c.Name, Out: o.s, Err: o.e}}
			case <-ctx.Done():
				ch <- slot{idx: i, res: model.Result{Name: c.Name, Err: model.ErrBudget}}
			}
		}(i, c)
	}

	out := make([]model.Result, len(calls))
	got := 0
	for got < len(calls) {
		s := <-ch
		out[s.idx] = s.res
		got++
	}
	return out
}

// Degrade 统计失败路数，用于页面降级展示。
func Degrade(rs []model.Result) (ok int, failed []string) {
	for _, r := range rs {
		if r.Err != nil {
			failed = append(failed, r.Name)
			continue
		}
		ok++
	}
	return ok, failed
}

// Failures 返回失败路的完整结果（含 Err），供错误边界分类错误类型。
// Degrade 只回名字、丢掉了 Err，无法告诉用户是超时还是下游挂了；这里补上。
func Failures(rs []model.Result) []model.Result {
	var out []model.Result
	for _, r := range rs {
		if r.Err != nil {
			out = append(out, r)
		}
	}
	return out
}
