package main

import (
	"fmt"
	"os"
	"time"

	"goweb/api"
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

	// 首屏状态按客户端能力位下发：同一份状态，两版客户端拿到的结构不同。
	state := api.State{
		"route.path": "/signup", "route.params": "", "session.authenticated": "true",
		"session.user": "ann", "ui.theme": "light", "ui.cta.variant": "blue",
		"form.signup.values": "", "form.signup.errors": "",
	}
	for _, h := range []string{
		"v=1.9.0;bits=flat_v1",
		"v=2.6.0;bits=flat_v1,json_envelope,nested_data,refetch",
	} {
		_, pl, err := app.RenderFor(api.FromHeader(h), page, map[string]string{"body": "<form>{{user}}</form>"}, state)
		fmt.Printf("boot %-52s shape=%-11s v=%d bytes=%d err=%v\n", h, pl.Shape, pl.Version, len(pl.Body), err)
	}
}
