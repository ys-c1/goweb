package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"goweb/internal/idempotency"
	"goweb/internal/order"
)

// sidCookie 是会话 cookie 名。
const sidCookie = "goweb_sid"

// OrderServer 把下单链路挂到 HTTP：
//
//	GET  /login          登录（建服务端会话）
//	GET  /orders/new     下单表单：服务端签发/复用会话内 order_token，
//	                     页面内含“提交即禁用按钮”的前端降概率脚本
//	POST /orders         下单：后端 order.Service 做幂等去重（正确性边界）
//	GET  /orders/confirm 订单确认页
//
// 前端禁按钮与后端幂等在同一个可运行服务里并存，便于对照与 curl 核对。
type OrderServer struct {
	App    *App
	Orders *order.Service
}

// NewOrderServer 组装下单 HTTP 服务（幂等表 TTL 24h）。
func NewOrderServer(a *App) *OrderServer {
	idem := idempotency.NewStore(24 * time.Hour)
	repo := order.NewRepository()
	return &OrderServer{App: a, Orders: order.NewService(idem, repo, idempotency.FullKey)}
}

// Handler 返回路由处理器。
func (s *OrderServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/login", s.handleLogin)
	mux.HandleFunc("/orders/new", s.handleOrderForm)
	mux.HandleFunc("/orders", s.handleCreate)
	mux.HandleFunc("/orders/confirm", s.handleConfirm)
	return mux
}

func (s *OrderServer) renderHTML(w http.ResponseWriter, status int, title, body string) {
	page := Page{Name: "order", Title: title, Data: map[string]any{}}
	out, err := s.App.Render(page, map[string]string{"body": body})
	if err != nil {
		http.Error(w, "渲染失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(out))
}

// sessionUser 从 cookie 解析会话用户；失败已写响应。
func (s *OrderServer) sessionUser(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	c, err := r.Cookie(sidCookie)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		http.Error(w, "未登录：请先访问 /login", http.StatusUnauthorized)
		return "", "", false
	}
	sess, err := s.App.Sessions.Get(c.Value)
	if err != nil {
		http.Error(w, "会话无效或已过期，请重新 /login", http.StatusUnauthorized)
		return "", "", false
	}
	return sess.User, c.Value, true
}

func setSessionCookie(w http.ResponseWriter, sid string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sidCookie,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   1800,
	})
}

func (s *OrderServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	body := `<main style="max-width:720px;margin:48px auto;font-family:sans-serif;line-height:1.7">
<h1>goweb 下单幂等演示</h1>
<p>事故场景：表单双击 / 接口重试，后端收到两次完全相同的请求，建了两条订单。</p>
<ul>
<li><a href="/login">1. 登录（建会话）</a></li>
<li><a href="/orders/new">2. 打开下单表单（含幂等令牌与防双击脚本）</a></li>
</ul>
<p>核对方式见 <code>artifacts/idempotency-report.md</code> 与 <code>go run ./cmd/idemsim</code>。</p>
</main>`
	s.renderHTML(w, http.StatusOK, "goweb 下单幂等演示", body)
}

func (s *OrderServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if u := strings.TrimSpace(r.URL.Query().Get("user")); u != "" {
			sid := s.App.Login(u)
			setSessionCookie(w, sid)
			http.Redirect(w, r, "/orders/new", http.StatusSeeOther)
			return
		}
		body := `<main style="max-width:480px;margin:64px auto;font-family:sans-serif">
<h2>登录（演示）</h2>
<form method="post" action="/login">
<label>用户名 <input name="user" required placeholder="ann"></label>
<button type="submit">登录</button>
</form>
<p>curl 快捷方式：<code>GET /login?user=ann</code> 会直接种会话 cookie。</p>
</main>`
		s.renderHTML(w, http.StatusOK, "登录", body)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "表单解析失败", http.StatusBadRequest)
		return
	}
	user := strings.TrimSpace(r.FormValue("user"))
	if user == "" {
		http.Error(w, "用户名不能为空", http.StatusBadRequest)
		return
	}
	sid := s.App.Login(user)
	setSessionCookie(w, sid)
	http.Redirect(w, r, "/orders/new", http.StatusSeeOther)
}

// checkoutToken 取会话锚定的下单意图令牌；没有就签发并写回会话。
// 令牌在同一次下单流程内跨表单刷新/重试保持不变，这是覆盖双击与重试的关键。
func (s *OrderServer) checkoutToken(sid string) (string, error) {
	tok, err := s.App.Sessions.GetData(sid, order.CheckoutTokenKey)
	if err != nil {
		return "", err
	}
	if tok != "" {
		return tok, nil
	}
	tok = idempotency.NewToken()
	if err := s.App.Sessions.SetData(sid, order.CheckoutTokenKey, tok); err != nil {
		return "", err
	}
	return tok, nil
}

