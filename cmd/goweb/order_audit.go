package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"goweb/internal/order"
)

// runOrderAudit 运行“订单号斜杠切段”完整审计并写出 artifacts/order-audit 产物。
// 用法：go run ./cmd/goweb order-audit [-out dir] [-json]
func runOrderAudit() {
	fs := flag.NewFlagSet("order-audit", flag.ContinueOnError)
	outDir := fs.String("out", "artifacts/order-audit", "审计产物输出目录")
	asJSON := fs.Bool("json", false, "只打印 stats.json 同构的汇总 JSON")
	if err := fs.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}

	res := order.RunAudit()
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res.Stats); err != nil {
			fmt.Fprintln(os.Stderr, "encode stats:", err)
			os.Exit(1)
		}
		return
	}

	fmt.Print(order.FormatReport(res))
	if err := order.WriteArtifacts(*outDir, res); err != nil {
		fmt.Fprintln(os.Stderr, "写产物失败:", err)
		os.Exit(1)
	}
	fmt.Printf("产物已写入 %s（broken-orders.csv / orders-audit.csv / stats.json / audit-result.json / REPORT.md）\n", *outDir)
}
