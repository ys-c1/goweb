// Command skelweb 启动首屏骨架屏 + 优先级渐进渲染的本地演示服务器。
//
//	go run ./cmd/skelweb [-addr 127.0.0.1:18090] [-delay 150] [-budget 300]
//
// 路由：
//
//	GET /                     优先级组装的首屏（慢区块直出同盒骨架）
//	GET /?mode=csr            纯客户端延迟门控模式（JS 到 d 才注入骨架）
//	GET /blocks/<name>        单区块片段（feed/recommend 有模拟延迟）
//	GET /blocks/activity      空状态片段
//	GET /blocks/feed?fail=1   错误兜底 + 重试片段
//	GET /blocks/feed?empty=1  空状态片段
//	GET /static/firstscreen.js
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"time"

	"goweb/api"
	"goweb/internal/skeleton"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:18090", "监听地址")
	delay := flag.Int("delay", skeleton.DefaultDelayMS, "骨架显示门延迟 ms（推荐区间 100–250）")
	budget := flag.Int("budget", 300, "BFF 聚合预算 ms")
	flag.Parse()

	spec, err := skeleton.HomeSpec()
	if err != nil {
		log.Fatalf("首页区块声明非法: %v", err)
	}
	handler := api.NewSkelHandler(spec, demoSource(spec), *delay, *budget).Handler()

	log.Printf("goweb skeleton demo: http://%s/", *addr)
	log.Printf("  延迟门 delay=%dms（区间 [100,250]，模型转折点 250ms）；聚合预算 budget=%dms", *delay, *budget)
	log.Printf("  试试: /?mode=csr  ·  /blocks/feed  ·  /blocks/activity  ·  /blocks/feed?fail=1")
	srv := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// demoSource 用 HomeBlocks 的 DemoDelayMS 模拟下游到达，并支持 fail/empty 注入。
func demoSource(spec *skeleton.Spec) api.BlockSource {
	return func(name string, q url.Values) (string, error) {
		b, ok := spec.Get(name)
		if !ok {
			return "", fmt.Errorf("未知区块 %q", name)
		}
		if f := q.Get("fail"); f != "" && (f == name || f == "1" || f == "all") {
			return "", errors.New("demo: 下游区块返回失败")
		}
		if e := q.Get("empty"); e != "" && (e == name || e == "1" || e == "all") {
			return skeleton.EmptyStateHTML(name, skeleton.EmptySpec{
				Icon:        "search",
				Title:       "该区块暂时没有内容",
				Hint:        "这是通过 ?empty=1 注入的空结果：空状态与加载中/失败明确区分。",
				ActionLabel: "重新加载",
				ActionData:  "reload-block",
			}), nil
		}
		if b.DemoDelayMS > 0 {
			time.Sleep(time.Duration(b.DemoDelayMS) * time.Millisecond)
		}
		return b.Content, nil
	}
}
