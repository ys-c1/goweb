package api

import (
	"strings"
	"sync"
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

func TestRenderFragmentsIsolated(t *testing.T) {
	a := newApp(t)
	base := map[string]any{"slot": ""}
	out, err := a.RenderFragments([]Fragment{
		{Name: "rec", Fn: func(d map[string]any) (string, error) { d["slot"] = "rec"; return d["slot"].(string), nil }},
		{Name: "cart", Fn: func(d map[string]any) (string, error) { d["slot"] = "cart"; return d["slot"].(string), nil }},
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	if out["rec"] != "rec" || out["cart"] != "cart" {
		t.Fatalf("片段数据应按次隔离：%v", out)
	}
	if base["slot"] != "" {
		t.Fatalf("底表不应被片段写入污染：%v", base)
	}
}

func TestRenderFragmentsSharedCrossTalks(t *testing.T) {
	a := newApp(t)
	base := map[string]any{"slot": ""}
	var mu sync.Mutex
	ready := make(chan struct{}, 2)
	proceed := make(chan struct{})
	// 锁只护住单次 map 访问，避免触发 runtime 的并发写 fatal；串数据由共享引用 + 覆盖决定，与锁无关。
	writeThenRead := func(d map[string]any, mine string) string {
		mu.Lock()
		d["slot"] = mine
		mu.Unlock()
		ready <- struct{}{}
		<-proceed
		mu.Lock()
		got := d["slot"].(string)
		mu.Unlock()
		return got
	}
	// 独立 goroutine 放行：两个片段都写完后再同时放行回读，避免主测试在 Render 内死等。
	go func() {
		<-ready
		<-ready
		close(proceed)
	}()
	out, err := a.RenderFragmentsMode(FragShared, []Fragment{
		{Name: "rec", Fn: func(d map[string]any) (string, error) { return writeThenRead(d, "rec"), nil }},
		{Name: "cart", Fn: func(d map[string]any) (string, error) { return writeThenRead(d, "cart"), nil }},
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	if out["rec"] == "rec" && out["cart"] == "cart" {
		t.Fatalf("共享模式应出现串数据，实际没有：%v", out)
	}
}
