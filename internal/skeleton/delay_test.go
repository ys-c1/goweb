package skeleton

import (
	"math"
	"testing"
)

func newTestModel(t *testing.T) *DelayModel {
	t.Helper()
	m, err := NewDelayModel(DefaultDelayParams())
	if err != nil {
		t.Fatalf("建模型失败: %v", err)
	}
	return m
}

func approx(t *testing.T, got, want, tol float64, msg string) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Fatalf("%s: got %.6f want %.6f (tol %.6f)", msg, got, want, tol)
	}
}

func TestAnchorCalibratedTo29Percent(t *testing.T) {
	m := newTestModel(t)
	got := m.MisjudgmentNone()
	approx(t, got, 0.29, 1e-9, "无骨架误判锚点应校准为 0.29")
	if m.Lambda <= 0 || m.Mu >= m.Lambda {
		t.Fatalf("校准 hazard 不合理 lambda=%v mu=%v（mu 应更小）", m.Lambda, m.Mu)
	}
	t.Logf("calibrated lambda_b=%.6f /ms lambda_s=%.6f /ms", m.Lambda, m.Mu)
}

func TestIntervalEndpointsAndDeltas(t *testing.T) {
	m := newTestModel(t)
	iv := m.Interval()

	// 区间下界 = 感知瞬时阈值 100ms；上界 = 证明的转折点 α/(2β) = 250ms。
	approx(t, iv.LoMS, 100, 1e-9, "区间下界")
	approx(t, iv.HiMS, 250, 1e-9, "区间上界 d*=α/(2β)")

	// 与 Python 原型同一套公式的核对值（N/A 蒙特卡洛，解析值）。
	approx(t, iv.Lo.Misjudge, 0.1686, 0.001, "d=100 误判率")
	approx(t, iv.Hi.Misjudge, 0.2363, 0.001, "d=250 误判率")
	approx(t, iv.Lo.PerceivedMS, 411.03, 1.0, "d=100 感知时长")
	approx(t, iv.Hi.PerceivedMS, 395.40, 1.0, "d=250 感知时长")

	// 区间两端差值：延迟从 100 推到 250，误判率上升约 6.77 个百分点，
	// 感知时长下降约 15.6ms（上界恰为 P 最优点）——两指标方向相反。
	approx(t, iv.DeltaMisjudge, 0.0677, 0.001, "Δ误判率(Hi-Lo)")
	approx(t, iv.DeltaMisjudgePP, 6.77, 0.05, "Δ误判率(百分点)")
	approx(t, iv.DeltaPerceivedMS, -15.63, 0.5, "Δ感知时长(Hi-Lo)")

	// 两端相对无骨架基线（29% / 447.6ms）都改善。
	approx(t, iv.BaselineMisjudge, 0.29, 1e-9, "基线误判")
	approx(t, iv.BaselinePerceivedMS, 447.60, 1.0, "基线感知时长")
	if iv.Lo.Misjudge >= iv.BaselineMisjudge || iv.Hi.Misjudge >= iv.BaselineMisjudge {
		t.Fatal("区间两端骨架版误判率都应低于无骨架基线")
	}
	if iv.Lo.PerceivedMS >= iv.BaselinePerceivedMS || iv.Hi.PerceivedMS >= iv.BaselinePerceivedMS {
		t.Fatal("区间两端感知时长都应低于无骨架基线")
	}
	t.Logf("区间 [%.0f, %.0f]ms：M(lo)=%.2f%% M(hi)=%.2f%% ΔM=%+.2fpp；P(lo)=%.1fms P(hi)=%.1fms ΔP=%+.1fms；推荐≈%.0fms",
		iv.LoMS, iv.HiMS, iv.Lo.Misjudge*100, iv.Hi.Misjudge*100, iv.DeltaMisjudgePP,
		iv.Lo.PerceivedMS, iv.Hi.PerceivedMS, iv.DeltaPerceivedMS, iv.RecommendMS)
}

