package api

import (
	"errors"
	"strings"
	"testing"

	"goweb/internal/model"
)

// slotTestLayout 同时含两个必填区块（header/recommend）与一个选填区块（aside）。
const slotTestLayout = "<html><title>{{title}}</title>" +
	"<header data-block=\"header\">{{slot:header}}</header>" +
	"<section data-block=\"recommend\" class=\"rec\">{{slot:recommend}}</section>" +
	"<aside data-block=\"aside\">{{slot:aside}}</aside>" +
	"{{partial:foot}}</html>"

func slotTestSpec(t *testing.T) *SlotSpec {
	t.Helper()
	spec, err := NewSlotSpec(
		Slot{Name: "header", Label: "站点头部", Required: true},
		Slot{Name: "recommend", Label: "推荐位", Required: true},
		Slot{Name: "aside", Label: "侧边栏榜单", Required: false},
	)
	if err != nil {
		t.Fatalf("建声明失败：%v", err)
	}
	return spec
}

func newSlotApp(t *testing.T, layout string, spec *SlotSpec) *App {
	t.Helper()
	a, err := NewWithSlots(DefaultOptions(), layout, map[string]string{"foot": "<footer>v1</footer>"}, spec)
	if err != nil {
		t.Fatalf("NewWithSlots 失败：%v", err)
	}
	return a
}

func slotFullSupply() map[string]string {
	return map[string]string{
		"header":    "<a>Goweb</a>",
		"recommend": "<ul><li>推荐商品</li></ul>",
		"aside":     "<ol>热榜</ol>",
	}
}

func TestNewWithSlotsBindsDeclarationToLayout(t *testing.T) {
	spec := slotTestSpec(t)
	if _, err := NewWithSlots(DefaultOptions(), slotTestLayout, nil, spec); err != nil {
		t.Fatalf("声明与布局一致应建应用成功：%v", err)
	}

	// 布局删掉推荐位占位，但声明里还有：启动期就要报“模板里没写”。
	drifted := strings.Replace(slotTestLayout, "{{slot:recommend}}", "", 1)
	_, err := NewWithSlots(DefaultOptions(), drifted, nil, spec)
	if !errors.Is(err, model.ErrBadOption) {
		t.Fatalf("占位漂移应返回参数契约错误 model.ErrBadOption：%v", err)
	}
	// 绑定错误文案带区块名，改版时能直接定位区块。
	if !strings.Contains(err.Error(), "推荐位") || !strings.Contains(err.Error(), "recommend") {
		t.Fatalf("漂移错误应带区块名：%v", err)
	}

	if _, err := NewWithSlots(DefaultOptions(), slotTestLayout, nil, nil); err == nil {
		t.Fatal("nil 契约应报错并引导用 New")
	}
}

func TestRenderCheckedMissingRequiredErrorsWithBlockName(t *testing.T) {
	a := newSlotApp(t, slotTestLayout, slotTestSpec(t))
	supply := slotFullSupply()
	delete(supply, "recommend") // 事故：推荐位没提供

	html, warns, err := a.RenderChecked(Page{Title: "首页"}, supply)
	if err == nil {
		t.Fatal("必填插槽缺失必须报错")
	}
	if !errors.Is(err, ErrSlotMissing) {
		t.Fatalf("应可 errors.Is 到 ErrSlotMissing：%v", err)
	}
	if html != "" {
		t.Fatalf("必填缺失时不应产出 HTML，实为：%s", html)
	}
	if !strings.Contains(err.Error(), "推荐位") || !strings.Contains(err.Error(), "recommend") {
		t.Fatalf("错误必须带区块名，否则改版仍要人肉比对截图：%v", err)
	}
	// 告警里也应能看到带名的缺省记录。
	var named bool
	for _, w := range warns {
		if strings.Contains(w.Message, "推荐位") {
			named = true
		}
	}
	if !named {
		t.Fatalf("返回的告警应带区块名：%+v", warns)
	}
}

func TestRenderCheckedOptionalMissingWarnsAndRendersBlank(t *testing.T) {
	a := newSlotApp(t, slotTestLayout, slotTestSpec(t))
	supply := slotFullSupply()
	delete(supply, "aside") // 只缺选填

	html, warns, err := a.RenderChecked(Page{Title: "首页"}, supply)
	if err != nil {
		t.Fatalf("选填缺省不应报错：%v", err)
	}
	if len(warns) != 1 || !strings.Contains(warns[0].Message, "侧边栏榜单") {
		t.Fatalf("应有 1 条带区块名的选填告警：%+v", warns)
	}
	if !strings.Contains(html, `<aside data-block="aside"></aside>`) {
		t.Fatalf("选填插槽应按预期渲染空白标签：%s", html)
	}
	if !strings.Contains(html, "推荐商品") {
		t.Fatalf("必填的推荐位应正常渲染：%s", html)
	}
}

func TestRenderCheckedAllFilled(t *testing.T) {
	a := newSlotApp(t, slotTestLayout, slotTestSpec(t))
	html, warns, err := a.RenderChecked(Page{Title: "首页"}, slotFullSupply())
	if err != nil {
		t.Fatal(err)
	}
	if len(warns) != 0 {
		t.Fatalf("全部满足不应有告警：%+v", warns)
	}
	for _, want := range []string{"<a>Goweb</a>", "推荐商品", "<ol>热榜</ol>", "<footer>v1</footer>"} {
		if !strings.Contains(html, want) {
			t.Fatalf("渲染结果缺少 %q：%s", want, html)
		}
	}
}

func TestSubmitCheckedCombinesFormErrorsAndSlotContract(t *testing.T) {
	a := newSlotApp(t, slotTestLayout, slotTestSpec(t))
	page := Page{Title: "注册", Forms: []Field{{Name: "email", Label: "邮箱", Rule: "required,email"}}}

	// 表单无效 + 推荐位缺失：表单错误与插槽契约错误同时可见。
	supply := slotFullSupply()
	delete(supply, "recommend")
	errs, html, _, err := a.SubmitChecked(page, map[string]string{"email": "bad"}, supply)
	if err == nil || !errors.Is(err, ErrSlotMissing) {
		t.Fatalf("应返回必填插槽错误：%v", err)
	}
	if _, ok := errs["email"]; !ok {
		t.Fatalf("表单错误应照常收集：%v", errs)
	}
	if html != "" {
		t.Fatalf("插槽契约失败时 HTML 应为空：%s", html)
	}

	// 表单通过、必填齐全、只缺选填：返回表单空表 + HTML + 选填告警。
	errs, html, warns, err := a.SubmitChecked(page, map[string]string{"email": "a@example.com"},
		slotFullSupply())
	if err != nil || len(errs) != 0 {
		t.Fatalf("表单与契约都应通过：err=%v errs=%v", err, errs)
	}
	if len(warns) != 0 || !strings.Contains(html, "推荐商品") {
		t.Fatalf("齐全时应无告警且正常渲染：warns=%v", warns)
	}
}

func TestLegacyRenderWithoutSpecRemainsLenient(t *testing.T) {
	// 基线行为不被破坏：用 New（无契约）时，缺插槽依旧渲染空白、不报错。
	a := newApp(t) // 来自 api_test.go 的 helper：布局只有 {{slot:body}}
	html, err := a.Render(Page{Title: "首页"}, nil)
	if err != nil {
		t.Fatalf("无契约的旧入口应保持宽松：%v", err)
	}
	if !strings.Contains(html, "<b></b>") {
		t.Fatalf("缺插槽应渲染空白：%s", html)
	}
}
