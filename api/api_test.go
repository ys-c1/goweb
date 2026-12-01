package api

import (
	"strings"
	"testing"
)

func newApp(t *testing.T) *App {
	t.Helper()
	layout := "<t>{{title}}</t><b>{{slot:body}}</b>{{partial:foot}}"
	a, err := New(DefaultOptions(), layout, map[string]string{"foot": "<f/>"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRenderSlotsAndPartials(t *testing.T) {
	a := newApp(t)
	h, err := a.Render(Page{Title: "首页", Data: map[string]any{"n": 3}},
		map[string]string{"body": "<p>{{n}}</p>"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h, "<p>3</p>") || !strings.Contains(h, "<f/>") {
		t.Fatalf("渲染结果不对：%s", h)
	}
}

func TestFormCollectsAll(t *testing.T) {
	a := newApp(t)
	page := Page{Forms: []Field{
		{Name: "email", Label: "邮箱", Rule: "required,email"},
		{Name: "age", Label: "年龄", Rule: "int"},
	}}
	errs, _, err := a.Submit(page, map[string]string{"email": "x", "age": "abc"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 2 {
		t.Fatalf("应收集两条错误，实为 %v", errs)
	}
}

func TestSessionExpiry(t *testing.T) {
	a := newApp(t)
	id := a.Login("bob")
	if _, err := a.Sessions.Get(id); err != nil {
		t.Fatalf("刚建的会话应有效：%v", err)
	}
	if _, err := a.Sessions.Get("nope"); err == nil {
		t.Fatal("不存在的会话应报错")
	}
}

func TestAggregatePartialFailure(t *testing.T) {
	a := newApp(t)
	a.Opt.BudgetMS = 30
	rs, ok, failed := a.Aggregate([]Call{
		{Name: "fast", Fn: func() (string, error) { return "1", nil }},
	})
	if len(rs) != 1 || ok != 1 || len(failed) != 0 {
		t.Fatalf("聚合结果不对：ok=%d failed=%v", ok, failed)
	}
}
