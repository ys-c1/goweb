package main

import (
	"fmt"
	"os"
	"time"

	"goweb/api"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "demo":
		runDemo()
	case "order-audit":
		runOrderAudit()
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q: want demo|order-audit\n", os.Args[1])
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: goweb [demo|order-audit] [flags]")
	fmt.Fprintln(os.Stderr, "  demo         渲染/表单/会话/BFF 骨架演示")
	fmt.Fprintln(os.Stderr, "  order-audit  订单号含斜杠的路由错配审计与修复实证（写出 artifacts/order-audit）")
}

func runDemo() {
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
