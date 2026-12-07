package route

import "testing"

func TestVersionDefaultAndSet(t *testing.T) {
	r := New()
	if r.VersionOr() != DefaultVersion {
		t.Fatalf("默认版本应为 %s，实为 %q", DefaultVersion, r.VersionOr())
	}
	r.SetVersion("  route-v9  ")
	if r.VersionOr() != "route-v9" {
		t.Fatalf("SetVersion 应 trim：%q", r.VersionOr())
	}
	r.SetVersion("   ")
	if r.VersionOr() != DefaultVersion {
		t.Fatal("空白版本应回落默认")
	}
	var zero Router
	if zero.VersionOr() != DefaultVersion {
		t.Fatal("零值 Router 也应得到默认版本")
	}
}

func TestFingerprintChangesWithRouteTable(t *testing.T) {
	r1 := New().SetVersion("route-v3")
	_, _ = r1.Add("/")
	_, _ = r1.Add("/orders")
	fp1 := r1.Fingerprint()
	if len(fp1) != 16 {
		t.Fatalf("指纹应为 16 位 hex：%q", fp1)
	}

	r2 := New().SetVersion("route-v4")
	_, _ = r2.Add("/")
	_, _ = r2.Add("/orders")
	fp2 := r2.Fingerprint()
	if fp2 != fp1 {
		t.Fatal("版本字符串不同不影响指纹，但路由结构相同指纹应相同")
	}

	_, _ = r2.Add("/activities")
	if fp3 := r2.Fingerprint(); fp3 == fp2 {
		t.Fatal("新增路由后指纹必须变化（路由确实换版）")
	}
	if r2.RouteCount() != 3 {
		t.Fatalf("路由数应为 3，实为 %d", r2.RouteCount())
	}

	// 挂守卫也改变结构指纹。
	r3 := New()
	_, _ = r3.Add("/admin")
	fpBefore := r3.Fingerprint()
	r3.Guard(func(string) bool { return true })
	if r3.Fingerprint() == fpBefore {
		t.Fatal("挂载守卫后指纹应变化")
	}
}
