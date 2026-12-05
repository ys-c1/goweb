package main

import (
	"fmt"
	"os"
	"time"

	"goweb/api"
	"goweb/internal/route"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: goweb demo")
		os.Exit(2)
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

	// 死链场景：同一会话反复点同一个失效链接，第五次后停止自动跳转。
	router, err := route.New().Add("/user/:id/orders")
	if err != nil {
		fmt.Fprintln(os.Stderr, "route failed:", err)
		os.Exit(1)
	}
	for i := 1; i <= app.Opt.MaxFallbackRedirects+1; i++ {
		res, err := app.Resolve(router, sid, "/user/42/order")
		if err != nil {
			fmt.Fprintln(os.Stderr, "resolve failed:", err)
			os.Exit(1)
		}
		d := res.Decision
		fmt.Printf("点第 %d 次：kind=%s redirect=%v target=%s jumps=%d reason=%q\n",
			i, d.Kind, d.Redirect, d.Target, d.SessionRedirects, d.Reason)
	}

	// 三类兜底的目标彼此不同，可按类型覆盖。
	netDec, err := app.DecideNetwork(sid, "/orders")
	if err != nil {
		fmt.Fprintln(os.Stderr, "network fallback failed:", err)
		os.Exit(1)
	}
	fmt.Println("网络错兜底:", app.FallbackPage(netDec).Title, "->", netDec.Target)
}
