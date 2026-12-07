package main

import (
	"fmt"
	"os"
	"time"

	"goweb/api"
	"goweb/internal/refresh"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: goweb demo | goweb refresh")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "refresh":
		runRefreshDemo()
		return
	case "demo":
	default:
		fmt.Fprintln(os.Stderr, "unknown command:", os.Args[1])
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
}

// runRefreshDemo 把排队与不排队两版摊开：401 占比、窗口扫描、首屏耗时。
func runRefreshDemo() {
	env := refresh.DefaultEnv()
	naive, queued := refresh.PhaseSweep(env, 100)
	fmt.Printf("相位扫描（%d 个到期时刻，每时刻十路）：\n", 100)
	fmt.Printf("  不排队  401=%4.1f%%  丢弃=%d\n", naive.UnauthPct, naive.Dropped)
	fmt.Printf("  排队    401=%4.1f%%  丢弃=%d\n", queued.UnauthPct, queued.Dropped)

	fmt.Println("固定时序（到期 400ms，续期往返 290ms，业务往返 8ms）：")
	fmt.Printf("  不排队  %+v\n", refresh.Summarize(refresh.SimulateNaive(env)))
	fmt.Printf("  排队    %+v\n", refresh.Summarize(refresh.SimulateQueued(env)))

	fmt.Println("续期窗口扫描（不排队版）：")
	for _, w := range []time.Duration{0, 100 * time.Millisecond, 200 * time.Millisecond, 290 * time.Millisecond, 400 * time.Millisecond} {
		e := env
		e.RenewWindow = w
		r := refresh.Summarize(refresh.SimulateNaive(e))
		fmt.Printf("  窗口 %-6v 401=%2d (%3.0f%%) 首屏最慢=%v\n", w, r.Unauth, r.UnauthPct, r.MaxLat)
	}
}
