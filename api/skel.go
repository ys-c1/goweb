package api

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"goweb/internal/model"
	"goweb/internal/skeleton"
)

// BlockSource 提供单个区块的最终片段 HTML（真实内容或空状态片段）。
// 返回 error 时由处理器渲染区块级错误兜底；调用方可用 url.Values 注入
// fail/empty 等演示开关。
type BlockSource func(name string, q url.Values) (string, error)

// SkelHandler 是首屏骨架屏 + 优先级渐进渲染的 HTTP 入口：
//   - GET /                  按优先级聚合区块，高优先级先组装；
//     预算内未返回的区块降级为同盒骨架，错误降级为可重试兜底；
//   - GET /blocks/{name}     单区块片段（供 firstscreen.js 渐进替换/重试）；
//   - GET /static/firstscreen.js  浏览器延迟门与替换运行时。
type SkelHandler struct {
	Spec    *skeleton.Spec
	Source  BlockSource
	DelayMS int
	Budget  time.Duration
	JSPath  string
}

// NewSkelHandler 构造处理器；delayMS/budgetMS 传 <=0 用默认（150ms / 300ms）。
func NewSkelHandler(spec *skeleton.Spec, src BlockSource, delayMS, budgetMS int) *SkelHandler {
	if delayMS <= 0 {
		delayMS = skeleton.DefaultDelayMS
	}
	if budgetMS <= 0 {
		budgetMS = DefaultOptions().BudgetMS
	}
	return &SkelHandler{
		Spec: spec, Source: src, DelayMS: delayMS,
		Budget: time.Duration(budgetMS) * time.Millisecond,
		JSPath: "/static/firstscreen.js",
	}
}

// Handler 注册路由。
func (h *SkelHandler) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", h.handleIndex)
	mux.HandleFunc("/blocks/", h.handleBlock)
	mux.HandleFunc("/static/firstscreen.js", h.handleJS)
	return mux
}

func (h *SkelHandler) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	mode := r.URL.Query().Get("mode") // ""=ssr（默认），"csr"=客户端门控
	cfg := skeleton.NormalizeDocConfig(skeleton.DocConfig{
		Title:   "goweb · 首屏骨架屏与优先级渲染",
		DelayMS: h.DelayMS,
		Mode:    mode,
		JSPath:  h.JSPath,
	})

	ordered := h.Spec.Ordered()
	orderNames := make([]string, 0, len(ordered))
	for _, b := range ordered {
		orderNames = append(orderNames, b.Name)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	flusher, _ := w.(http.Flusher)

	// 先刷文档头（含样式与运行时），浏览器立即开始接收；
	// 随后按优先级顺序逐区块产出并 Flush——高优先级区块不等慢区块。
	_, _ = io.WriteString(w, skeleton.RenderDocumentHead(cfg, orderNames))
	if flusher != nil {
		flusher.Flush()
	}

	q := r.URL.Query()
	type settle struct{ view skeleton.PageView }
	chs := make([]chan settle, len(ordered))
	for i, b := range ordered {
		chs[i] = make(chan settle, 1)
		go func(i int, b skeleton.Block) {
			type out struct {
				s string
				e error
			}
			done := make(chan out, 1)
			go func() {
				s, err := h.Source(b.Name, q)
				done <- out{s: s, e: err}
			}()
			// 每个区块有自己的预算：超时即降级为同盒骨架，绝不拖住优先级队列。
			select {
			case o := <-done:
				if o.e != nil {
					kind := skeleton.ErrorDownstream
					if errors.Is(o.e, model.ErrNoSession) {
						kind = skeleton.ErrorNotFound
					}
					chs[i] <- settle{view: skeleton.PageView{
						Block: b, State: skeleton.StateError,
						HTML: skeleton.ErrorStateHTML(b.Name, b.Label, kind),
					}}
					return
				}
				chs[i] <- settle{view: skeleton.PageView{
					Block: b, State: skeleton.StateReady, HTML: o.s,
				}}
			case <-time.After(h.Budget):
				chs[i] <- settle{view: skeleton.PageView{
					Block: b, State: skeleton.StateLoading, HTML: skeleton.SkeletonHTML(b),
				}}
			}
		}(i, b)
	}

	// 顺序门：严格按优先级下标写出，即使低优先级先返回也不提前落字节。
	for i := range ordered {
		s := <-chs[i]
		_, _ = io.WriteString(w, skeleton.RenderSection(s.view, cfg.Mode))
		_, _ = io.WriteString(w, "\n")
		if flusher != nil {
			flusher.Flush()
		}
	}
	_, _ = io.WriteString(w, skeleton.RenderDocumentTail())
}

func (h *SkelHandler) handleBlock(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/blocks/")
	if name == "" || strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	b, ok := h.Spec.Get(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	out, err := h.Source(name, r.URL.Query())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err != nil {
		// 片段端点也返回 200 + 可见错误兜底（带重试），让运行时原地替换而不是白屏。
		kind := skeleton.ErrorDownstream
		if errors.Is(err, model.ErrBudget) {
			kind = skeleton.ErrorTimeout
		}
		w.Header().Set("X-Gw-Block-State", skeleton.ViewState(skeleton.StateError).String())
		_, _ = io.WriteString(w, skeleton.ErrorStateHTML(b.Name, b.Label, kind))
		return
	}
	w.Header().Set("X-Gw-Block-State", "ready")
	_, _ = io.WriteString(w, out)
}

func (h *SkelHandler) handleJS(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, skeleton.RuntimeJS)
}
