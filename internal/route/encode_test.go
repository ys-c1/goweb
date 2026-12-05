package route

import (
	"net/url"
	"testing"
)

func TestEncodeSegmentEscapesSeparator(t *testing.T) {
	cases := []struct{ in, want string }{
		{"SO/2026/0001", "SO%2F2026%2F0001"}, // 斜杠是路径分隔符，段内必须编码
		{"a b", "a%20b"},                     // 段内空格用 %20，而不是 QueryEscape 的 '+'
		{"a%b", "a%25b"},                     // 百分号先编码，避免二次解码歧义
		{"a?b#c", "a%3Fb%23c"},               // 保留字符不能越段
		{"订单/2026/007", "%E8%AE%A2%E5%8D%95%2F2026%2F007"},
		{"SO20260001", "SO20260001"}, // 安全字符保持原样
	}
	for _, c := range cases {
		if got := EncodeSegment(c.in); got != c.want {
			t.Errorf("EncodeSegment(%q) = %q, want %q", c.in, got, c.want)
		}
		back, err := DecodeSegment(EncodeSegment(c.in))
		if err != nil || back != c.in {
			t.Errorf("段编解码往返失败：in=%q back=%q err=%v", c.in, back, err)
		}
	}
}

func TestBuildPathIsSegmentWise(t *testing.T) {
	// 单参数、值内含两个斜杠：结构斜杠 1 个 + 值内编码斜杠 2 个。
	got, err := BuildPath("/orders/:orderId", map[string]string{"orderId": "SO/2026/0001"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "/orders/SO%2F2026%2F0001"; got != want {
		t.Fatalf("按段构造错误：got %q want %q", got, want)
	}
	// 关键不变量：构造结果按 '/' 切分后段数必须与模式一致（2 段），
	// 即值里的斜杠没有变成新的结构分隔符。
	if n := len(SplitSegments(got)); n != len(SplitSegments("/orders/:orderId")) {
		t.Fatalf("编码后段数漂移：path=%q segments=%d", got, n)
	}

	// 多参数：两个参数各自含分隔符，结构段边界不受影响。
	got, err = BuildPath("/users/:userId/orders/:orderId",
		map[string]string{"userId": "u/42", "orderId": "SO/1"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "/users/u%2F42/orders/SO%2F1"; got != want {
		t.Fatalf("多参数按段构造错误：got %q want %q", got, want)
	}
	if n := len(SplitSegments(got)); n != 4 {
		t.Fatalf("多参数路径段数应为 4，实为 %d（%q）", n, got)
	}

	// 普通值与静态模式。
	got, err = BuildPath("/user/:id/orders", map[string]string{"id": "42"})
	if err != nil || got != "/user/42/orders" {
		t.Fatalf("普通构造异常：got=%q err=%v", got, err)
	}

	// 缺参数必须报错，而不是拼出空段。
	if _, err := BuildPath("/orders/:orderId", map[string]string{}); err == nil {
		t.Fatal("缺少参数应报错")
	}
}

func TestResolveEncodedSlashRoundTrip(t *testing.T) {
	r := New()
	if _, err := r.Add("/orders/:orderId"); err != nil {
		t.Fatal(err)
	}
	// 构造侧：含斜杠编号 → 段编码路径。
	built, err := BuildPath("/orders/:orderId", map[string]string{"orderId": "SO/2026/0001"})
	if err != nil {
		t.Fatal(err)
	}
	// 解析侧：在编码路径上匹配，逐段解码还原原值。
	idx, params, ok, blocked := r.Resolve(built)
	if idx != 0 || !ok || blocked {
		t.Fatalf("编码路径应命中：idx=%d ok=%v blocked=%v", idx, ok, blocked)
	}
	if len(params) != 1 || params[0].Key != "orderId" || params[0].Value != "SO/2026/0001" {
		t.Fatalf("参数还原错误：%+v", params)
	}
}

func TestResolvePlainPathStillWorks(t *testing.T) {
	r := New()
	_, _ = r.Add("/user/:id/orders")
	idx, params, ok, _ := r.Resolve("/user/42/orders")
	if idx != 0 || !ok || len(params) != 1 || params[0].Value != "42" {
		t.Fatalf("普通路径回归失败：idx=%d ok=%v params=%v", idx, ok, params)
	}
}

// TestWholeStringUnescapeTrap 钉住任务里的关键反例：
// 若先对整条路径 Unescape 再切段，%2F 会还原成 '/'，含分隔符的参数必然再次错配。
// 正确实现（先切段、逐段解码）在同一输入上必须成功。
func TestWholeStringUnescapeTrap(t *testing.T) {
	r := New()
	_, _ = r.Add("/orders/:orderId")
	wire := "/orders/SO%2F2026%2F0001"

	wholeDecoded, err := url.PathUnescape(wire)
	if err != nil {
		t.Fatal(err)
	}
	if wholeDecoded != "/orders/SO/2026/0001" {
		t.Fatalf("前置事实错误：整串解码应为 %q，实为 %q", "/orders/SO/2026/0001", wholeDecoded)
	}
	// 错误顺序：整串解码后再交给路由器（等价于旧的纯文本切分）。
	if _, _, ok, _ := r.Resolve(wholeDecoded); ok {
		t.Fatal("先整串解码再切段应当匹配失败（%2F 已变回分隔符）")
	}
	// 正确顺序：直接在编码路径上 Resolve，由 match 逐段解码。
	if _, params, ok, _ := r.Resolve(wire); !ok || params[0].Value != "SO/2026/0001" {
		t.Fatalf("逐段解码应正确还原：ok=%v params=%v", ok, params)
	}
}

func TestResolveMalformedEscapeSegment(t *testing.T) {
	r := New()
	_, _ = r.Add("/orders/:orderId")
	if _, _, ok, _ := r.Resolve("/orders/%zz"); ok {
		t.Fatal("非法百分号编码段不应绑定参数")
	}
}

func TestParamKeys(t *testing.T) {
	if got := ParamKeys("/users/:userId/orders/:orderId"); len(got) != 2 ||
		got[0] != "userId" || got[1] != "orderId" {
		t.Fatalf("ParamKeys 错误：%v", got)
	}
}
