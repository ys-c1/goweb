// Command skelsim 运行骨架延迟区间核对并把机器产物写到 --out 目录。
//
//	go run ./cmd/skelsim --out artifacts/skeleton-delay
//
// 产物：metrics.json（全量指标）、interval-table.md（核对表）、
// delay-curve.csv（扫掠曲线）、delay-curve.svg（两面板权衡图）。
package main

import (
	"flag"
	"fmt"
	"os"

	"goweb/internal/skeleton"
	"goweb/internal/skelsim"
)

func main() {
	out := flag.String("out", "artifacts/skeleton-delay", "产物输出目录")
	flag.Parse()

	m, files, err := skelsim.Run(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "skelsim 失败:", err)
		os.Exit(1)
	}
	iv := m.Interval
	fmt.Printf("锚点校准 lambda_b=%.6f /ms（无骨架误判 %.2f%%）\n", m.LambdaB, m.Interval.BaselineMisjudge*100)
	fmt.Printf("推荐区间 d ∈ [%.0fms, %.0fms]（转折点 d*=%.1fms，推荐操作点≈%.0fms，工程默认 %dms）\n",
		iv.LoMS, iv.HiMS, iv.HiMS, iv.RecommendMS, skeleton.DefaultDelayMS)
	fmt.Printf("端点核对：d=%.0f M=%.2f%% P=%.1fms | d=%.0f M=%.2f%% P=%.1fms\n",
		iv.LoMS, iv.Lo.Misjudge*100, iv.Lo.PerceivedMS,
		iv.HiMS, iv.Hi.Misjudge*100, iv.Hi.PerceivedMS)
	fmt.Printf("两端差值：ΔM=%+.2f pp，ΔP=%+.1f ms；MC 最大偏差 |ΔM|=%.5f |ΔP|=%.2fms（N=%d）\n",
		iv.DeltaMisjudgePP, iv.DeltaPerceivedMS, m.MC.MaxMAbsDiff, m.MC.MaxPAbsDiffMS, m.MC.N)
	for _, f := range files {
		fmt.Println("wrote:", f)
	}
}
