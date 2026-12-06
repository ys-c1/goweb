// Command auditor 运行首屏水合状态查验，把确定性审计结果写成
// artifacts/hydration-audit.json 与 artifacts/hydration-audit.md。
//
//	go run ./cmd/auditor [-out artifacts]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"goweb/internal/boot"
)

func main() {
	outDir := flag.String("out", "artifacts", "报告输出目录")
	flag.Parse()

	rep := boot.RunAudit(time.Now())

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatal("创建输出目录失败", err)
	}

	jsonPath := filepath.Join(*outDir, "hydration-audit.json")
	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		fatal("序列化审计 JSON 失败", err)
	}
	if err := os.WriteFile(jsonPath, append(raw, '\n'), 0o644); err != nil {
		fatal("写 JSON 报告失败", err)
	}

	mdPath := filepath.Join(*outDir, "hydration-audit.md")
	if err := os.WriteFile(mdPath, []byte(boot.RenderMarkdown(rep)), 0o644); err != nil {
		fatal("写 Markdown 报告失败", err)
	}

	fmt.Printf("审计完成：%s\n", mdPath)
	fmt.Printf("机器可读：%s\n", jsonPath)
	fmt.Printf("样本=%d 闪烁=%d (%.0f%%)  同源闪烁=%d  跨源闪烁=%d\n",
		rep.PooledRecords, rep.PooledFlickerEvents, rep.PooledFlickerRate*100,
		rep.Arms[0].FlickerEvents, rep.Arms[1].FlickerEvents)
	fmt.Printf("修复后：集合内差异=%d 闪烁=%d 集合外差异=%d 降级重取=%d 次\n",
		rep.AfterFix.CriticalDiffs, rep.AfterFix.FlickerEvents,
		rep.AfterFix.OutsideDiffs, rep.AfterFix.RefetchCalls)

	// 不变量守卫：修复契约必须让集合内差异与闪烁归零，否则命令非零退出。
	if rep.AfterFix.CriticalDiffs != 0 || rep.AfterFix.FlickerEvents != 0 {
		fmt.Fprintln(os.Stderr, "审计不变量失败：修复后仍存在集合内水合差异或闪烁")
		os.Exit(1)
	}
}

func fatal(msg string, err error) {
	fmt.Fprintf(os.Stderr, "%s: %v\n", msg, err)
	os.Exit(1)
}