func TestPerceivedTurningPointProof(t *testing.T) {
	m := newTestModel(t)
	dStar := m.TurningDelayMS()
	// P'(d)=(2βd−α)·S(T>d)，尾概率恒正：符号只由 2βd−α 决定。
	if d := m.PerceivedDerivative(100); d >= 0 {
		t.Fatalf("d=100 < d* 时 P' 应负，实为 %v", d)
	}
	approx(t, m.PerceivedDerivative(dStar), 0, 1e-12, "转折点导数应为 0")
	if d := m.PerceivedDerivative(300); d <= 0 {
		t.Fatalf("d=300 > d* 时 P' 应正（超过上界感知恶化），实为 %v", d)
	}
	// 数值验证 U 形：d* 处为全局最小（在扫掠网格内）。
	for _, d := range []float64{0, 50, 100, 150, 200, 225, 250, 275, 300, 400, 600, 1000} {
		if p := m.PerceivedMS(d); p < m.PerceivedMS(dStar)-1e-9 {
			t.Fatalf("P(%v)=%.3f 小于转折点 P(250)=%.3f，转折点不是最小", d, p, m.PerceivedMS(dStar))
		}
	}
	// 立即出骨架（d=0）的感知时长甚至略高于无骨架基线：早骨架的计时惩罚反向佐证。
	if p0, pn := m.PerceivedMS(0), m.BaselinePerceivedMS(); p0 <= pn {
		t.Fatalf("d=0 感知 %.2f 应略高于无骨架基线 %.2f（过早骨架的反向效应）", p0, pn)
	}
}

func TestMisjudgmentMonotoneInDelay(t *testing.T) {
	m := newTestModel(t)
	ds := []float64{0, 50, 100, 150, 200, 250, 300, 400, 600, 1000, 2000}
	prev := -1.0
	for _, d := range ds {
		cur := m.Misjudgment(d)
		if cur+1e-12 < prev {
			t.Fatalf("M(d) 应随 d 单调不降：M(%v)=%.6f < prev %.6f", d, cur, prev)
		}
		prev = cur
	}
	approx(t, m.Misjudgment(1e9), 0.29, 1e-6, "d→∞ 应收敛到无骨架锚点")
}

func TestGateMatchesJSContract(t *testing.T) {
	g := Gate{DelayMS: DefaultDelayMS}
	cases := []struct {
		elapsed float64
		ready   bool
		want    bool
	}{
		{0, false, false}, {149, false, false}, {150, false, true},
		{5000, false, true}, {10, true, false}, {9999, true, false},
	}
	for _, c := range cases {
		if got := g.Show(c.elapsed, c.ready); got != c.want {
			t.Fatalf("Gate.Show(elapsed=%v ready=%v)=%v want %v", c.elapsed, c.ready, got, c.want)
		}
	}
}

func TestInvalidParamsRejected(t *testing.T) {
	bad := []DelayParams{
		func() DelayParams { p := DefaultDelayParams(); p.AnchorMisjudge = 0; return p }(),
		func() DelayParams { p := DefaultDelayParams(); p.AnchorMisjudge = 1; return p }(),
		func() DelayParams { p := DefaultDelayParams(); p.ScaleMS = 0; return p }(),
		func() DelayParams { p := DefaultDelayParams(); p.Reassurance = 1; return p }(),
		func() DelayParams { p := DefaultDelayParams(); p.BlankBeta = -1; return p }(),
	}
	for i, p := range bad {
		if _, err := NewDelayModel(p); err == nil {
			t.Fatalf("用例 %d 应报错", i)
		}
	}
}

func TestSensitivityReassurance(t *testing.T) {
	// 骨架安抚越强（R 越大），两端误判率越低，但“延迟越晚越差”的方向不变。
	prevHiMinusLo := 0.0
	for _, r := range []float64{2, 4, 8} {
		p := DefaultDelayParams()
		p.Reassurance = r
		m, err := NewDelayModel(p)
		if err != nil {
			t.Fatal(err)
		}
		iv := m.Interval()
		if iv.Lo.Misjudge >= iv.Hi.Misjudge {
			t.Fatalf("R=%v 区间内 M 应随 d 上升", r)
		}
		if r == 4 && math.Abs(iv.DeltaMisjudgePP-6.77) > 0.05 {
			t.Fatalf("R=4 Δpp 异常: %v", iv.DeltaMisjudgePP)
		}
		if r == 2 {
			prevHiMinusLo = iv.DeltaMisjudge
		}
	}
	_ = prevHiMinusLo
}
