package route

import (
	"errors"
	"testing"

	"goweb/internal/model"
)

func TestMatchParams(t *testing.T) {
	r := New()
	if _, err := r.Add("/user/:id/orders"); err != nil {
		t.Fatal(err)
	}
	idx, params, verdict, found := r.Resolve("/user/42/orders")
	if idx != 0 || !found || verdict != VerdictAllow || len(params) != 1 || params[0].Value != "42" {
		t.Fatalf("解析不对：idx=%d found=%v verdict=%v params=%v", idx, found, verdict, params)
	}
}

func TestGuardBlocks(t *testing.T) {
	r := New()
	_, _ = r.Add("/admin")
	r.Guard(func(string) Verdict { return VerdictLogin })
	_, _, verdict, found := r.Resolve("/admin")
	if !found || !verdict.Blocked() || verdict != VerdictLogin {
		t.Fatalf("守卫应拦截到登录页：found=%v verdict=%v", found, verdict)
	}
}

func TestEachStateHasOwnVerdict(t *testing.T) {
	r := New()
	// Guard 挂在最近注册的路由上，因此 Add 与 Guard 必须交替。
	_, _ = r.Add("/a")
	r.Guard(func(string) Verdict { return VerdictLogin })
	_, _ = r.Add("/b")
	r.Guard(func(string) Verdict { return VerdictExpired })
	_, _ = r.Add("/c")
	r.Guard(func(string) Verdict { return VerdictRetry })

	for _, tc := range []struct {
		path string
		want Verdict
	}{
		{"/a", VerdictLogin},
		{"/b", VerdictExpired},
		{"/c", VerdictRetry},
	} {
		_, _, got, found := r.Resolve(tc.path)
		if !found || got != tc.want {
			t.Fatalf("%s 应判定为 %v，实为 %v (found=%v)", tc.path, tc.want, got, found)
		}
	}
}

func TestNilGuardIsNotPassThrough(t *testing.T) {
	r := New()
	_, _ = r.Add("/x")
	r.Guard(nil)
	_, _, verdict, found := r.Resolve("/x")
	if !found || verdict != VerdictRetry {
		t.Fatalf("缺失守卫不能放行也不能卡死：found=%v verdict=%v", found, verdict)
	}
}

func TestNoRoute(t *testing.T) {
	r := New()
	_, _ = r.Add("/a/b")
	if idx, _, _, found := r.Resolve("/a"); found || idx != -1 {
		t.Fatalf("不应命中：idx=%d found=%v", idx, found)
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

func TestGateVerdictCoversEveryFailurePath(t *testing.T) {
	cases := []struct {
		name  string
		check func() error
		want  Verdict
	}{
		{"有效", func() error { return nil }, VerdictAllow},
		{"未登录", func() error { return model.ErrNoSession }, VerdictLogin},
		{"已过期", func() error { return model.ErrSessionExpired }, VerdictExpired},
		{"校验失败", func() error { return model.ErrSessionCheck }, VerdictRetry},
		{"未知错误", func() error { return errors.New("下游 502") }, VerdictRetry},
		{"校验器缺失", nil, VerdictRetry},
	}
	for _, tc := range cases {
		if got := (Gate{Check: tc.check}).Verdict(); got != tc.want {
			t.Fatalf("%s：应判定 %v，实为 %v", tc.name, tc.want, got)
		}
	}
}

func TestGateExpiredRenewsInsteadOfKicking(t *testing.T) {
	var renewed int
	g := Gate{
		Check:   func() error { return model.ErrSessionExpired },
		RenewFn: func() error { renewed++; return nil },
	}
	verdict, action := g.Resolve()
	if verdict != VerdictAllow || action != ActionAllow {
		t.Fatalf("刚续期成功应放行，不能误踢：verdict=%v action=%v", verdict, action)
	}
	if renewed != 1 {
		t.Fatalf("应尝试续期一次，实为 %d", renewed)
	}
}

func TestGateExpiredRenewFailureGoesLogin(t *testing.T) {
	g := Gate{
		Check:   func() error { return model.ErrSessionExpired },
		RenewFn: func() error { return model.ErrSessionExpired },
	}
	verdict, action := g.Resolve()
	if verdict != VerdictLogin || action != ActionLogin {
		t.Fatalf("续期失败应回登录页：verdict=%v action=%v", verdict, action)
	}
}

func TestGateExpiredWithoutRenewGoesLogin(t *testing.T) {
	g := Gate{Check: func() error { return model.ErrSessionExpired }}
	verdict, action := g.Resolve()
	if verdict != VerdictLogin || action != ActionLogin {
		t.Fatalf("无续期手段不能停在原地：verdict=%v action=%v", verdict, action)
	}
}

func TestGateCheckFailureNeverKicksUser(t *testing.T) {
	g := Gate{Check: func() error { return model.ErrSessionCheck }}
	verdict, action := g.Resolve()
	if verdict != VerdictRetry || action != ActionRetry {
		t.Fatalf("校验失败应原地重试，不能踢人：verdict=%v action=%v", verdict, action)
	}
}

func TestActionsAreDisjointAndComplete(t *testing.T) {
	seen := map[Action]Verdict{}
	for _, v := range AllVerdicts() {
		a := Act(v)
		if prev, dup := seen[a]; dup {
			t.Fatalf("%v 与 %v 共用了动作 %v：会有一条死路", prev, v, a)
		}
		seen[a] = v
	}
	if len(seen) != len(AllVerdicts()) {
		t.Fatalf("动作映射不覆盖全部判定：%v", seen)
	}
}

func TestGuardFunctionThreeStates(t *testing.T) {
	// 守卫函数本身返回三态，Router 原样透传，不做布尔折叠。
	r := New()
	_, _ = r.Add("/order")
	r.Guard(func(string) Verdict { return VerdictExpired })
	_, _, verdict, _ := r.Resolve("/order")
	if verdict != VerdictExpired {
		t.Fatalf("Router 不应折叠过期态：%v", verdict)
	}
	if Act(verdict) != ActionRenew {
		t.Fatalf("过期态的归宿应是续期，实为 %v", Act(verdict))
	}
}
