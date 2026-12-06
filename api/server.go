package api

import (
	"net/http"

	"goweb/internal/boot"
)

// Server 把 App 暴露为 HTTP 服务，承载三条与水合同源相关的路由：
//   - GET /                 首屏 SSR HTML（内含版本化状态信封与运行时引用）；
//   - GET /api/boot-state   内联状态读不懂时的服务端重取端点（权威快照，只取一次）；
//   - GET /boot.js          同源分发的零依赖水合运行时。
type Server struct {
	App *App
	// ViewFor 从请求解析首屏权威视图；为 nil 时使用 DefaultBootView。
	ViewFor func(r *http.Request) BootView
}

// NewServer 建 HTTP 服务，默认视图支持 ?variant=gray|blue 便于人工核对一致性。
func NewServer(app *App) *Server {
	return &Server{
		App: app,
		ViewFor: func(r *http.Request) BootView {
			v := DefaultBootView()
			if variant := r.URL.Query().Get("variant"); variant == "gray" || variant == "blue" {
				v.CTAVariant = variant
			}
			if u := r.URL.Query().Get("user"); u != "" {
				v.User = u
			}
			return v
		},
	}
}

// Handler 返回路由处理器。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc(boot.RefetchPath, s.handleBootState)
	mux.HandleFunc(boot.RuntimePath, s.handleRuntimeJS)
	mux.HandleFunc(CSSPath, s.handleCSS)
	return mux
}

func (s *Server) view(r *http.Request) BootView {
	if s.ViewFor != nil {
		return s.ViewFor(r)
	}
	return DefaultBootView()
}

// handleIndex 渲染首屏页面。?bootfault=parse|version|shape 可注入内联故障，
// 用于人工/集成验证客户端降级重取。
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	view := s.view(r)
	fault := r.URL.Query().Get("bootfault")

	page := Page{
		Name:  "signup",
		Title: "注册 goweb",
		Data:  map[string]any{"user": view.User, "theme": view.Theme},
		Forms: []Field{{Name: "email", Label: "邮箱", Rule: "required,email"}},
		Errs:  view.FormErrs,
	}
	slots := map[string]string{"body": SignupBodyHTML(view)}

	htmlOut, _, err := s.App.RenderWithBootFault(page, slots, view, fault)
	if err != nil {
		http.Error(w, "render failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(htmlOut))
}

// handleBootState 输出与首屏信封同构的权威状态 JSON，供降级重取。
func (s *Server) handleBootState(w http.ResponseWriter, r *http.Request) {
	view := s.view(r)
	raw, err := boot.Encode(boot.NewEnvelope(view.Data()))
	if err != nil {
		http.Error(w, "encode boot state failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}

// handleRuntimeJS 分发内嵌的 boot.js。
func (s *Server) handleRuntimeJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write([]byte(boot.RuntimeJS))
}

// handleCSS 分发内嵌的首屏样式（class 变体到颜色的投影）。
func (s *Server) handleCSS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write([]byte(appCSS))
}
