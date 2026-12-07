package skeleton

import (
	"fmt"
	"math"

	"goweb/internal/model"
)

// DefaultDelayMS 是工程默认的骨架显示延迟（毫秒）。
// 它落在分析给出的推荐区间 [InstantFloorMS=100, TurningDelay≈250] 内，
// 取行业常用的 150ms：既避开 <100ms 的“瞬时响应”闪骨架，又足够早地压住误判。
const DefaultDelayMS = 150

// DelayParams 是“骨架显示延迟 d —— 误判率 / 感知时长”权衡模型的全部参数。
//
// 口径（与 artifacts/skeleton-delay/interval-table.md 的机器计算一致）：
//
//   - 关键首屏区块到达时间 T = Shift + E，E ~ Exp(Scale)（移位指数）。
//     默认 Shift=60ms、Scale=240ms，均值 300ms，与 api.Options.BudgetMS 默认 300 对齐。
//   - 误判失败：空白期用户以 hazard λ_b 产生“加载失败/刷新”判断；
//     骨架出现后安抚了不确定性，hazard 降为 λ_s = λ_b / Reassurance。
//     无骨架版（d→∞）误判率锚定题目实测 29%，λ_b 由该锚点反解（CalibrateLambda）。
//   - 感知时长：p(t,d) = t + TimerAlpha·(t-d)^+（骨架在场期间“开始计时”的主观拉长）
//   - BlankBeta·min(d,t)^2（空白死等的凸性挫败成本）。
//     对 d≥Shift 求期望可得 P'(d) = (2·BlankBeta·d − TimerAlpha)·P(T>d)，
//     因尾概率恒正，唯一转折点 d* = TimerAlpha/(2·BlankBeta)：
//     d<d* 时感知时长随 d 下降（早骨架的计时惩罚主导），
//     d>d* 时感知时长随 d 上升（过长空白死等主导）——这就是“上界”的可证明来源。
type DelayParams struct {
	AnchorMisjudge float64 // 无骨架版误判失败占比锚点，题目给 0.29（两成九）
	ShiftMS        float64 // 到达时间分布移位 L
	ScaleMS        float64 // 指数分布均值 θ
	Reassurance    float64 // 骨架把放弃 hazard 降低的倍数 R（λ_s=λ_b/R）
	TimerAlpha     float64 // 骨架计时 dilation 系数 α
	BlankBeta      float64 // 空白凸性挫败系数 β（单位 1/ms）
	InstantFloorMS float64 // 感知“瞬时”阈值 τ0：低于它响应不应出现骨架（区间下界）
}

// DefaultDelayParams 返回主核对参数。
func DefaultDelayParams() DelayParams {
	return DelayParams{
		AnchorMisjudge: 0.29,
		ShiftMS:        60,
		ScaleMS:        240,
		Reassurance:    4,
		TimerAlpha:     0.5,
		BlankBeta:      0.001,
		InstantFloorMS: 100,
	}
}

// DelayModel 是校准后的延迟权衡模型。
type DelayModel struct {
	P      DelayParams
	Lambda float64 // 空白期误判 hazard λ_b（/ms），由锚点反解
	Mu     float64 // 骨架期误判 hazard λ_s = λ_b/R
	rho    float64 // 到达分布速率 1/θ
}

// NewDelayModel 校验参数并按锚点校准 λ_b。
func NewDelayModel(p DelayParams) (*DelayModel, error) {
	if p.AnchorMisjudge <= 0 || p.AnchorMisjudge >= 1 {
		return nil, fmt.Errorf("%w: 误判锚点必须在 (0,1)，实为 %v", model.ErrBadOption, p.AnchorMisjudge)
	}
	if p.ShiftMS < 0 || p.ScaleMS <= 0 {
		return nil, fmt.Errorf("%w: 到达分布参数非法 shift=%v scale=%v", model.ErrBadOption, p.ShiftMS, p.ScaleMS)
	}
	if p.Reassurance <= 1 {
		return nil, fmt.Errorf("%w: Reassurance 必须 >1（骨架应降低误判 hazard），实为 %v",
			model.ErrBadOption, p.Reassurance)
	}
	if p.TimerAlpha <= 0 || p.BlankBeta <= 0 {
		return nil, fmt.Errorf("%w: 感知系数必须为正 alpha=%v beta=%v", model.ErrBadOption, p.TimerAlpha, p.BlankBeta)
	}
	if p.InstantFloorMS <= 0 {
		return nil, fmt.Errorf("%w: InstantFloorMS 必须为正", model.ErrBadOption)
	}
	m := &DelayModel{P: p, rho: 1 / p.ScaleMS}
	m.Lambda = m.CalibrateLambda(p.AnchorMisjudge)
	m.Mu = m.Lambda / p.Reassurance
	return m, nil
}

