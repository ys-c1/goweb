// Command warmup 是发布后页面预热的生产入口：
// 读取页面清单（JSON），按热度排序/路由分组，以有界并发调用渲染服务，
// 支持断点续跑、失败重试与按线上在途水位让路。
//
// 示例：
//
//	go run ./cmd/warmup --manifest examples/warmup-pages.json
//	go run ./cmd/warmup --manifest pages.json --concurrency 6 \
//	    --render-url http://127.0.0.1:8080/render \
//	    --traffic-url http://127.0.0.1:8080/metrics/online-inflight
//	go run ./cmd/warmup --manifest examples/warmup-pages.json --dry-run --reset
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"goweb/internal/warmup"
)

// Manifest 是预热清单与运行参数（命令行 flag 优先于清单字段）。
type Manifest struct {
	Concurrency      int             `json:"concurrency"`
	BatchSize        int             `json:"batch_size"`
	MaxAttempts      int             `json:"max_attempts"`
	RequestTimeoutMS int             `json:"request_timeout_ms"`
	Checkpoint       string          `json:"checkpoint"`
	RenderURL        string          `json:"render_url"`
	TrafficURL       string          `json:"traffic_url"`
	YieldWatermark   int             `json:"yield_watermark"`
	YieldResume      int             `json:"yield_resume"`
	Pages            []warmup.Target `json:"pages"`
}

// httpGauge 从渲染服务的水位接口读取线上在途请求数。
// 期望返回 {"online_in_flight": N} 或纯整数。
type httpGauge struct {
	url    string
	client *http.Client
}

func (g *httpGauge) OnlineInFlight() int {
	reqCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, g.url, nil)
	if err != nil {
		return 0
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return 0 // 观测接口故障时按“无压力”处理，避免预热被永久阻塞
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var probe struct {
		OnlineInFlight int `json:"online_in_flight"`
	}
	if err := json.Unmarshal(raw, &probe); err == nil {
		return probe.OnlineInFlight
	}
	var n int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(raw)), "%d", &n); err == nil {
		return n
	}
	return 0
}

