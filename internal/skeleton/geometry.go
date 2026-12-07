// Package skeleton 实现首屏骨架屏、空状态提示与按区块优先级的渐进渲染。
//
// 背景：首屏关键数据未返回时整页全空，用户把“还在加载”误判成“加载失败”
// 而反复刷新；无骨架、无空状态时，对照实验里无骨架版的误判失败占比锚定 29%。
//
// 本包把反馈里的四件事落成可测试的契约：
//
//   - geometry：骨架尺寸必须与真实内容同盒（预留相同高度/宽度），
//     替换时区块盒不动，把二次跳动（CLS）压到 0；尺寸偏差由 CheckGeom 量化。
//   - block/plan：首屏区块带 Priority，渲染顺序按优先级稳定排序，
//     高优先级区块先画，慢区块只降级成自己的骨架，不拖整页。
//   - state：Loading（骨架）/Empty（空状态）/Ready（真实内容）/Error（可重试）
//     四态分明，空内容与加载中、失败互不混淆。
//   - delay：骨架显示延迟 d 的权衡模型，给出可证明的上界与推荐取值区间，
//     并核对区间两端误判率与感知时长的差值（见 DelayModel / Interval）。
package skeleton

import (
	"fmt"
	"math"
	"strings"
)

// DefaultViewportHeight 是 CLS 代理计算用的参考视口高度（桌面首屏 1280x800）。
const DefaultViewportHeight = 800

// CLSGoodThreshold 是 Web Vitals 中 CLS “良好” 上界 0.1。
const CLSGoodThreshold = 0.1

// DefaultHeightTolerancePx 是骨架预留盒与真实盒允许的高度差（px）。
// 本包内置的 HomeSpec 两者严格相等（差值 0）；容差只用于第三方声明的核对。
const DefaultHeightTolerancePx = 8

// Box 是一个矩形盒尺寸（CSS 像素）。Width 为 0 表示宽度 100% 流体。
type Box struct {
	Width  int `json:"width,omitempty"`
	Height int `json:"height"`
}

// Bar 是骨架草图里的一个占位条/块，坐标相对于骨架根容器（左上角为原点）。
// WidthWPct > 0 时宽度按容器百分比；否则用 Width 像素。Circle 时忽略圆角按正圆渲染。
type Bar struct {
	X        int  `json:"x,omitempty"`
	Y        int  `json:"y"`
	Width    int  `json:"w,omitempty"`
	WidthPct int  `json:"wpct,omitempty"`
	Height   int  `json:"h"`
	Radius   int  `json:"radius,omitempty"`
	Circle   bool `json:"circle,omitempty"`
}

// Geom 是一个首屏区块的尺寸契约：Real 是真实内容的盒，Skel 是骨架预留盒。
// 二者必须接近——渲染时骨架根容器按 Skel 预留空间，真实内容按 Real 落位，
// 盒一致则替换不推动后续区块（无二次跳动）。
type Geom struct {
	Real Box   `json:"real"`
	Skel Box   `json:"skel"`
	Bars []Bar `json:"bars,omitempty"`
}

// GeomReport 是单个区块的骨架/真实尺寸核对结果。
type GeomReport struct {
	Name           string  `json:"name"`
	RealHeight     int     `json:"real_height"`
	SkelHeight     int     `json:"skel_height"`
	HeightDelta    int     `json:"height_delta"`
	HeightDeltaPct float64 `json:"height_delta_pct"`
	BarCount       int     `json:"bar_count"`
	// OutOfBoxBars 是超出骨架盒边界的占位条（会被 overflow:hidden 裁掉或撑破预留盒）。
	OutOfBoxBars []Bar `json:"out_of_box_bars,omitempty"`
	// ShiftScore 是区块替换时的跳动代理分：|高度差|/视口高（固定宽再叠加宽度项）。
	// 口径对齐 CLS 的 distance fraction；同盒替换时为 0。
	ShiftScore   float64  `json:"shift_score"`
	CLSThreshold float64  `json:"cls_threshold"`
	HeightTolPx  int      `json:"height_tolerance_px"`
	OK           bool     `json:"ok"`
	Problems     []string `json:"problems,omitempty"`
}