// misjudgmentNoneAt 是给定 λ 时无骨架版误判率的解析值：
// M(∞) = 1 − E[e^{−λT}] = 1 − e^{−λL}/(1+λθ)。
func (m *DelayModel) misjudgmentNoneAt(lambda float64) float64 {
	return 1 - math.Exp(-lambda*m.P.ShiftMS)/(1+lambda*m.P.ScaleMS)
}

// CalibrateLambda 二分反解 λ_b，使无骨架误判率恰为 anchor。
func (m *DelayModel) CalibrateLambda(anchor float64) float64 {
	lo, hi := 1e-7, 1.0
	for i := 0; i < 200; i++ {
		mid := (lo + hi) / 2
		if m.misjudgmentNoneAt(mid) < anchor {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

// SurvivalT 是 P(T>t)。
func (m *DelayModel) SurvivalT(t float64) float64 {
	if t <= m.P.ShiftMS {
		return 1
	}
	return math.Exp(-m.rho * (t - m.P.ShiftMS))
}

// MisjudgmentNone 返回无骨架版误判率（校准锚点，应为 0.29）。
func (m *DelayModel) MisjudgmentNone() float64 { return m.P.AnchorMisjudge }

// Misjudgment 返回骨架在延迟 d（毫秒）出现时的队列平均误判失败率 M(d)。
//
// 分段解析（d≥L 为主区间；d≤L 单独分支）：
//   - t≤d：内容先于骨架到达，全程空白 hazard λ，条件误判 1−e^{−λt}；
//   - t>d：d 前空白 hazard λ，d 后骨架期 hazard μ，
//     条件误判 1−exp(−λd−μ(t−d))。
func (m *DelayModel) Misjudgment(d float64) float64 {
	L, th := m.P.ShiftMS, m.P.ScaleMS
	lam, mu, rho := m.Lambda, m.Mu, m.rho
	if d <= L {
		// 所有 T≥L≥d：骨架在到达前就已调度出现，走 Region II 且积分下限为 L。
		// M = 1 − e^{−λd}·E[e^{−μ(T−d)}]
		bracket := math.Exp(-lam*d) * math.Exp(mu*d) * math.Exp(-mu*L) / (1 + mu*th)
		return clamp01(1 - bracket)
	}
	x := d - L
	sd := math.Exp(-rho * x)
	// M1 = ∫_L^d (1−e^{−λt}) f(t)dt = A − J1，其中 A = 1−Sd。
	j1 := (rho / (rho + lam)) * math.Exp(-lam*L) * (1 - math.Exp(-(rho+lam)*x))
	// M2 = ∫_d∞ [1−e^{−λd−μ(t−d)}] f(t)dt = Sd − J2。
	j2 := math.Exp(-lam*d) * (rho / (rho + mu)) * sd
	// M = (A−J1)+(Sd−J2) = 1−J1−J2（A+Sd=1）。
	return clamp01(1 - j1 - j2)
}

// ConditionalMisjudgment 是给定真实到达 t 与延迟 d 时的条件误判概率，
// 供蒙特卡洛逐样本核对与解析积分交叉验证。
func (m *DelayModel) ConditionalMisjudgment(t, d float64) float64 {
	lam, mu := m.Lambda, m.Mu
	if t <= d {
		return clamp01(1 - math.Exp(-lam*t))
	}
	return clamp01(1 - math.Exp(-lam*d-mu*(t-d)))
}

// ConditionalPerceived 是给定真实到达 t 与延迟 d 时的单样本感知时长。
func (m *DelayModel) ConditionalPerceived(t, d float64) float64 {
	p := m.P
	skeletonPhase := math.Max(0, t-d)
	blankPrefix := math.Min(d, t)
	return t + p.TimerAlpha*skeletonPhase + p.BlankBeta*blankPrefix*blankPrefix
}

// A0/A1/A2 是移位指数在 [0,x] 上的零/一/二阶矩积分系数。
func (m *DelayModel) a0(x float64) float64 { return 1 - math.Exp(-m.rho*x) }

func (m *DelayModel) a1(x float64) float64 {
	u := m.rho * x
	return m.P.ScaleMS * (1 - math.Exp(-u)*(1+u))
}

func (m *DelayModel) a2(x float64) float64 {
	u := m.rho * x
	th := m.P.ScaleMS
	return 2 * th * th * (1 - math.Exp(-u)*(1+u+u*u/2))
}

// PerceivedMS 返回队列平均感知时长 P(d)（毫秒，主观等价时长）。
func (m *DelayModel) PerceivedMS(d float64) float64 {
	p := m.P
	et := p.ShiftMS + p.ScaleMS // E[T]
	if d <= p.ShiftMS {
		skel := p.TimerAlpha * (et - d) // E[(T−d)+] = E[T]−d
		blankQ := d * d                 // min(d,T)=d
		return et + skel + p.BlankBeta*blankQ
	}
	x := d - p.ShiftMS
	sd := math.Exp(-m.rho * x)
	skel := p.TimerAlpha * p.ScaleMS * sd // α·E[(T−d)+]
	i2 := p.ShiftMS*p.ShiftMS*m.a0(x) + 2*p.ShiftMS*m.a1(x) + m.a2(x)
	q := i2 + d*d*sd // E[min(d,T)^2]
	return et + skel + p.BlankBeta*q
}

// PerceivedDerivative 给出 P'(d)（d≥L），用于证明转折点方向。
// P'(d) = (2βd − α)·P(T>d)；尾概率恒正，符号只由 2βd−α 决定。
func (m *DelayModel) PerceivedDerivative(d float64) float64 {
	if d <= m.P.ShiftMS {
		// d<L 时所有样本 T>d，边际为 −α + 2βd（空白项对 d 的导数在 d≤L 段为 2d）。
		return (-m.P.TimerAlpha + 2*m.P.BlankBeta*d)
	}
	return (2*m.P.BlankBeta*d - m.P.TimerAlpha) * m.SurvivalT(d)
}

// TurningDelayMS 是感知时长的唯一转折点（上界）d* = α/(2β)。
// d<d* 时 P 随 d 下降；d>d* 时 P 随 d 上升（开始恶化）。
func (m *DelayModel) TurningDelayMS() float64 {
	return m.P.TimerAlpha / (2 * m.P.BlankBeta)
}

// BaselinePerceivedMS 是无骨架版感知时长 P(∞)=E[T+βT²]。
func (m *DelayModel) BaselinePerceivedMS() float64 {
	L, th := m.P.ShiftMS, m.P.ScaleMS
	et2 := L*L + 2*L*th + 2*th*th // E[T²]
	return L + th + m.P.BlankBeta*et2
}

// Gate 是浏览器端骨架显示门的纯决策（与 internal/skeleton/static/firstscreen.js 同口径）：
// 只有“尚未就绪且已等待达到延迟 d”才显示骨架；数据在 d 之前到达则骨架永不出现。
type Gate struct {
	DelayMS float64
}

// Show 返回在 elapsedMS 时刻是否应展示骨架。
func (g Gate) Show(elapsedMS float64, ready bool) bool {
	return !ready && elapsedMS >= g.DelayMS
}

// Endpoint 是区间一个端点上的两项指标核对快照。
type Endpoint struct {
	Role                       string  `json:"role"`
	DelayMS                    float64 `json:"delay_ms"`
	Misjudge                   float64 `json:"misjudge_rate"`
	PerceivedMS                float64 `json:"perceived_ms"`
	MisjudgeDeltaVsBaseline    float64 `json:"misjudge_delta_vs_none"`
	PerceivedDeltaVsBaselineMS float64 `json:"perceived_delta_vs_none_ms"`
}

// Interval 是划出的骨架显示延迟取值区间与两端核对结果。
type Interval struct {
	LoMS float64  `json:"lo_ms"` // 下界：防闪/瞬时阈值 τ0
	HiMS float64  `json:"hi_ms"` // 上界：感知转折点 d*
	Lo   Endpoint `json:"lower_endpoint"`
	Hi   Endpoint `json:"upper_endpoint"`
	// DeltaMisjudge = M(Hi) − M(Lo)（分数；乘 100 为百分点）。
	// 区间内越靠上（延迟越大）误判率越高，故为正。
	DeltaMisjudge   float64 `json:"delta_misjudge_hi_minus_lo"`
	DeltaMisjudgePP float64 `json:"delta_misjudge_pp"`
	// DeltaPerceivedMS = P(Hi) − P(Lo)。上界是 P 最优点，故为负。
	DeltaPerceivedMS    float64 `json:"delta_perceived_ms_hi_minus_lo"`
	BaselineMisjudge    float64 `json:"baseline_misjudge_none"`
	BaselinePerceivedMS float64 `json:"baseline_perceived_none_ms"`
	// RecommendMS 是在“感知距区间最优 ≤ Tolerance”约束下取的最小延迟
	// （误判最优方向），工程取整见 DefaultDelayMS。
	RecommendMS float64 `json:"recommend_ms"`
	// RecommendRule 是推荐点的选择规则说明。
	RecommendRule string `json:"recommend_rule"`
}

// Interval 计算推荐取值区间 [τ0, d*] 并核对两端差值。
func (m *DelayModel) Interval() Interval {
	lo := m.P.InstantFloorMS
	hi := m.TurningDelayMS()
	baseM := m.MisjudgmentNone()
	baseP := m.BaselinePerceivedMS()
	loE := Endpoint{
		Role: "lower_floor_anti_flash", DelayMS: lo,
		Misjudge: m.Misjudgment(lo), PerceivedMS: m.PerceivedMS(lo),
	}
	hiE := Endpoint{
		Role: "upper_turning_bound", DelayMS: hi,
		Misjudge: m.Misjudgment(hi), PerceivedMS: m.PerceivedMS(hi),
	}
	loE.MisjudgeDeltaVsBaseline = loE.Misjudge - baseM
	hiE.MisjudgeDeltaVsBaseline = hiE.Misjudge - baseM
	loE.PerceivedDeltaVsBaselineMS = loE.PerceivedMS - baseP
	hiE.PerceivedDeltaVsBaselineMS = hiE.PerceivedMS - baseP

	iv := Interval{
		LoMS: lo, HiMS: hi, Lo: loE, Hi: hiE,
		DeltaMisjudge:    hiE.Misjudge - loE.Misjudge,
		DeltaPerceivedMS: hiE.PerceivedMS - loE.PerceivedMS,
		BaselineMisjudge: baseM, BaselinePerceivedMS: baseP,
		RecommendRule: "区间内满足 P(d) ≤ P_min·(1+2%) 的最小 d（误判率随 d 上升，故取最小）",
	}
	iv.DeltaMisjudgePP = iv.DeltaMisjudge * 100
	iv.RecommendMS = m.RecommendDelayMS(0.02)
	return iv
}

// RecommendDelayMS 在 [lo,hi] 上找满足 P(d) ≤ Pmin*(1+tol) 的最小 d。
// P 在 [lo,hi] 上单调下降到 Pmin=P(hi)，故用二分在左支求根。
func (m *DelayModel) RecommendDelayMS(tol float64) float64 {
	lo := m.P.InstantFloorMS
	hi := m.TurningDelayMS()
	pMin := m.PerceivedMS(hi)
	target := pMin * (1 + tol)
	if m.PerceivedMS(lo) <= target {
		return lo
	}
	a, b := lo, hi // P(a)>target, P(b)=pMin<target
	for i := 0; i < 100; i++ {
		mid := (a + b) / 2
		if m.PerceivedMS(mid) > target {
			a = mid
		} else {
			b = mid
		}
	}
	return (a + b) / 2
}

// CurvePoint 是延迟扫掠曲线上的一个点。
type CurvePoint struct {
	DelayMS     float64 `json:"delay_ms"`
	Misjudge    float64 `json:"misjudge_rate"`
	PerceivedMS float64 `json:"perceived_ms"`
}

// Curve 在给定延迟网格上计算 M(d)/P(d)。
func (m *DelayModel) Curve(ds []float64) []CurvePoint {
	out := make([]CurvePoint, 0, len(ds))
	for _, d := range ds {
		if math.IsInf(d, 1) {
			out = append(out, CurvePoint{DelayMS: d, Misjudge: m.MisjudgmentNone(), PerceivedMS: m.BaselinePerceivedMS()})
			continue
		}
		out = append(out, CurvePoint{DelayMS: d, Misjudge: m.Misjudgment(d), PerceivedMS: m.PerceivedMS(d)})
	}
	return out
}

func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}
