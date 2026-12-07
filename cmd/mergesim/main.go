// Command mergesim 运行合并时间字段消融核对，打印对照表并写出机器产物。
//
//	go run ./cmd/mergesim [--out artifacts/merge] [--n 4000]
package main

import (
	"flag"
	"fmt"
	"os"

	"goweb/internal/mergesim"
)

func main() {
	out := flag.String("out", "artifacts/merge", "产物输出目录")
	n := flag.Int("n", 4000, "会话总数（须为 4000 的倍数）")
	flag.Parse()

	cfg := mergesim.DefaultConfig()
	cfg.N = *n

	res := mergesim.Run(cfg)
	routes := mergesim.RunRoutes(cfg.Routes, 10)
	fmt.Print(mergesim.RenderMarkdown(cfg, res, routes))

	if err := mergesim.WriteMetricsJSON(*out+"/metrics.json", cfg, res, routes); err != nil {
		fmt.Fprintln(os.Stderr, "写 metrics.json 失败:", err)
		os.Exit(1)
	}
	if err := mergesim.WriteMarkdown(*out+"/ablation-table.md", cfg, res, routes); err != nil {
		fmt.Fprintln(os.Stderr, "写 ablation-table.md 失败:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "产物已写入 %s/metrics.json 与 %s/ablation-table.md\n", *out, *out)
}
