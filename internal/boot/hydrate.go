package boot

// HydrationSource 标识水合时关键状态的最终来源。
type HydrationSource string

const (
	// SourceInline 直接复用页面内联信封（首屏状态同源，无差异）。
	SourceInline HydrationSource = "inline"
	// SourceRefetch 内联不可读，降级为服务端重取一次后使用重取快照。
	SourceRefetch HydrationSource = "refetch"
	// SourceSSR DOM 重取仍不可读，保留服务端渲染的首屏 DOM（不再重试）。
	SourceSSRDOM HydrationSource = "ssr-dom"
)

// HydrationPlan 是一次水合处置的结果，与 static/boot.js 的决策契约同构。
type HydrationPlan struct {
	Source                 HydrationSource `json:"source"`
	Reason                 string          `json:"reason,omitempty"`
	RefetchCalls           int             `json:"refetchCalls"`
	RemainingCriticalDiffs int             `json:"remainingCriticalDiffs"`
}

// PlanHydration 执行“内联优先 -> 读不懂则重取一次 -> 再失败保留 SSR DOM”的契约。
//
// inline 是页面中 #__BOOT_STATE__ 标签的原文；refetch 是重取端点的调用，
// 约定整个水合过程最多调用一次；serverCritical 是服务端首屏关键状态的权威子集，
// 用于核对最终生效快照与首屏渲染是否一致（正常应为 0 差异）。
func PlanHydration(inline []byte, refetch func() ([]byte, error), serverCritical map[string]any) HydrationPlan {
	env, err := Decode(inline)
	if err == nil {
		return HydrationPlan{
			Source:                 SourceInline,
			Reason:                 "inline-ok",
			RemainingCriticalDiffs: len(Diff(serverCritical, env.Data)),
		}
	}
	reason := err.Error()
	if refetch == nil {
		return HydrationPlan{Source: SourceSSRDOM, Reason: reason, RefetchCalls: 0}
	}
	raw, rerr := refetch()
	if rerr != nil {
		return HydrationPlan{Source: SourceSSRDOM, Reason: reason + "; refetch error: " + rerr.Error(), RefetchCalls: 1}
	}
	renv, derr := Decode(raw)
	if derr != nil {
		// 重取载荷仍读不懂：保留首屏 SSR DOM，绝不循环重取。
		return HydrationPlan{Source: SourceSSRDOM, Reason: reason + "; refetch unreadable: " + derr.Error(), RefetchCalls: 1}
	}
	return HydrationPlan{
		Source:                 SourceRefetch,
		Reason:                 "inline-unreadable:" + reason,
		RefetchCalls:           1,
		RemainingCriticalDiffs: len(Diff(serverCritical, renv.Data)),
	}
}
