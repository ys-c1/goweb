package fallback

import (
	"errors"
	"strings"
	"testing"

	"goweb/internal/model"
)

func mustNew(t *testing.T, cfg Config, max int) *Decider {
	t.Helper()
	d, err := New(cfg, max)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestStrategyCountEqualsKindCount(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Len() != len(Kinds()) {
		t.Fatalf("默认策略数 %d 与可区分类型数 %d 不一致", cfg.Len(), len(Kinds()))
	}
	for _, k := range Kinds() {
		s, ok := cfg.Get(k)
		if !ok {
			t.Fatalf("缺少 %q 的策略", k)
		}
		if s.Title == "" || s.Message == "" || s.Target == "" {
			t.Fatalf("%q 的策略不完整：%+v", k, s)
		}
	}
}

func TestThreeKindsDistinctByCopyAndTarget(t *testing.T) {
	cfg := DefaultConfig()
	got := map[Kind]Strategy{}
	for _, k := range Kinds() {
		s, _ := cfg.Get(k)
		got[k] = s
	}
	if got[KindExpired].Message == got[KindForbidden].Message ||
		got[KindForbidden].Message == got[KindNetwork].Message ||
		got[KindExpired].Message == got[KindNetwork].Message {
		t.Fatal("三类兜底文案不应相同")
	}
	if got[KindExpired].Target == got[KindForbidden].Target ||
		got[KindForbidden].Target == got[KindNetwork].Target ||
		got[KindExpired].Target == got[KindNetwork].Target {
		t.Fatalf("三类跳转目标不应相同：%v", []string{
			got[KindExpired].Target, got[KindForbidden].Target, got[KindNetwork].Target})
	}
}

func TestDuplicateTargetRejected(t *testing.T) {
	cfg := DefaultConfig()
	_, err := cfg.Override(KindForbidden, Override{Target: "/"})
	if err == nil {
		t.Fatal("目标与失效重复应被拒")
	}
	if !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("应为参数错误：%v", err)
	}
}

func TestOverrideKeepsUnsetFields(t *testing.T) {
	cfg := DefaultConfig()
	base, _ := cfg.Get(KindExpired)
	next, err := cfg.Override(KindExpired, Override{Title: "自定义标题", Target: "/sitemap"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := next.Get(KindExpired)
	if got.Title != "自定义标题" || got.Message != base.Message || got.Target != "/sitemap" {
		t.Fatalf("只应覆盖标题与目标：%+v", got)
	}
	if orig, _ := cfg.Get(KindExpired); orig.Title != base.Title {
		t.Fatal("覆盖不应修改原配置")
	}
}

func TestOverrideUnknownKind(t *testing.T) {
	_, err := DefaultConfig().Override(Kind("nope"), Override{Title: "x"})
	if err == nil || !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("未知类型应报参数错误：%v", err)
	}
}

func TestCapStopsAfterFive(t *testing.T) {
	d := mustNew(t, DefaultConfig(), 5)
	for i := 1; i <= 5; i++ {
		dec, err := d.Decide("s1", "/dead-link", KindExpired)
		if err != nil {
			t.Fatal(err)
		}
		if !dec.Redirect || dec.SessionRedirects != i || dec.LinkHits != i {
			t.Fatalf("第 %d 次应自动跳转：%+v", i, dec)
		}
	}
	dec, err := d.Decide("s1", "/dead-link", KindExpired)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Redirect {
		t.Fatal("第六次应停止自动跳转")
	}
	if dec.Reason != ReasonRedirectCap {
		t.Fatalf("应标记达到上限：%q", dec.Reason)
	}
	if dec.SessionRedirects != 5 || dec.LinkHits != 6 {
		t.Fatalf("计数不对：jumps=%d hits=%d", dec.SessionRedirects, dec.LinkHits)
	}
	if dec.Target == "" {
		t.Fatal("停止自动跳转后仍应保留人工入口")
	}
}

func TestCapIsPerSession(t *testing.T) {
	d := mustNew(t, DefaultConfig(), 2)
	if _, err := d.Decide("a", "/x", KindExpired); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Decide("a", "/x", KindExpired); err != nil {
		t.Fatal(err)
	}
	dec, _ := d.Decide("b", "/x", KindExpired)
	if !dec.Redirect || d.Redirects("a") != 2 || d.Redirects("b") != 1 {
		t.Fatalf("会话计数应彼此独立：a=%d b=%d dec=%+v", d.Redirects("a"), d.Redirects("b"), dec)
	}
}

func TestKindsShareSessionBudget(t *testing.T) {
	d := mustNew(t, DefaultConfig(), 2)
	if _, err := d.Decide("s", "/a", KindExpired); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Decide("s", "/b", KindForbidden); err != nil {
		t.Fatal(err)
	}
	dec, _ := d.Decide("s", "/c", KindNetwork)
	if dec.Redirect || dec.SessionRedirects != 2 {
		t.Fatalf("上限应按会话合计：%+v", dec)
	}
}

func TestForgetResetsSession(t *testing.T) {
	d := mustNew(t, DefaultConfig(), 1)
	if _, err := d.Decide("s", "/x", KindExpired); err != nil {
		t.Fatal(err)
	}
	d.Forget("s")
	dec, _ := d.Decide("s", "/x", KindExpired)
	if !dec.Redirect || dec.SessionRedirects != 1 {
		t.Fatalf("回收后应重新计数：%+v", dec)
	}
}

func TestEmptySessionRejected(t *testing.T) {
	d := mustNew(t, DefaultConfig(), 5)
	if _, err := d.Decide("", "/x", KindExpired); err == nil || !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("空会话 ID 应报错，否则匿名访客共用预算：%v", err)
	}
}

func TestNewRejectsBadArgs(t *testing.T) {
	if _, err := New(DefaultConfig(), 0); err == nil {
		t.Fatal("上限为零应报错")
	}
	bad := DefaultConfig()
	bad.m = map[Kind]Strategy{KindExpired: bad.m[KindExpired]}
	if _, err := New(bad, 5); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("策略缺失应报错：%v", err)
	}
}