func main() {
	var (
		manifestPath = flag.String("manifest", "", "页面清单 JSON 路径（必填）")
		concurrency  = flag.Int("concurrency", 0, "预热并发上限 C（覆盖清单；0 用清单/默认 6）")
		batchSize    = flag.Int("batch-size", 0, "每批页数（覆盖清单；默认 20）")
		maxAttempts  = flag.Int("max-attempts", 0, "单页最大尝试次数（覆盖清单；默认 3）")
		checkpoint   = flag.String("checkpoint", "", "断点文件路径（覆盖清单）")
		renderURL    = flag.String("render-url", "", "渲染接口 URL（覆盖清单）")
		trafficURL   = flag.String("traffic-url", "", "线上在途水位接口 URL（覆盖清单）")
		watermark    = flag.Int("yield-watermark", 0, "让路水位：线上在途≥该值暂停预热（0 用清单/关闭）")
		resume       = flag.Int("yield-resume", 0, "让路恢复阈值（滞回，默认水位一半）")
		timeoutMS    = flag.Int("timeout-ms", 0, "单次渲染超时毫秒（覆盖清单；默认 10000）")
		runID        = flag.String("run-id", "", "断点运行 ID（默认按清单内容哈希）")
		dryRun       = flag.Bool("dry-run", false, "不调用真实渲染，用本地 sleep 模拟（演练/测试）")
		reset        = flag.Bool("reset", false, "运行前删除旧断点（强制全量）")
	)
	flag.Parse()

	if strings.TrimSpace(*manifestPath) == "" {
		fmt.Fprintln(os.Stderr, "usage: warmup --manifest <pages.json> [flags]")
		os.Exit(2)
	}
	raw, err := os.ReadFile(*manifestPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取清单失败: %v\n", err)
		os.Exit(1)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		fmt.Fprintf(os.Stderr, "解析清单失败: %v\n", err)
		os.Exit(1)
	}
	if len(m.Pages) == 0 {
		fmt.Fprintln(os.Stderr, "清单中没有页面")
		os.Exit(2)
	}

	c := pick(*concurrency, m.Concurrency, 6)
	bs := pick(*batchSize, m.BatchSize, 20)
	ma := pick(*maxAttempts, m.MaxAttempts, 3)
	to := pick(*timeoutMS, m.RequestTimeoutMS, 10000)
	ckptPath := pickStr(*checkpoint, m.Checkpoint, "build/warmup-checkpoint.json")
	rURL := pickStr(*renderURL, m.RenderURL, "")
	tURL := pickStr(*trafficURL, m.TrafficURL, "")
	wm := pick(*watermark, m.YieldWatermark, 0)
	rs := pick(*resume, m.YieldResume, wm/2)

	if *reset {
		if err := os.Remove(ckptPath); err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "删除旧断点失败: %v\n", err)
			os.Exit(1)
		}
	}

	// 信号取消：Ctrl+C / SIGTERM 后优雅停止，未完成页保持 pending，下次续做。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var render warmup.RenderFunc
	switch {
	case *dryRun:
		render = func(ctx context.Context, t warmup.Target) error {
			select {
			case <-time.After(5 * time.Millisecond):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		fmt.Printf("[dry-run] 使用本地模拟渲染，共 %d 页，C=%d\n", len(m.Pages), c)
	default:
		if rURL == "" {
			fmt.Fprintln(os.Stderr, "缺少 --render-url / 清单 render_url，或使用 --dry-run")
			os.Exit(2)
		}
		client := &http.Client{Timeout: time.Duration(to) * time.Millisecond}
		render = httpRender(client, rURL, time.Duration(to)*time.Millisecond)
	}

	opts := warmup.Options{
		Concurrency: c,
		Plan:        warmup.PlanOptions{BatchSize: bs},
		MaxAttempts: ma,
		Checkpoint:  warmup.NewFileCheckpoint(ckptPath),
		RunID:       *runID,
		OnEvent:     cliEventHandler(),
	}
	if wm > 0 && tURL != "" {
		gauge := &httpGauge{url: tURL, client: &http.Client{Timeout: 2 * time.Second}}
		opts.Yield = &warmup.YieldPolicy{Watermark: wm, Resume: rs, Poll: 200 * time.Millisecond}
		opts.Traffic = gauge
		fmt.Printf("让路已启用：watermark=%d resume=%d traffic=%s\n", wm, rs, tURL)
	} else if wm > 0 {
		fmt.Fprintln(os.Stderr, "警告：设置了让路水位但未提供 --traffic-url，让路不生效")
	}

	r := warmup.NewRunner(opts)
	rep, err := r.Run(ctx, m.Pages, render)
	if err != nil {
		fmt.Fprintf(os.Stderr, "预热运行失败: %v\n", err)
		os.Exit(1)
	}

	summary := map[string]any{
		"run_id": rep.RunID, "total": rep.Total, "skipped_from_checkpoint": rep.Skipped,
		"succeeded": rep.Succeeded, "failed": rep.Failed, "batches": rep.Batches,
		"concurrency": rep.Concurrency, "max_in_flight": rep.MaxInFlight,
		"duration_ms": rep.Duration.Milliseconds(), "checkpoint": ckptPath,
	}
	out, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Println(string(out))
	if len(rep.Failed) > 0 {
		fmt.Fprintf(os.Stderr, "有 %d 页预热失败，断点已记录；重跑本命令即可续做\n", len(rep.Failed))
		os.Exit(1)
	}
	fmt.Println("预热完成：全部页面成功（断点可用于下次增量续跑）")
}

func cliEventHandler() func(warmup.Event) {
	return func(e warmup.Event) {
		switch e.Type {
		case warmup.EvBatchStart:
			fmt.Printf("批次 %d/%s 开始\n", e.Batch, e.Group)
		case warmup.EvPageFail:
			if e.Err != nil {
				fmt.Printf("  ✗ %s 第%d次尝试失败: %v\n", e.Path, e.Attempt, e.Err)
			}
		case warmup.EvYield:
			fmt.Printf("  ⏸ 线上在途=%d 达到水位，预热暂停派发\n", e.MaxInFlight)
		case warmup.EvRunDone:
			fmt.Printf("运行结束：峰值并发=%d 耗时=%s\n", e.MaxInFlight, e.Elapsed.Round(time.Millisecond))
		}
	}
}

// httpRender 构造调用渲染接口的 RenderFunc：POST {"path","group"}，2xx 视为成功。
func httpRender(client *http.Client, url string, timeout time.Duration) warmup.RenderFunc {
	return func(ctx context.Context, t warmup.Target) error {
		body, _ := json.Marshal(map[string]string{"path": t.Path, "group": string(t.Group)})
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, strings.NewReader(string(body)))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("渲染接口状态码 %d", resp.StatusCode)
		}
		return nil
	}
}

func pick(flagVal, manifestVal, def int) int {
	if flagVal != 0 {
		return flagVal
	}
	if manifestVal != 0 {
		return manifestVal
	}
	return def
}

func pickStr(flagVal, manifestVal, def string) string {
	if strings.TrimSpace(flagVal) != "" {
		return flagVal
	}
	if strings.TrimSpace(manifestVal) != "" {
		return manifestVal
	}
	return def
}