func (s *OrderServer) handleOrderForm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, sid, ok := s.sessionUser(w, r)
	if !ok {
		return
	}
	tok, err := s.checkoutToken(sid)
	if err != nil {
		http.Error(w, "会话失效: "+err.Error(), http.StatusUnauthorized)
		return
	}
	body := orderFormHTML(tok, nil, nil)
	page := Page{Name: "order", Title: "提交订单", Data: map[string]any{"user": user}}
	out, err := s.App.Render(page, map[string]string{"body": body})
	if err != nil {
		http.Error(w, "渲染失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(out))
}

// orderFormJSON 是 JSON 下单请求体。
type orderFormJSON struct {
	IDEMToken      string `json:"idem_token"`
	IdempotencyKey string `json:"idempotency_key"`
	Name           string `json:"name"`
	Phone          string `json:"phone"`
	SKU            string `json:"sku"`
	Qty            string `json:"qty"`
	Address        string `json:"address"`
}

func (s *OrderServer) handleCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, sid, ok := s.sessionUser(w, r)
	if !ok {
		return
	}

	var (
		token  string
		fields = map[string]string{}
		vals   = map[string]string{}
		asJSON = strings.Contains(r.Header.Get("Content-Type"), "application/json")
	)

	if asJSON {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		var j orderFormJSON
		if err := json.NewDecoder(r.Body).Decode(&j); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON 解析失败: " + err.Error()})
			return
		}
		token = firstNonEmpty(j.IDEMToken, j.IdempotencyKey, r.Header.Get("Idempotency-Key"))
		fields = map[string]string{"name": j.Name, "phone": j.Phone, "sku": j.SKU, "qty": j.Qty, "address": j.Address}
	} else {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "表单解析失败", http.StatusBadRequest)
			return
		}
		token = firstNonEmpty(r.FormValue("idem_token"), r.Header.Get("Idempotency-Key"))
		for _, f := range order.Fields {
			v := r.FormValue(f.Name)
			fields[f.Name] = v
			vals[f.Name] = v
		}
	}
	if h := r.Header.Get("Idempotency-Key"); h != "" {
		token = h // 标准 Idempotency-Key 头优先级最高
	}

	in := order.CreateInput{
		UserID:    user,
		Token:     strings.TrimSpace(token),
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		RequestID: r.Header.Get("X-Request-ID"),
		Fields:    fields,
	}
	o, replay, err := s.Orders.Create(r.Context(), in)
	if err != nil {
		s.writeCreateError(w, r, asJSON, err, token, vals)
		return
	}

	// 首次建单成功即终结本次结账意图：清掉会话锚定令牌，
	// 下次打开表单签发新令牌（“再下一单”是新意图）。
	// 已落的幂等记录保留 24h，本表单的双击/重试仍按旧令牌回放。
	if !replay {
		_ = s.App.Sessions.ClearData(sid, order.CheckoutTokenKey)
	}

	w.Header().Set("X-Order-Id", o.ID)
	if replay {
		w.Header().Set("X-Idempotent-Replay", "1")
	}
	if asJSON {
		writeJSON(w, http.StatusOK, map[string]any{
			"order_id": o.ID, "replay": replay, "user": o.UserID,
			"sku": o.SKU, "qty": o.Qty,
		})
		return
	}
	status := http.StatusOK
	body := confirmHTML(o, replay)
	s.renderHTML(w, status, "订单确认", body)
}

func (s *OrderServer) writeCreateError(w http.ResponseWriter, r *http.Request, asJSON bool, err error, token string, vals map[string]string) {
	var ve *order.ValidationError
	switch {
	case errors.As(err, &ve):
		if asJSON {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "表单校验未通过", "fields": ve.Errs})
			return
		}
		body := orderFormHTML(token, ve.Errs, vals)
		s.renderHTML(w, http.StatusUnprocessableEntity, "表单有误", body)
	case errors.Is(err, idempotency.ErrPayloadMismatch):
		if asJSON {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		s.renderHTML(w, http.StatusConflict, "幂等冲突",
			`<main style="max-width:640px;margin:64px auto;font-family:sans-serif"><h2>409 幂等键内容冲突</h2><p>`+html.EscapeString(err.Error())+`</p><p>同一幂等令牌被用于不同内容的请求，已拒绝，避免错单。</p><p><a href="/orders/new">返回重新下单</a></p></main>`)
	case errors.Is(err, order.ErrMissingToken):
		if asJSON {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, order.ErrNoUser):
		http.Error(w, "未登录", http.StatusUnauthorized)
	default:
		if asJSON {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		http.Error(w, "下单失败: "+err.Error(), http.StatusInternalServerError)
	}
}