// BlockShiftScore 估计骨架替换为真实内容时的布局跳动分（CLS 距离分量代理）。
// 正常流中区块高度差 dH 会平移其后全部内容，平移距离占视口高度比例即 dH/VH；
// 固定宽度区块的宽度差同理。流体宽度（width=0）不产生水平跳动。
func BlockShiftScore(real, skel Box, viewportW, viewportH int) float64 {
	if viewportH <= 0 {
		viewportH = DefaultViewportHeight
	}
	score := math.Abs(float64(real.Height-skel.Height)) / float64(viewportH)
	if real.Width > 0 && skel.Width > 0 && viewportW > 0 {
		score += math.Abs(float64(real.Width-skel.Width)) / float64(viewportW)
	}
	return score
}

// CheckGeom 核对一个区块的尺寸契约：高度差、跳动分、占位条越界。
// viewportH<=0 时用 DefaultViewportHeight。
func CheckGeom(name string, g Geom, viewportH, heightTolPx int) GeomReport {
	if viewportH <= 0 {
		viewportH = DefaultViewportHeight
	}
	if heightTolPx < 0 {
		heightTolPx = DefaultHeightTolerancePx
	}
	r := GeomReport{
		Name:         name,
		RealHeight:   g.Real.Height,
		SkelHeight:   g.Skel.Height,
		BarCount:     len(g.Bars),
		CLSThreshold: CLSGoodThreshold,
		HeightTolPx:  heightTolPx,
	}
	r.HeightDelta = absInt(g.Skel.Height - g.Real.Height)
	if g.Real.Height > 0 {
		r.HeightDeltaPct = float64(r.HeightDelta) / float64(g.Real.Height)
	}
	r.ShiftScore = BlockShiftScore(g.Real, g.Skel, 1280, viewportH)

	if g.Real.Height <= 0 {
		r.Problems = append(r.Problems, "真实内容盒高度必须为正")
	}
	if g.Skel.Height <= 0 {
		r.Problems = append(r.Problems, "骨架预留盒高度必须为正")
	}
	if r.HeightDelta > heightTolPx {
		r.Problems = append(r.Problems, fmt.Sprintf(
			"骨架高 %dpx 与真实高 %dpx 相差 %dpx，超过容差 %dpx，替换会二次跳动",
			g.Skel.Height, g.Real.Height, r.HeightDelta, heightTolPx))
	}
	if r.ShiftScore > CLSGoodThreshold {
		r.Problems = append(r.Problems, fmt.Sprintf(
			"跳动代理分 %.3f 超过 CLS 良好上界 %.2f", r.ShiftScore, CLSGoodThreshold))
	}
	for _, b := range g.Bars {
		if b.Height <= 0 {
			r.Problems = append(r.Problems, fmt.Sprintf("占位条 Y=%d 高度非法", b.Y))
			continue
		}
		if b.Y+b.Height > g.Skel.Height {
			r.OutOfBoxBars = append(r.OutOfBoxBars, b)
			r.Problems = append(r.Problems, fmt.Sprintf(
				"占位条 (Y=%d,H=%d) 超出骨架盒高 %d", b.Y, b.Height, g.Skel.Height))
		}
		if b.WidthPct > 0 && b.WidthPct > 100 {
			r.OutOfBoxBars = append(r.OutOfBoxBars, b)
			r.Problems = append(r.Problems, fmt.Sprintf("占位条宽度百分比 %d 超过 100", b.WidthPct))
		}
		if b.WidthPct == 0 && b.Width > 0 && g.Skel.Width > 0 && b.X+b.Width > g.Skel.Width {
			r.OutOfBoxBars = append(r.OutOfBoxBars, b)
			r.Problems = append(r.Problems, fmt.Sprintf(
				"占位条 (X=%d,W=%d) 超出骨架盒宽 %d", b.X, b.Width, g.Skel.Width))
		}
	}
	r.OK = len(r.Problems) == 0
	return r
}

// GeomErrors 汇总所有未通过核对的问题，供 Spec.ValidateGeometry 聚合返回。
func GeomErrors(reports []GeomReport) []error {
	var errs []error
	for _, r := range reports {
		if !r.OK {
			errs = append(errs, fmt.Errorf("区块「%s」尺寸核对失败：%s",
				r.Name, strings.Join(r.Problems, "；")))
		}
	}
	return errs
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
