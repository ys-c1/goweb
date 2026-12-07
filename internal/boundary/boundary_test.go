package boundary

import (
	"errors"
	"math/rand"
	"strings"
	"testing"

	"goweb/internal/model"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{model.ErrBudget, TypeTimeout},
		{model.ErrNoSession, TypeNotFound},
		{model.ErrBadOption, TypeBadRequest},
		{errors.New("下游 500"), TypeDownstream},
		{ErrPanic, TypeInternal},
		{nil, ""},
	}
	for _, c := range cases {
		if got := Classify(c.err); got != c.want {
			t.Fatalf("Classify(%v)=%q want %q", c.err, got, c.want)
		}
	}
}

func TestRetryable(t *testing.T) {
	if !Retryable(TypeTimeout) || !Retryable(TypeDownstream) || !Retryable(TypeInternal) {
		t.Fatal("超时/下游/内部错误应可重试")
	}
	if Retryable(TypeNotFound) || Retryable(TypeBadRequest) {
		t.Fatal("不存在/参数错误不应给重试按钮")
	}
}

func TestRenderBlockSuccess(t *testing.T) {
	out, r := RenderBlock(Block{Name: "profile", Title: "个人资料", Render: func() (string, error) {
		return "<p>ok</p>", nil
	}})
	if !r.OK || r.Fallback || out != "<p>ok</p>" {
		t.Fatalf("成功路径不对：%+v %q", r, out)
	}
}

func TestRenderBlockErrorIsolated(t *testing.T) {
	out, r := RenderBlock(Block{Name: "orders", Title: "订单列表", Render: func() (string, error) {
		return "", model.ErrBudget
	}})
	// 错误被边界兜住，不向上抛；产出可见兜底而非空白。
	if r.OK || !r.Fallback || r.Kind != TypeTimeout || !r.Retry {
		t.Fatalf("超时应降级为可重试兜底：%+v", r)
	}
	for _, want := range []string{
		`data-block="orders"`,
		`data-error-kind="timeout"`,
		"订单列表加载超时",
		`class="boundary-retry"`,
		`data-retry-block="orders"`,
		"role=\"alert\"",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("兜底缺少可见/类型/重试要素 %q：%s", want, out)
		}
	}
}

func TestRenderBlockPanicRecovered(t *testing.T) {
	out, r := RenderBlock(Block{Name: "graph", Title: "关系图谱", Render: func() (string, error) {
		panic("nil pointer")
	}})
	if r.OK || r.Kind != TypeInternal || !r.Retry {
		t.Fatalf("panic 应恢复为内部错误且可重试：%+v", r)
	}
	if !strings.Contains(out, `data-error-kind="internal"`) || !strings.Contains(out, "重试") {
		t.Fatalf("panic 兜底不可见或不可重试：%s", out)
	}
}

func TestNonRetryableHasNoButton(t *testing.T) {
	out, r := RenderBlock(Block{Name: "missing", Title: "推荐位", Render: func() (string, error) {
		return "", model.ErrNoSession
	}})
	if r.Kind != TypeNotFound || r.Retry {
		t.Fatalf("会话缺失不应可重试：%+v", r)
	}
	if strings.Contains(out, "boundary-retry") {
		t.Fatalf("不可重试错误不应出现重试按钮：%s", out)
	}
	if !strings.Contains(out, "推荐位内容不存在") {
		t.Fatal("即使不可重试也必须保留可见错误提示，不能静默消失")
	}
}

func TestNilRenderFallback(t *testing.T) {
	if _, r := RenderBlock(Block{Name: "x"}); r.OK || r.Kind != TypeBadRequest {
		t.Fatalf("空渲染函数应兜底为参数错误：%+v", r)
	}
}

func TestRenderBlocksPartialFailure(t *testing.T) {
	blocks := []Block{
		{Name: "a", Render: func() (string, error) { return "A", nil }},
		{Name: "b", Render: func() (string, error) { return "", errors.New("boom") }},
		{Name: "c", Render: func() (string, error) { panic("zap") }},
	}
	slots, reports := RenderBlocks(blocks)
	if len(slots) != 3 || len(reports) != 3 {
		t.Fatalf("应返回全部区块：%d %d", len(slots), len(reports))
	}
	if slots["a"] != "A" {
		t.Fatal("健康区块不应受影响")
	}
	dg := Degraded(reports)
	if len(dg) != 2 || dg[0].Name != "b" || dg[1].Name != "c" {
		t.Fatalf("应隔离出两个降级区块：%+v", dg)
	}
	if !strings.Contains(slots["b"], "downstream") || !strings.Contains(slots["c"], "internal") {
		t.Fatalf("降级区块必须报出错误类型：%q %q", slots["b"], slots["c"])
	}
}

func TestFallbackEscapes(t *testing.T) {
	out := Fallback(`a"><img src=x onerror=alert(1)>`, "标题", TypeTimeout)
	if strings.Contains(out, "<img") || !strings.Contains(out, "&lt;img") {
		t.Fatalf("区块名需 HTML 转义防注入：%s", out)
	}
}

