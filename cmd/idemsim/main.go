// Command idemsim 运行幂等键字段消融核对，打印 Markdown 表并写出机器产物。
//
//	go run ./cmd/idemsim [--out artifacts/idempotency] [--n 100000] [--seed 20261207]
package main

import (
	"flag"
	"fmt"
	"os"

	"goweb/internal/idemsim"
)

func main() {
	out := flag.String("out", "artifacts/idempotency", "产物输出目录")
	n := flag.Int("n", 100000, "主意图数")
	seed := flag.Int64("seed", 20261207, "随机种子")
	flag.Parse()

	cfg := idemsim.DefaultConfig()
	cfg.N = *n
	cfg.Seed = *seed

	m := idemsim.RunAll(cfg)
	md := idemsim.RenderMarkdown(m)
	fmt.Print(md)

	if err := idemsim.WriteMetricsJSON(*out+"/metrics.json", m); err != nil {
		fmt.Fprintln(os.Stderr, "写 metrics.json 失败:", err)
		os.Exit(1)
	}
	if err := idemsim.WriteMarkdown(*out+"/ablation-table.md", m); err != nil {
		fmt.Fprintln(os.Stderr, "写 ablation-table.md 失败:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "产物已写入 %s/metrics.json 与 %s/ablation-table.md\n", *out, *out)
}
