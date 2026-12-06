package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
)

const testLayout = `<!doctype html><html><head><title>{{title}}</title></head><body>{{slot:body}}{{partial:foot}}</body></html>`

func newOrderTestServer(t *testing.T) (*OrderServer, *httptest.Server, *http.Client) {
	t.Helper()
	app, err := New(DefaultOptions(), testLayout, map[string]string{"foot": ""})
	if err != nil {
		t.Fatal(err)
	}
	os := NewOrderServer(app)
	ts := httptest.NewServer(os.Handler())
	t.Cleanup(ts.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	return os, ts, client
}

func loginAndGetToken(t *testing.T, ts *httptest.Server, client *http.Client) string {
	t.Helper()
	// 快捷登录：种 cookie 并 303 到表单；client 自动跟随，最终拿到表单 HTML。
	resp, err := client.Get(ts.URL + "/login?user=ann")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("登录/取表单应 200，实得 %d", resp.StatusCode)
	}
	html := string(body)
	if !strings.Contains(html, `id="order-form"`) || !strings.Contains(html, "submit-btn") {
		t.Fatal("表单页应包含 order-form 与 submit-btn")
	}
	if !strings.Contains(html, "btn.disabled = true") {
		t.Fatal("表单页应包含提交即禁用按钮的防双击脚本")
	}
	m := regexp.MustCompile(`name="idem_token" value="([0-9a-f]+)"`).FindStringSubmatch(html)
	if m == nil {
		t.Fatalf("表单应含隐藏 idem_token：%s", html)
	}
	return m[1]
}

func validOrderJSON(token string, qty string) map[string]string {
	return map[string]string{
		"idem_token": token,
		"name":       "张三",
		"phone":      "13800138000",
		"sku":        "sku-a",
		"qty":        qty,
		"address":    "北京市朝阳区测试路 1 号",
	}
}

func postJSON(t *testing.T, client *http.Client, url string, v map[string]string) (int, http.Header, map[string]any, string) {
	t.Helper()
	b, _ := json.Marshal(v)
	resp, err := client.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, resp.Header, out, string(raw)
}

func TestHTTPDoubleSubmitSameTokenOneOrder(t *testing.T) {
	os, ts, client := newOrderTestServer(t)
	token := loginAndGetToken(t, ts, client)

	code1, h1, r1, _ := postJSON(t, client, ts.URL+"/orders", validOrderJSON(token, "2"))
	code2, h2, r2, _ := postJSON(t, client, ts.URL+"/orders", validOrderJSON(token, "2"))
	if code1 != http.StatusOK || code2 != http.StatusOK {
		t.Fatalf("两次提交都应 200：code1=%d code2=%d", code1, code2)
	}
	id1, _ := r1["order_id"].(string)
	id2, _ := r2["order_id"].(string)
	if id1 == "" || id1 != id2 {
		t.Fatalf("两次请求必须返回同一订单：%v vs %v", r1, r2)
	}
	if r1["replay"] != false {
		t.Fatalf("首次不应标记 replay：%v", r1)
	}
	if r2["replay"] != true || h2.Get("X-Idempotent-Replay") != "1" {
		t.Fatalf("第二次应标记回放（body=%v header=%v）", r2, h2.Get("X-Idempotent-Replay"))
	}
	if h1.Get("X-Order-Id") != id1 || h2.Get("X-Order-Id") != id1 {
		t.Fatal("X-Order-Id 应与订单号一致")
	}
	if n := os.Orders.Repository().Count(); n != 1 {
		t.Fatalf("后端订单表应只有 1 条，实得 %d", n)
	}
	if n := os.Orders.Repository().CountByUser("ann"); n != 1 {
		t.Fatalf("用户 ann 应有 1 条订单，实得 %d", n)
	}
}

