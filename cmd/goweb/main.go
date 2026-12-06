package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"goweb/api"
	"goweb/internal/boot"
)

// serveLayout 是 HTTP 演示用布局：主题变量进 <html data-theme>，
// body 插槽与 foot 片段由 api.Server 填充，boot 标签由 RenderWithBoot 注入。
const serveLayout = `<!doctype html>
<html lang="zh-CN" data-theme="{{theme}}">
<head>
	<meta charset="utf-8">
	<meta name="viewport" content="width=device-width, initial-scale=1">
	<link rel="stylesheet" href="/app.css">
	<title>{{title}}</title>
</head>
<body>
{{slot:body}}
{{partial:foot}}
</body>
</html>`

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
		fmt.Fprintf(os.Stderr, "未知子命令 %q：usage: goweb demo | serve [addr]\n", os.Args[1])
		os.Exit(2)
	}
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

	// 水合同源演示：同一 BootView 同时决定按钮 class 与内联信封。
	view := api.DefaultBootView()
	bootPage := api.Page{Name: "signup", Title: "注册 goweb", Data: map[string]any{"user": view.User, "theme": view.Theme},
		Forms: []api.Field{{Name: "email", Label: "邮箱", Rule: "required,email"}}}
	bootHTML, env, err := app.RenderWithBoot(bootPage, map[string]string{"body": api.SignupBodyHTML(view)}, view)
	if err != nil {
		fmt.Fprintln(os.Stderr, "boot render failed:", err)
		os.Exit(1)
	}
	raw := boot.MustExtractTag(bootHTML)
	dec, err := boot.Decode(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "boot envelope decode failed:", err)
		os.Exit(1)
	}
	variant, _ := boot.GetPath(dec.Data, "ui.cta.variant")
	renderedClass := boot.CTAClass(view.CTAVariant)
	fmt.Printf("boot: envelope v=%d schema=%s cta.variant=%s renderedClass=%s tagBytes=%d\n",
		dec.V, dec.Schema, variant, renderedClass, len(raw))
	if variant != view.CTAVariant {
		fmt.Fprintln(os.Stderr, "boot: 信封状态与服务端投影不一致")
		os.Exit(1)
	}
	_ = env

	// 跑一遍确定性查验，打印与现场“四成闪烁”对应的核对结果。
	rep := boot.RunAudit(time.Now())
	fmt.Printf("audit: samples=%d flicker=%d (%.0f%%) afterFixCriticalDiffs=%d outsideDiffs=%d\n",
		rep.PooledRecords, rep.PooledFlickerEvents, rep.PooledFlickerRate*100,
		rep.AfterFix.CriticalDiffs, rep.AfterFix.OutsideDiffs)
	fmt.Println("audit report: go run ./cmd/auditor  -> artifacts/hydration-audit.md")
}

func runServe(addr string) {
	app, err := api.New(api.DefaultOptions(), serveLayout, map[string]string{
		"foot": `<footer class="foot">goweb boot v1 · <a href="/api/boot-state">boot-state</a> · <a href="/boot.js">boot.js</a></footer>`,
	})
	if err != nil {
		log.Fatalf("init failed: %v", err)
	}
	srv := api.NewServer(app)
	log.Printf("goweb serving on http://%s", addr)
	log.Printf("  首屏(内联状态): http://%s/  (可加 ?variant=gray|blue&bootfault=parse|version|shape)", addr)
	log.Printf("  降级重取端点 : http://%s%s", addr, boot.RefetchPath)
	log.Printf("  水合运行时   : http://%s%s", addr, boot.RuntimePath)
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}
