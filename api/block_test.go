package api

import (
	"strings"
	"testing"
	"time"

	"goweb/internal/boundary"
	"goweb/internal/model"
)

// 端到端：真实模板引擎 + 区块错误边界。一个区块超时、一个 panic，
// 其余区块与页面骨架必须照常输出，不能整页 500 白屏。
func TestRenderBlocksIsolatesFailure(t *testing.T) {
	layout := "<t>{{title}}</t><b>{{slot:body}}{{slot:side}}</b>{{slot:foot}}"
	a, err := New(DefaultOptions(), layout, nil)
	if err != nil {
		t.Fatal(err)
	}
	page := Page{Title: "工作台", Data: map[string]any{"n": 1}}
	blocks := []Block{
		{Name: "body", Title: "主面板", Render: func() (string, error) { return "<main>正常主面板</main>", nil }},
		{Name: "side", Title: "侧边推荐", Render: func() (string, error) { return "", model.ErrBudget }},
		{Name: "foot", Title: "页脚动态", Render: func() (string, error) { panic("boom") }},
	}
	htmlOut, reports, err := a.RenderBlocks(page, blocks)
	if err != nil {
		t.Fatalf("区块失败不应冒泡成整页错误：%v", err)
	}
	if len(reports) != 3 {
		t.Fatalf("应有三个区块报告，实为 %d", len(reports))
	}
	// 健康区块与骨架保留。
	if !strings.Contains(htmlOut, "<main>正常主面板</main>") {
		t.Fatalf("健康区块丢失：%s", htmlOut)
	}
	if !strings.Contains(htmlOut, "<t>工作台</t>") {
		t.Fatalf("页面骨架丢失：%s", htmlOut)
	}
	// 降级区块可见、带错误类型、可重试，且没有未替换的插槽占位。
	if strings.Contains(htmlOut, "{{slot:") {
		t.Fatalf("存在未渲染插槽，可能产生空白：%s", htmlOut)
	}
	if !strings.Contains(htmlOut, `data-error-kind="timeout"`) ||
		!strings.Contains(htmlOut, `data-error-kind="internal"`) {
		t.Fatalf("降级区块必须报出错误类型：%s", htmlOut)
	}
	if strings.Count(htmlOut, "boundary-retry") != 2 {
		t.Fatalf("两个可重试降级区块都应有重试按钮：%s", htmlOut)
	}
	if !strings.Contains(htmlOut, "侧边推荐加载超时") {
		t.Fatal("降级提示必须用户可见，不能静默消失")
	}
}

// BFF 聚合结果里的错误类型要能一路传到边界兜底，而不是只留区块名。
func TestBlocksFromResultsKeepsErrorKind(t *testing.T) {
	a := newApp(t)
	a.Opt.BudgetMS = 10
	rs, _, failed := a.Aggregate([]Call{
		{Name: "slow", Fn: func() (string, error) { time.Sleep(50 * time.Millisecond); return "x", nil }},
		{Name: "fast", Fn: func() (string, error) { return "ok", nil }},
	})
	if len(failed) != 1 || failed[0] != "slow" {
		t.Fatalf("超时路应被记为失败：%v", failed)
	}
	blocks := a.BlocksFromResults(rs,
		func(r Result) string { return r.Name },
		func(r Result) (string, error) { return "<p>" + r.Out + "</p>", nil })
	slots, reports := boundary.RenderBlocks(blocks)
	if !strings.Contains(slots["slow"], `data-error-kind="timeout"`) {
		t.Fatalf("超时错误类型应透传到兜底：%s", slots["slow"])
	}
	if !strings.Contains(slots["fast"], "<p>ok</p>") {
		t.Fatalf("成功路应正常渲染：%s", slots["fast"])
	}
	if len(reports) != 2 {
		t.Fatalf("报告数不对：%d", len(reports))
	}
}