func TestHTTPConcurrentDoubleClickOneOrder(t *testing.T) {
	os, ts, client := newOrderTestServer(t)
	token := loginAndGetToken(t, ts, client)

	const n = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	ids := make(chan string, n)
	replays := make(chan bool, n)
	codes := make(chan int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			code, _, out, _ := postJSON(t, client, ts.URL+"/orders", validOrderJSON(token, "1"))
			codes <- code
			if id, ok := out["order_id"].(string); ok {
				ids <- id
			}
			if rp, ok := out["replay"].(bool); ok {
				replays <- rp
			}
		}()
	}
	close(start)
	wg.Wait()
	close(ids)
	close(replays)
	close(codes)

	first := ""
	nonReplay := 0
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatalf("并发返回不同订单：%s != %s", id, first)
		}
	}
	for rp := range replays {
		if !rp {
			nonReplay++
		}
	}
	for c := range codes {
		if c != http.StatusOK {
			t.Fatalf("并发请求状态码应全 200，实得 %d", c)
		}
	}
	if nonReplay != 1 {
		t.Fatalf("16 个并发请求应只有 1 个真正建单，实得 %d", nonReplay)
	}
	if os.Orders.Repository().Count() != 1 {
		t.Fatalf("并发双击后订单表应为 1 条，实得 %d", os.Orders.Repository().Count())
	}
}

func TestHTTPSameTokenDifferentPayloadConflict(t *testing.T) {
	_, ts, client := newOrderTestServer(t)
	token := loginAndGetToken(t, ts, client)
	if code, _, _, raw := postJSON(t, client, ts.URL+"/orders", validOrderJSON(token, "2")); code != 200 {
		t.Fatalf("首次应 200：%s", raw)
	}
	code, _, out, raw := postJSON(t, client, ts.URL+"/orders", validOrderJSON(token, "9"))
	if code != http.StatusConflict {
		t.Fatalf("同令牌不同内容应 409，实得 %d body=%s", code, raw)
	}
	if _, ok := out["error"]; !ok {
		t.Fatalf("409 响应应含 error：%v", out)
	}
}

func TestHTTPRequiresSession(t *testing.T) {
	_, ts, client := newOrderTestServer(t)
	resp, err := client.Get(ts.URL + "/orders/new")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未登录取表单应 401，实得 %d", resp.StatusCode)
	}
	code, _, _, _ := postJSON(t, client, ts.URL+"/orders", validOrderJSON("tok", "1"))
	if code != http.StatusUnauthorized {
		t.Fatalf("未登录下单应 401，实得 %d", code)
	}
}

func TestHTTPFormValidationThenRetrySameToken(t *testing.T) {
	os, ts, client := newOrderTestServer(t)
	token := loginAndGetToken(t, ts, client)

	// 表单编码提交，手机号非法 → 422 且回显错误与令牌。
	form := "idem_token=" + token + "&name=" + escape("张三") +
		"&phone=123&sku=sku-a&qty=1&address=" + escape("北京市朝阳区测试路 1 号")
	resp, err := client.Post(ts.URL+"/orders", "application/x-www-form-urlencoded", strings.NewReader(form))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("校验失败应 422，实得 %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), "手机号") || !strings.Contains(string(body), token) {
		t.Fatalf("422 页面应回显字段错误并保留令牌：%s", body)
	}
	if os.Orders.Repository().Count() != 0 {
		t.Fatal("校验失败不应建单")
	}

	// 修正后同一令牌提交成功。
	form2 := "idem_token=" + token + "&name=" + escape("张三") +
		"&phone=13800138000&sku=sku-a&qty=1&address=" + escape("北京市朝阳区测试路 1 号")
	resp2, err := client.Post(ts.URL+"/orders", "application/x-www-form-urlencoded", strings.NewReader(form2))
	if err != nil {
		t.Fatal(err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("修正后应 200，实得 %d body=%s", resp2.StatusCode, body2)
	}
	if os.Orders.Repository().Count() != 1 {
		t.Fatalf("应建 1 条订单，实得 %d", os.Orders.Repository().Count())
	}
}

func escape(s string) string {
	return url.QueryEscape(s)
}
