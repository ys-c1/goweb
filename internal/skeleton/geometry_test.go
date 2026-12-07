package skeleton

import "testing"

func TestHomeSpecGeometryMatchesReal(t *testing.T) {
	spec, err := HomeSpec()
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.ValidateGeometry(DefaultViewportHeight, DefaultHeightTolerancePx); err != nil {
		t.Fatalf("内置首页区块尺寸契约应全部通过：%v", err)
	}
	for _, r := range spec.GeometryReports(DefaultViewportHeight, DefaultHeightTolerancePx) {
		if !r.OK {
			t.Fatalf("区块 %s 核对未通过：%v", r.Name, r.Problems)
		}
		if r.HeightDelta != 0 || r.ShiftScore != 0 {
			t.Fatalf("区块 %s 同盒契约应零偏差零跳动，实为 delta=%d shift=%.4f",
				r.Name, r.HeightDelta, r.ShiftScore)
		}
	}
}

func TestMismatchedSkeletonDetected(t *testing.T) {
	// 骨架只预留 80px，真实内容 200px：替换后其后内容平移 120px。
	g := Geom{
		Real: Box{Width: 1000, Height: 200},
		Skel: Box{Width: 1000, Height: 80},
		Bars: []Bar{{Y: 10, Height: 16}, {Y: 40, Height: 16}},
	}
	r := CheckGeom("bad-block", g, 800, 8)
	if r.OK {
		t.Fatal("高度差 120px 应判定不通过")
	}
	if r.HeightDelta != 120 {
		t.Fatalf("HeightDelta 应 120，实为 %d", r.HeightDelta)
	}
	// 120/800 = 0.15 > CLS 良好上界 0.1。
	if r.ShiftScore <= CLSGoodThreshold {
		t.Fatalf("跳动分 %.3f 应超过 %.2f", r.ShiftScore, CLSGoodThreshold)
	}
	if len(r.Problems) == 0 {
		t.Fatal("应给出问题描述")
	}
}

func TestBarOutOfBoxDetected(t *testing.T) {
	g := Geom{
		Real: Box{Height: 100},
		Skel: Box{Height: 100},
		Bars: []Bar{{Y: 80, Height: 40}}, // 80+40=120 > 100
	}
	r := CheckGeom("overflow", g, 800, 8)
	if r.OK || len(r.OutOfBoxBars) != 1 {
		t.Fatalf("越界占位条应被捕获：report=%+v", r)
	}
}

func TestMatchedBoxZeroShift(t *testing.T) {
	g := Geom{Real: Box{Width: 1048, Height: 408}, Skel: Box{Width: 1048, Height: 408}}
	r := CheckGeom("feed", g, 800, 8)
	if !r.OK || r.ShiftScore != 0 {
		t.Fatalf("同盒应通过且零跳动：%+v", r)
	}
}

func TestBlockShiftScoreWidthAndHeight(t *testing.T) {
	got := BlockShiftScore(Box{Width: 1000, Height: 100}, Box{Width: 900, Height: 140}, 1000, 800)
	// |100-140|/800 + |1000-900|/1000 = 0.05 + 0.10 = 0.15
	if abs(got-0.15) > 1e-9 {
		t.Fatalf("shift score = %v want 0.15", got)
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
