package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"goweb/api"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: goweb demo | serve [addr]")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "demo":
		runDemo()
	case "serve":
		addr := ":8080"
		if len(os.Args) >= 3 {
			addr = os.Args[2]
		}
		runServe(addr)
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q；usage: goweb demo | serve [addr]\n", os.Args[1])
		os.Exit(2)
	}
}

// runDemo 保留骨架原有的命令行演示。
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

// runServe 启动下单幂等演示服务：/login → /orders/new → POST /orders。
func runServe(addr string) {
	layout := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{title}}</title></head><body>{{slot:body}}{{partial:foot}}</body></html>`
	app, err := api.New(api.DefaultOptions(), layout, map[string]string{"foot": ""})
	if err != nil {
		log.Fatalf("init failed: %v", err)
	}
	srv := api.NewOrderServer(app)
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("goweb 下单幂等演示监听 http://%s （先 GET /login?user=ann 种会话）", addr)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
