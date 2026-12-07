package route

import "testing"

func TestMatchParams(t *testing.T) {
	r := New()
	if _, err := r.Add("/user/:id/orders"); err != nil {
		t.Fatal(err)
	}
	idx, params, ok, blocked := r.Resolve("/user/42/orders")
	if idx != 0 || !ok || blocked || len(params) != 1 || params[0].Value != "42" {
		t.Fatalf("解析不对：idx=%d ok=%v blocked=%v params=%v", idx, ok, blocked, params)
	}
}

func TestGuardBlocks(t *testing.T) {
	r := New()
	_, _ = r.Add("/admin")
	// 始终拦截
	r.Guard(func(string) bool { return false })
	_, _, ok, blocked := r.Resolve("/admin")
	if ok || !blocked {
		t.Fatalf("守卫应拦截：ok=%v blocked=%v", ok, blocked)
	}
}

func TestNoRoute(t *testing.T) {
	r := New()
	_, _ = r.Add("/a/b")
	if idx, _, ok, _ := r.Resolve("/a"); ok || idx != -1 {
		t.Fatalf("不应命中：idx=%d ok=%v", idx, ok)
	}
}

func TestRankOrder(t *testing.T) {
	r := New()
	_, _ = r.Add("/a/b/c")
	_, _ = r.Add("/x")
	_, _ = r.Add("/a/b")
	got := r.Rank()
	if got[0] != "/x" || got[1] != "/a/b" || got[2] != "/a/b/c" {
		t.Fatalf("排序不对：%v", got)
	}
}

func TestRejectBadPattern(t *testing.T) {
	r := New()
	if _, err := r.Add("no-slash"); err == nil {
		t.Fatal("缺斜杠应报错")
	}
}

func TestProtectedPatternsAndMatch(t *testing.T) {
	r := New()
	_, _ = r.Add("/")
	_, _ = r.Add("/account")
	r.Guard(func(string) bool { return true })
	_, _ = r.Add("/product/:id")
	_, _ = r.Add("/admin")
	r.Guard(func(string) bool { return false })

	protected := r.ProtectedPatterns()
	if len(protected) != 2 || protected[0] != "/account" || protected[1] != "/admin" {
		t.Fatalf("受保护模式不对：%v", protected)
	}
	params, ok := MatchPattern("/product/:id", "/product/7")
	if !ok || len(params) != 1 || params[0].Value != "7" {
		t.Fatalf("导出匹配不对：%v %v", params, ok)
	}
	if _, ok := MatchPattern("/account", "/account/x"); ok {
		t.Fatal("段数不同不应匹配")
	}
}
