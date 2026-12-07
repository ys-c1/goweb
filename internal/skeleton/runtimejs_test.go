package skeleton

import (
	"os/exec"
	"testing"
)

// TestRuntimeJSWithNode 用 Node 真实执行 static/firstscreen.test.mjs，
// 验证随 Go 二进制分发的浏览器运行时决策与 DelayModel.Gate 契约一致。
// 环境没有 node 时跳过（纯 Go CI 仍可跑其余测试）。
func TestRuntimeJSWithNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("未找到 node，跳过 firstscreen.js 运行时测试")
	}
	if out, err := exec.Command(node, "--check", "static/firstscreen.js").CombinedOutput(); err != nil {
		t.Fatalf("firstscreen.js 语法检查失败: %v\n%s", err, out)
	}
	cmd := exec.Command(node, "--test", "static/firstscreen.test.mjs")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("firstscreen.js 运行时测试失败: %v\n%s", err, out)
	}
	t.Logf("node --test 通过:\n%s", out)
}
