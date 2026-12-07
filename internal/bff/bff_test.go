package bff

import (
	"errors"
	"testing"
	"time"

	"goweb/internal/model"
)

func TestFailuresKeepsError(t *testing.T) {
	down := errors.New("下游 500")
	rs := Aggregate([]model.Call{
		{Name: "ok", Fn: func() (string, error) { return "1", nil }},
		{Name: "boom", Fn: func() (string, error) { return "", down }},
		{Name: "slow", Fn: func() (string, error) { time.Sleep(60 * time.Millisecond); return "x", nil }},
	}, 20*time.Millisecond)

	failed := Failures(rs)
	if len(failed) != 2 {
		t.Fatalf("应有两路失败，实为 %d：%+v", len(failed), failed)
	}
	got := map[string]error{}
	for _, r := range failed {
		got[r.Name] = r.Err
	}
	if !errors.Is(got["boom"], down) {
		t.Fatalf("下游错误应原样保留以便分类：%v", got["boom"])
	}
	if !errors.Is(got["slow"], model.ErrBudget) {
		t.Fatalf("超时路应保留 ErrBudget 以便归为 timeout：%v", got["slow"])
	}

	ok, names := Degrade(rs)
	if ok != 1 || len(names) != 2 {
		t.Fatalf("Degrade 统计不对：ok=%d names=%v", ok, names)
	}
}
