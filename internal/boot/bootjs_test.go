package boot

import (
	"os/exec"
	"testing"
)

// TestBootRuntimeJS 用 Node 真实执行 static/boot.test.mjs，
// 验证被 go:embed 分发的浏览器运行时决策与 PlanHydration 契约一致。
// 环境没有 node 时跳过（CI 纯 Go 环境仍可跑其余测试）。
func TestBootRuntimeJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("未找到 node，跳过 boot.js 运行时测试")
	}

	if out, err := exec.Command(node, "--check", "static/boot.js").CombinedOutput(); err != nil {
		t.Fatalf("boot.js 语法检查失败: %v\n%s", err, out)
	}

	cmd := exec.Command(node, "--test", "static/boot.test.mjs")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("boot.js 运行时测试失败: %v\n%s", err, out)
	}
	t.Logf("node --test 通过:\n%s", out)
}
