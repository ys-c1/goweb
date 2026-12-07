package main

import (
	"fmt"
	"os"
	"time"

	"goweb/api"
	"goweb/internal/catalog"
	"goweb/internal/commands"
	"goweb/internal/state"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: goweb demo | goweb trim [sku-count]")
		os.Exit(2)
	}
	if os.Args[1] == "trim" {
		n := 3000
		if len(os.Args) > 2 {
			if _, err := fmt.Sscanf(os.Args[2], "%d", &n); err != nil || n <= 0 {
				fmt.Fprintln(os.Stderr, "sku-count 需为正整数")
				os.Exit(2)
			}
		}
		runTrim(n)
		return
	}
	layout := "<html><title>{{title}}</title><body>{{slot:body}}{{partial:foot}}</body></html>"
	app, err := api.New(api.DefaultOptions(), layout, map[string]string{"foot": "<footer>v1</footer>"})
	if err != nil {
		fmt.Fprintln(os.Stderr, "init failed:", err)
		os.Exit(1)
	}
	page := api.Page{Name: "signup", Title: "注册", Data: map[string]any{"user": "ann"},
		Forms: []api.Field{{Name: "email", Label: "邮箱", Rule: "required,email"}}}
	html, err := app.Render(page, map[string]string{"body": "<form>{{user}}</form>"})
	fmt.Println("render:", html, "err:", err)

	errs, _, _ := app.Submit(page, map[string]string{"email": "bad"}, map[string]string{"body": "x"})
	fmt.Println("form errs:", errs)

	sid := app.Login("ann")
	sess, err := app.Sessions.Get(sid)
	fmt.Println("session:", sess.User, "err:", err)

	rs, ok, failed := app.Aggregate([]api.Call{
		{Name: "profile", Fn: func() (string, error) { return "ann", nil }},
		{Name: "orders", Fn: func() (string, error) { time.Sleep(20 * time.Millisecond); return "3", nil }},
	})
	fmt.Println("bff ok:", ok, "failed:", failed, "n:", len(rs))
}

func runTrim(n int) {
	l := catalog.Seed(n)
	rs, err := commands.Run(l, state.ProductRegistry(), state.DefaultCost())
	if err != nil {
		fmt.Fprintln(os.Stderr, "trim failed:", err)
		os.Exit(1)
	}
	fmt.Printf("商品数 %d，未裁剪整表序列化（未压缩）%d 字节\n", n, rs[0].Full.Raw)
	fmt.Printf("未裁剪整表内联（压缩）%d 字节\n\n", rs[0].Full.Comp)

	fmt.Println("必须服务端取的字段集合：")
	commands.WriteFields(os.Stdout, rs)

	fmt.Println("\n按端分档的首屏动作：")
	commands.WriteActions(os.Stdout, rs)

	fmt.Println("\n体积账：")
	commands.WriteVolume(os.Stdout, rs)
	fmt.Printf("\n压缩必要性：")
	need := 0
	for _, r := range rs {
		if commands.CompressionNeeded(r) {
			need++
			fmt.Printf(" %s 裁剪后未压缩 %d > 预算 %d；", r.Profile, r.Plan.RawBytes, r.Policy.MaxInlineBytes)
		}
	}
	if need == 0 {
		fmt.Print(" 各档裁剪后未压缩均已低于预算")
	}
	fmt.Println()

	fmt.Println("\n延迟（确定性成本模型 600ns/字节 + 80ms/次按需往返）：")
	commands.WriteLatency(os.Stdout, rs)

	fmt.Println("\n交互延迟差值（展开下拉框，裁剪按需取 vs 全量内联）：")
	for _, r := range rs {
		fmt.Printf("  %-12s +%.1fms\n", r.Profile, float64(commands.InteractionDelta(r))/1e6)
	}
}
