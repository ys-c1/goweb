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

	// 草稿恢复：服务端在用户离开期间改写了被引用字段，恢复时重跑跨字段校验暴露冲突。
	orderPage := api.Page{Name: "order", Forms: []api.Field{
		{Name: "lo", Label: "起订下限", Rule: "required,int"},
		{Name: "hi", Label: "下单上限", Rule: "required,int,gt:lo"},
	}}
	dkey := "sess-1:order"
	app.SaveDraft(dkey, map[string]string{"hi": "10"})
	vals, rerrs, rok := app.RestoreDraft(orderPage, dkey, map[string]string{"lo": "20"})
	fmt.Println("draft restored:", rok, "vals:", vals, "cross-field errs:", rerrs)
	app.DropDraft(dkey)

	sid := app.Login("ann")
	sess, err := app.Sessions.Get(sid)
	fmt.Println("session:", sess.User, "err:", err)

	rs, ok, failed := app.Aggregate([]api.Call{
		{Name: "profile", Fn: func() (string, error) { return "ann", nil }},
		{Name: "orders", Fn: func() (string, error) { time.Sleep(20 * time.Millisecond); return "3", nil }},
	})
	fmt.Println("bff ok:", ok, "failed:", failed, "n:", len(rs))
}
