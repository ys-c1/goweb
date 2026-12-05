// 守卫的三态判定与归宿。
package route

import (
	"errors"

	"goweb/internal/model"
)

// Action 是判定之后的归宿，即处理集合里的一个具体动作。
type Action int

const (
	// ActionAllow 放行。
	ActionAllow Action = iota
	// ActionLogin 未登录 → 去登录页。
	ActionLogin
	// ActionRenew 已过期 → 先续期；续期成功放行，失败才去登录页。
	ActionRenew
	// ActionRetry 校验失败 → 原地重试，不能当未登录把用户踢掉。
	ActionRetry
)

func (a Action) String() string {
	switch a {
	case ActionAllow:
		return "allow"
	case ActionLogin:
		return "login"
	case ActionRenew:
		return "renew"
	case ActionRetry:
		return "retry"
	default:
		return "action(?)"
	}
}

// Gate 把会话校验接到路由守卫上：校验返回错误，Gate 负责归一到三态。
// 三态必须分开，不能把过期并进未登录，否则刚续期成功的请求会被误踢；
// 也不能把校验失败并进未登录，否则瞬时故障会把用户踢下线。
type Gate struct {
	Check   func() error // 校验会话：nil / ErrNoSession / ErrSessionExpired / 其他
	RenewFn func() error // 续期；仅已过期态使用
}

// Verdict 把一次校验结果归一成判定。
// 全部失败路径都必须落进一个具体态：
//
//	ErrNoSession      → VerdictLogin
//	ErrSessionExpired → VerdictExpired
//	ErrSessionCheck   → VerdictRetry
//	任何未知错误       → VerdictRetry（不踢人，也不放行）
//	校验器缺失         → VerdictRetry（无法证明登录态，不能猜）
func (g Gate) Verdict() Verdict {
	if g.Check == nil {
		return VerdictRetry
	}
	switch err := g.Check(); {
	case err == nil:
		return VerdictAllow
	case errors.Is(err, model.ErrNoSession):
		return VerdictLogin
	case errors.Is(err, model.ErrSessionExpired):
		return VerdictExpired
	default:
		return VerdictRetry
	}
}

// Resolve 执行三态对应的归宿并返回最终判定。
// 已过期态先尝试续期：续期成功即放行，这就是避免误踢的关键一步。
func (g Gate) Resolve() (Verdict, Action) {
	v := g.Verdict()
	switch v {
	case VerdictLogin:
		return VerdictLogin, ActionLogin
	case VerdictExpired:
		if g.RenewFn == nil {
			// 没有续期手段，过期只能回登录页，不能停在原地。
			return VerdictLogin, ActionLogin
		}
		if err := g.RenewFn(); err != nil {
			// 续期失败：用户确实需要重新登录。
			return VerdictLogin, ActionLogin
		}
		return VerdictAllow, ActionAllow
	case VerdictRetry:
		return VerdictRetry, ActionRetry
	default:
		return VerdictAllow, ActionAllow
	}
}

// Act 是判定的归宿映射。与 Resolve 的路径保持一致，供调用方单独做决策。
func Act(v Verdict) Action {
	switch v {
	case VerdictLogin:
		return ActionLogin
	case VerdictExpired:
		return ActionRenew
	case VerdictRetry:
		return ActionRetry
	case VerdictAllow:
		return ActionAllow
	default:
		// 不认识的判定不能悄悄放行，归到重试。
		return ActionRetry
	}
}

// AllVerdicts 返回全部判定，供测试断言处理集合完备、无第四态。
func AllVerdicts() []Verdict {
	return []Verdict{VerdictAllow, VerdictLogin, VerdictExpired, VerdictRetry}
}
