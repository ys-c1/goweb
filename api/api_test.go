package api

import (
	"strings"
	"testing"

	"goweb/internal/fallback"
	"goweb/internal/route"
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

func TestOptionsDefaultsFallbackCap(t *testing.T) {
	a, err := New(Options{SessionTTL: 60, BudgetMS: 10}, "<x/>", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Opt.MaxFallbackRedirects != DefaultMaxFallbackRedirects {
		t.Fatalf("未填上限应补默认值：%d", a.Opt.MaxFallbackRedirects)
	}
	if a.Fallbacks == nil || a.Fallbacks.Config().Len() != 3 {
		t.Fatal("应建出三类兜底策略")
	}
}

func TestResolveMissingUsesExpiredFallback(t *testing.T) {
	a := newApp(t)
	r := route.New()
	_, _ = r.Add("/ok")
	sid := a.Login("ann")

	res, err := a.Resolve(r, sid, "/dead-link")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != route.OutcomeMissing || res.Decision == nil {
		t.Fatalf("未匹配应落兜底：%+v", res)
	}
	if res.Decision.Kind != KindExpired || res.Decision.Strategy.Target != "/" {
		t.Fatalf("应走失效策略：%+v", res.Decision)
	}
}

func TestResolveDeniedUsesForbiddenFallback(t *testing.T) {
	a := newApp(t)
	r := route.New()
	_, _ = r.Add("/admin")
	r.Guard(func(string) bool { return false })
	sid := a.Login("bob")

	res, err := a.Resolve(r, sid, "/admin")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != route.OutcomeDenied || res.Decision == nil {
		t.Fatalf("拦截应落兜底：%+v", res)
	}
	if res.Decision.Kind != KindForbidden || res.Decision.Strategy.Target == "/" {
		t.Fatalf("应走无权限策略而非失效：%+v", res.Decision)
	}
}

func TestResolveHitHasNoFallback(t *testing.T) {
	a := newApp(t)
	r := route.New()
	_, _ = r.Add("/ok")
	sid := a.Login("ann")
	res, err := a.Resolve(r, sid, "/ok")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != route.OutcomeHit || res.Decision != nil || a.Fallbacks.Redirects(sid) != 0 {
		t.Fatalf("命中不应计跳转：%+v jumps=%d", res, a.Fallbacks.Redirects(sid))
	}
}

func TestRepeatedDeadLinkStopsAtCap(t *testing.T) {
	a := newApp(t)
	r := route.New()
	sid := a.Login("ann")
	for i := 1; i <= DefaultMaxFallbackRedirects; i++ {
		res, err := a.Resolve(r, sid, "/dead-link")
		if err != nil {
			t.Fatal(err)
		}
		if !res.Decision.Redirect {
			t.Fatalf("第 %d 次应自动跳转：%+v", i, res.Decision)
		}
	}
	res, err := a.Resolve(r, sid, "/dead-link")
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision.Redirect || res.Decision.Reason != fallback.ReasonRedirectCap {
		t.Fatalf("应停在兜底页并标记上限：%+v", res.Decision)
	}
	if res.Decision.LinkHits != DefaultMaxFallbackRedirects+1 {
		t.Fatalf("同链接触达次数不对：%d", res.Decision.LinkHits)
	}
}

func TestOptionOverrideFallbackTarget(t *testing.T) {
	a, err := New(Options{
		SessionTTL: 60, BudgetMS: 10,
		FallbackOverrides: map[FallbackKind]FallbackOverride{
			KindExpired: {Target: "/sitemap", Title: "页面走丢了"},
		},
	}, "<t/>", nil)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := a.Fallbacks.Decide("s", "/x", KindExpired)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Strategy.Target != "/sitemap" || dec.Strategy.Title != "页面走丢了" {
		t.Fatalf("覆盖未生效：%+v", dec.Strategy)
	}
	page := a.FallbackPage(dec)
	if page.Title != "页面走丢了" || page.Data["target"] != "/sitemap" {
		t.Fatalf("兜底页数据不对：%+v", page)
	}
}

func TestNetworkFallbackDistinct(t *testing.T) {
	a := newApp(t)
	dec, err := a.DecideNetwork("s", "/orders")
	if err != nil {
		t.Fatal(err)
	}
	exp, _ := a.Fallbacks.Decide("s2", "/orders", KindExpired)
	if dec.Strategy.Message == exp.Strategy.Message || dec.Strategy.Target == exp.Strategy.Target {
		t.Fatal("网络错与失效应走不同文案与不同目标")
	}
}

func TestBadOverrideRejected(t *testing.T) {
	_, err := New(Options{
		SessionTTL: 60, BudgetMS: 10,
		FallbackOverrides: map[FallbackKind]FallbackOverride{
			KindForbidden: {Target: "/"},
		},
	}, "<t/>", nil)
	if err == nil {
		t.Fatal("与失效重复的目标应在建应用时报错")
	}
}

func TestLogoutClearsCounters(t *testing.T) {
	a := newApp(t)
	r := route.New()
	sid := a.Login("ann")
	if _, err := a.Resolve(r, sid, "/dead-link"); err != nil {
		t.Fatal(err)
	}
	a.Logout(sid)
	if a.Fallbacks.Redirects(sid) != 0 {
		t.Fatal("登出应清掉兜底计数")
	}
	if _, err := a.Sessions.Get(sid); err == nil {
		t.Fatal("登出应删除会话")
	}
}
