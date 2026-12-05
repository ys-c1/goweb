package order

import (
	"encoding/json"
	"net/http"

	"goweb/internal/route"
)

// DetailService 是订单详情的 HTTP 服务：
// 线上路径 → route.Router（按段解码）→ 哈希键缓存 → 订单加载。
type DetailService struct {
	Router *route.Router
	Cache  *Cache
	// Load 按还原后的原始订单号加载订单（模拟下游/BFF）。
	Load func(orderNo string) (Order, error)
}

// NewDetailService 组装详情服务并注册详情路由。
func NewDetailService(load func(orderNo string) (Order, error)) *DetailService {
	r := route.New()
	_, _ = r.Add(DetailPattern)
	return &DetailService{Router: r, Cache: NewCache(), Load: load}
}

// ServeHTTP 实现 http.Handler。
//
// 关键：路径取 r.URL.EscapedPath()（保留 %2F），绝不能用 r.URL.Path——
// 后者已被 net/http 百分号解码，SO%2F2026%2F0001 会变回含字面斜杠的
// /orders/SO/2026/0001，在切段时再次被拆开。
func (s *DetailService) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	wirePath := req.URL.EscapedPath()
	_, params, ok, blocked := s.Router.Resolve(wirePath)
	if blocked {
		http.Error(w, "路由守卫拦截", http.StatusForbidden)
		return
	}
	if !ok {
		http.NotFound(w, req)
		return
	}
	orderNo := ""
	for _, p := range params {
		if p.Key == "orderId" {
			orderNo = p.Value
		}
	}
	if orderNo == "" {
		http.Error(w, "缺少 orderId 参数", http.StatusBadRequest)
		return
	}

	// 缓存键算法：对规范编码路径取 SHA-256 定长摘要（见 cache.go）。
	if body, hit := s.Cache.Get(wirePath); hit {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Cache", "HIT")
		_, _ = w.Write([]byte(body))
		return
	}

	o, err := s.Load(orderNo)
	if err != nil {
		http.Error(w, "订单不存在: "+orderNo, http.StatusNotFound)
		return
	}
	body, err := json.Marshal(o)
	if err != nil {
		http.Error(w, "渲染失败", http.StatusInternalServerError)
		return
	}
	s.Cache.Set(wirePath, string(body))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Cache", "MISS")
	_, _ = w.Write(body)
}
