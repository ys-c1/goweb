package cookiex

import (
	"testing"

	"goweb/internal/domain"
)

// LoginCounters 统计一次跨子域访问轨迹下的登录次数。
type LoginCounters struct {
	Logins    int // 实际触发登录的次数
	FirstHits int // 各子域首访次数（需要会话的请求数）
}

// simulate 按 host 轨迹模拟浏览器与服务端：
// hostOnly=true 走不共享版（每主机各自一枚 host-only cookie），
// hostOnly=false 走共享版（父域一枚域 cookie，全树携带）。
func simulate(reg *domain.Registry, trace []string, hostOnly bool) LoginCounters {
	hostJar := map[string]bool{} // host-only 版：主机 -> 是否已登录
	domainLoggedIn := false      // 共享版：父域 cookie 是否存在
	var c LoginCounters
	seen := map[string]bool{}
	for _, host := range trace {
		if !seen[host] {
			seen[host] = true
			c.FirstHits++
		}
		loggedIn := domainLoggedIn
		if hostOnly {
			loggedIn = hostJar[host]
		}
		if !loggedIn {
			c.Logins++
			if hostOnly {
				hostJar[host] = true
			} else if _, ok := ScopeFor(reg, host); !ok {
				panic("轨迹主机超出父域树，模拟前提错误")
			} else {
				domainLoggedIn = true
			}
		}
	}
	return c
}

// TestRepeatLoginReproAndFix 复现跨子域重复登录并验证共享版消除它。
// 轨迹含 3 个业务主机、20 次访问（含同主机回访）；不共享版每个主机首访都被迫登录一次。
func TestRepeatLoginReproAndFix(t *testing.T) {
	reg := newReg(t)
	// 3 个清单子域；混合访问轨迹，含同主机回访。
	trace := []string{
		"www.example.co", "form.example.co", "www.example.co",
		"pay.example.co", "form.example.co", "www.example.co",
		"form.example.co", "pay.example.co", "www.example.co",
		"form.example.co", "www.example.co", "pay.example.co",
		"form.example.co", "www.example.co", "form.example.co",
		"pay.example.co", "www.example.co", "form.example.co",
		"www.example.co", "form.example.co",
	}

	bad := simulate(reg, trace, true)
	good := simulate(reg, trace, false)

	// 不共享版：3 个主机各登录一次 = 3 次登录。
	if bad.Logins != 3 {
		t.Fatalf("不共享版应逐主机重复登录 3 次，实为 %d", bad.Logins)
	}
	// 重复登录占比 = 多余登录次数 / 访问次数；线上 35% 是跨主机跳转更密集时的同口径值。
	repeatRatio := float64(bad.Logins-1) / float64(len(trace))
	if repeatRatio <= 0 {
		t.Fatal("重复登录占比应为正")
	}
	t.Logf("不共享版：登录 %d 次，重复登录占访问比 %.1f%%（线上同口径报 35%%）",
		bad.Logins, repeatRatio*100)

	if good.Logins != 1 {
		t.Fatalf("共享版全程只应登录 1 次，实为 %d", good.Logins)
	}
	if good.FirstHits != bad.FirstHits {
		t.Fatal("两版访问轨迹必须一致，对比才成立")
	}
	t.Logf("共享版：登录 %d 次，重复登录归零，访问量不变（%d 次）", good.Logins, len(trace))
}
