package warmup

import (
	"fmt"
	"math"
)

// BoundsInput 是预热并发上下限推导所需的容量与 SLO 参数。
// 口径与 internal/rendersim 的标定场景一致，便于用仿真核对公式两端。
type BoundsInput struct {
	// Pages 预热页面总数 N（事故场景 N=300）。
	Pages int
	// ServiceSec 单页渲染平均耗时 s（秒，含 SSR 与 BFF 聚合）。
	ServiceSec float64
	// Workers 渲染服务总渲染槽位数 W（有效并发渲染能力）。
	Workers int
	// OnlineRate 线上正常请求到达率 λ（req/s，峰值口径）。
	OnlineRate float64
	// WarmDeadlineSec 预热完成时限 T_w：发布后要求多少秒内烘完全部页面。
	WarmDeadlineSec float64
	// OnlineSLO 线上正常请求允许的超时占比上限 p（如 0.01 = 1%）。
	OnlineSLO float64
	// OnlineQueueDeadlineSec 线上请求允许的排队起始等待 D（秒）。
	OnlineQueueDeadlineSec float64
	// BurstSafety 上限安全系数 β（0<β<1），覆盖耗时波动/线上自身排队/
	// 泊松突发；默认 0.5（留一半裕度）。
	BurstSafety float64
}

// Bounds 是预热并发的设计区间。
type Bounds struct {
	// Lower 下限 C_min：满足预热时限的最小并发（时效约束，理想公式）。
	Lower int
	// Upper 上限 C_max：满足线上排队截止的最大并发（SLO/让路约束，含安全系数）。
	Upper int
	// Recommended 推荐并发，取区间下 1/3 处的保守值。
	Recommended int
	// OnlineLoadSlots 线上平均占用渲染槽 λ·s（Little 定律）。
	OnlineLoadSlots float64
	// OnlineReserveSlots 按 λ·s 向上取整的线上基础占用槽位。
	OnlineReserveSlots int
	// QueueBurstBound 不带安全系数的突发排队上限 D·W/s。
	QueueBurstBound float64
	// WarmThroughputAtLower 下限并发对应的理想预热吞吐（页/s）。
	WarmThroughputAtLower float64
	// WarmETAAtLowerSec 下限并发下的理想预热耗时（秒）。
	WarmETAAtLowerSec float64
	// Feasible 容量上是否存在可行区间（Lower<=Upper）。
	Feasible bool
	// Notes 推导说明。
	Notes []string
}

// DeriveBounds 用容量/排队公式给出并发上下限。
//
// 下限（时效）：C 个预热并发、单页渲染耗时 s 时，理想吞吐 C/s 页/s；
// 要求 N / (C/s) <= T_w，故 C_min = ceil(N·s/T_w)，至少为 1。
// 线上抢占会让实测耗时略大，最终 C_lo 由 rendersim 扫描确认。
//
// 上限（线上 SLO/让路）：限并发后 t=0 最多 C 个预热请求同时进入，最坏情况下
// 刚到达的线上请求排在 C 个预热任务之后；W 个槽排空这批预热的等待 ≈ C·s/W。
// 要求 C·s/W <= D，得 C <= D·W/s；再乘安全系数 β：
// C_max = floor(β·D·W/s)，至少为 1。
//
// 解析值是设计起点；最终端点由 cmd/warmupbench 的多种子仿真在
// “预热耗时 ≤ T_w”与“线上超时率 ≤ OnlineSLO”两个约束下核对。
func DeriveBounds(in BoundsInput) Bounds {
	if in.Pages <= 0 || in.ServiceSec <= 0 || in.Workers <= 0 {
		// 参数非法时返回零值，由调用方/测试拦截；这里不 panic。
		return Bounds{Notes: []string{"参数非法：Pages/ServiceSec/Workers 必须为正"}}
	}
	beta := in.BurstSafety
	if beta <= 0 || beta >= 1 {
		beta = 0.5
	}
	tw := in.WarmDeadlineSec
	if tw <= 0 {
		tw = 60
	}
	d := in.OnlineQueueDeadlineSec
	if d <= 0 {
		d = 1
	}

	notes := []string{}

	// ---- 下限：预热时限约束 ----
	lower := int(math.Ceil(float64(in.Pages) * in.ServiceSec / tw))
	if lower < 1 {
		lower = 1
	}
	etaLower := float64(in.Pages) * in.ServiceSec / float64(lower)
	thrLower := float64(lower) / in.ServiceSec

	// ---- 上限：线上排队截止约束（突发批排空模型 + 安全系数）----
	queueBound := d * float64(in.Workers) / in.ServiceSec
	upper := int(math.Floor(beta * queueBound))
	if upper < 1 {
		upper = 1
	}
	if upper > in.Workers*in.Pages { // 不可能超过总页数
		upper = in.Pages
	}

	onlineLoad := in.OnlineRate * in.ServiceSec
	wOn := int(math.Ceil(onlineLoad))
	if wOn < 1 && in.OnlineRate > 0 {
		wOn = 1
	}

	feasible := lower <= upper
	rec := lower
	if feasible {
		// 推荐值：区间下 1/3 处偏保守，给线上突发与耗时波动留余量。
		rec = lower + (upper-lower)/3
		if rec < lower {
			rec = lower
		}
		if rec > upper {
			rec = upper
		}
	}

	notes = append(notes,
		fmt.Sprintf("下限 C_min = ceil(N·s/T_w) = ceil(%d·%.2f/%.0f) = %d",
			in.Pages, in.ServiceSec, tw, lower),
		fmt.Sprintf("上限突发排队界 D·W/s = %.1f×%d/%.2f = %.1f；乘安全系数 β=%.2f 得 C_max = floor(%.2f) = %d",
			d, in.Workers, in.ServiceSec, queueBound, beta, beta*queueBound, upper),
		fmt.Sprintf("线上平均占用 λ·s = %.2f 槽（基础预留 %d 槽）；让路闸门在运行期动态兜底",
			onlineLoad, wOn),
		fmt.Sprintf("下限理想预热耗时 ≈ N·s/C_min = %.1fs（时限 %gs），理想吞吐 %.1f 页/s",
			etaLower, tw, thrLower),
	)
	if !feasible {
		notes = append(notes, fmt.Sprintf("解析区间为空：C_min=%d > C_max=%d；需扩容 W、延长 T_w、放宽 D 或降低 β 保守度", lower, upper))
	} else {
		notes = append(notes, fmt.Sprintf("推荐 C_rec=%d：位于 [%d,%d] 偏保守侧；两端仿真核对见 artifacts/warmup-results.json", rec, lower, upper))
	}
	if in.OnlineSLO > 0 {
		notes = append(notes, fmt.Sprintf("线上 SLO：超时率 ≤ %.1f%%，排队截止 %.2fs（多种子仿真核对）",
			in.OnlineSLO*100, d))
	}

	return Bounds{
		Lower:                 lower,
		Upper:                 upper,
		Recommended:           rec,
		OnlineLoadSlots:       onlineLoad,
		OnlineReserveSlots:    wOn,
		QueueBurstBound:       queueBound,
		WarmThroughputAtLower: thrLower,
		WarmETAAtLowerSec:     etaLower,
		Feasible:              feasible,
		Notes:                 notes,
	}
}