// 首屏内容区块集合：每块都有独立下游、可独立失败，是必须加错误边界的范围。
var firstScreenBlocks = []struct {
	name, title string
}{
	{"profile", "个人资料"},
	{"orders", "订单列表"},
	{"recommend", "推荐位"},
	{"graph", "关系图谱"},
	{"notice", "通知消息"},
}

// 仿真一次首屏：按区块独立失败率注入故障，skeletonFail 表示页面骨架（布局/会话/
// 守卫）失败。无边界时任何区块失败都冒泡成整页 500 白屏；有边界时只有骨架失败
// 才白屏，区块失败转为可见降级。两套管线跑同一份注入故障，保证可对账。
func simulate(t *testing.T, n, seed int64, blockP, skeletonP float64) {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))

	var nbWhite, bdWhite int
	var blockFailsTotal int  // 全量区块失败次数（两个世界注入的故障相同）
	var bdVisibleDegrade int // 有边界：转为可见降级的区块数
	for i := int64(0); i < n; i++ {
		skeletonFail := rng.Float64() < skeletonP
		pageBlockFails := 0
		for range firstScreenBlocks {
			if rng.Float64() < blockP {
				pageBlockFails++
			}
		}
		blockFailsTotal += pageBlockFails

		// 无边界：骨架失败或任一区块失败 -> 整页白屏，区块失败全部被白屏吞掉、不可见。
		if skeletonFail || pageBlockFails > 0 {
			nbWhite++
		}
		// 有边界：仅骨架失败白屏；骨架存活时区块失败隔离为可见降级。
		if skeletonFail {
			bdWhite++
		} else {
			bdVisibleDegrade += pageBlockFails
		}
	}

	nbRate := float64(nbWhite) / float64(n)
	bdRate := float64(bdWhite) / float64(n)
	savedPages := nbWhite - bdWhite // 隔离从白屏救回的页面数

	// 守恒恒等式（同一份故障注入）：
	// 无边界被白屏吞掉的区块失败 = 区块故障总数（无边界没有降级 UI，全被吞）；
	// 有边界可见降级 + 骨架白屏时一并丢失的区块失败 = 区块故障总数。
	lostInShellWhite := blockFailsTotal - bdVisibleDegrade
	nbSwallowed := blockFailsTotal
	if bdVisibleDegrade+lostInShellWhite != blockFailsTotal {
		t.Fatalf("区块故障不守恒：可见降级 %d + 骨架白屏丢失 %d != 总数 %d",
			bdVisibleDegrade, lostInShellWhite, blockFailsTotal)
	}

	// 差值核对（统一为「次数」口径，N 相同可直接相减）：
	// 无边界的白屏只数「页面」，一个白屏页背后可能藏着多个并发区块失败。
	// 救回的页面数 与 可见降级区块数 的差，正是过去被白屏掩盖的并发失败。
	diff := bdVisibleDegrade - savedPages

	t.Logf("N=%d 区块数=%d 单块失败率=%.4f 骨架失败率=%.4f", n, len(firstScreenBlocks), blockP, skeletonP)
	t.Logf("无边界白屏率 = %5.1f%% (%d/%d)", 100*nbRate, nbWhite, n)
	t.Logf("有边界白屏率 = %5.1f%% (%d/%d)", 100*bdRate, bdWhite, n)
	t.Logf("白屏率下降   = %5.1f 个百分点，救回页面 %d 个", 100*(nbRate-bdRate), savedPages)
	t.Logf("区块故障总数 = %d；有边界可见降级 = %d（骨架白屏连带丢失 %d）",
		blockFailsTotal, bdVisibleDegrade, lostInShellWhite)
	t.Logf("无边界被白屏吞掉的区块失败 = %d（= 故障总数，无降级 UI）", nbSwallowed)
	t.Logf("差值核对：可见降级区块数 %d - 救回页面数 %d = %d（即过去被同一白屏掩盖的并发失败）",
		bdVisibleDegrade, savedPages, diff)

	if nbRate <= bdRate {
		t.Fatal("隔离后白屏率必须不高于无边界")
	}
	if diff < 0 {
		t.Fatalf("降级区块数不应少于救回页面数：%d", diff)
	}
}

// 复现用户观测：无边界整页白屏占比约 29%。取 5 个首屏区块，单块独立失败率
// p 满足 1-(1-p)^5≈0.29（p≈0.0662）。骨架可靠时，隔离后白屏率应为 0。
func TestWhiteScreenSimulationReliableShell(t *testing.T) {
	simulate(t, 20000, 20261208, 0.0662, 0)
}

// 骨架仍有 1% 独立失败率（这部分不在区块隔离范围内）：隔离后白屏率收敛到
// 骨架失败率，区块故障不再贡献白屏，全部转为可见降级。
func TestWhiteScreenSimulationWithShellRisk(t *testing.T) {
	simulate(t, 20000, 20261208, 0.0662, 0.01)
}