func (s *OrderServer) handleConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, _, ok := s.sessionUser(w, r); !ok {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	o, ok := s.Orders.Repository().Get(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.renderHTML(w, http.StatusOK, "订单确认", confirmHTML(o, false))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// orderFormHTML 渲染下单表单：隐藏幂等令牌、字段错误回显、提交即禁用按钮的脚本。
func orderFormHTML(token string, errs, vals map[string]string) string {
	if errs == nil {
		errs = map[string]string{}
	}
	if vals == nil {
		vals = map[string]string{}
	}
	var b strings.Builder
	b.WriteString(`<main style="max-width:560px;margin:40px auto;font-family:system-ui,sans-serif;line-height:1.6">
<style>
form{display:grid;gap:12px} label{display:grid;gap:4px;font-size:14px}
input,select{padding:8px;border:1px solid #bbb;border-radius:6px;font-size:15px}
button{padding:10px 16px;font-size:16px;border:0;border-radius:6px;background:#2563eb;color:#fff;cursor:pointer}
button:disabled{background:#93a3c4;cursor:not-allowed}
.err{color:#b91c1c;font-size:13px}.box-err{border:1px solid #fca5a5;background:#fef2f2;padding:10px;border-radius:6px}
.hint{color:#555;font-size:13px}
</style>
<h2>提交订单</h2>
<form id="order-form" method="post" action="/orders">
<input type="hidden" name="idem_token" value="`)
	b.WriteString(html.EscapeString(token))
	b.WriteString(`">
`)
	writeField(&b, "name", "收货人", "text", vals["name"], errs["name"], "请输入收货人姓名")
	writeField(&b, "phone", "手机号", "tel", vals["phone"], errs["phone"], "11 位手机号")
	writeSelect(&b, "sku", "商品", vals["sku"], errs["sku"])
	writeField(&b, "qty", "数量", "number", vals["qty"], errs["qty"], "1-99")
	writeField(&b, "address", "收货地址", "text", vals["address"], errs["address"], "省市区+详细地址")
	if len(errs) > 0 {
		b.WriteString(`<div class="box-err">表单有 ` + fmt.Sprint(len(errs)) + ` 项错误，请修正后重新提交（令牌不变，不会重复建单）。</div>`)
	}
	b.WriteString(`<button id="submit-btn" type="submit">提交订单</button>
</form>
<p class="hint">前端防双击：点击提交后按钮立即禁用；它只能降低重复概率，
真正的幂等由后端按「用户 + 表单 + 下单令牌 + 内容指纹」保证。</p>
<script>
(function () {
  var form = document.getElementById('order-form');
  var btn = document.getElementById('submit-btn');
  if (form && btn) {
    form.addEventListener('submit', function () {
      // 同步禁用：同一轮双击的第二次 click 落在 disabled 按钮上不再触发提交。
      btn.disabled = true;
      btn.textContent = '提交中…';
    });
    // 浏览器后退命中 bfcache 时恢复按钮，避免页面卡死。
    window.addEventListener('pageshow', function (e) {
      if (e.persisted) { btn.disabled = false; btn.textContent = '提交订单'; }
    });
  }
})();
</script>
</main>`)
	return b.String()
}

func writeField(b *strings.Builder, name, label, typ, val, errMsg, ph string) {
	b.WriteString(`<label>` + html.EscapeString(label))
	if errMsg != "" {
		b.WriteString(` <span class="err">` + html.EscapeString(errMsg) + `</span>`)
	}
	b.WriteString(`<input name="` + name + `" type="` + typ + `" value="` + html.EscapeString(val) +
		`" placeholder="` + html.EscapeString(ph) + `"></label>`)
}

func writeSelect(b *strings.Builder, name, label, val, errMsg string) {
	opts := []string{"sku-a", "sku-b", "sku-c"}
	b.WriteString(`<label>` + html.EscapeString(label))
	if errMsg != "" {
		b.WriteString(` <span class="err">` + html.EscapeString(errMsg) + `</span>`)
	}
	b.WriteString(`<select name="` + name + `">`)
	for _, o := range opts {
		sel := ""
		if o == val {
			sel = " selected"
		}
		b.WriteString(`<option value="` + o + `"` + sel + `>` + o + `</option>`)
	}
	b.WriteString(`</select></label>`)
}

// confirmHTML 渲染订单确认/回放提示。
func confirmHTML(o *order.Order, replay bool) string {
	var banner string
	if replay {
		banner = `<div style="border:1px solid #f59e0b;background:#fffbeb;color:#92400e;padding:10px;border-radius:6px">
⚠️ 检测到重复请求：后端幂等层回放了首次结果（响应头 X-Idempotent-Replay: 1），<b>没有新建订单</b>。</div>`
	} else {
		banner = `<div style="border:1px solid #16a34a;background:#f0fdf4;color:#166534;padding:10px;border-radius:6px">✅ 订单已创建。</div>`
	}
	return fmt.Sprintf(`<main style="max-width:640px;margin:48px auto;font-family:system-ui,sans-serif;line-height:1.8">
%s
<h2>订单 %s</h2>
<ul>
<li>用户：%s</li>
<li>表单：%s</li>
<li>商品：%s × %s</li>
<li>联系方式：%s</li>
<li>地址：%s</li>
</ul>
<p><a href="/orders/new">再下一单（新令牌）</a> · <a href="/">返回首页</a></p>
</main>`, banner, html.EscapeString(o.ID), html.EscapeString(o.UserID), html.EscapeString(o.FormID),
		html.EscapeString(o.SKU), html.EscapeString(o.Qty), html.EscapeString(o.Phone), html.EscapeString(o.Address))
}
