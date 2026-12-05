package tmpl

import (
	"strings"
	"testing"

	"goweb/internal/model"
)

func TestSlotNamesExtractsAndDedupes(t *testing.T) {
	layout := "<h>{{slot:header}}</h>{{slot:recommend}}<p>{{slot:recommend}}</p>{{slot:nav}}"
	got := SlotNames(layout)
	want := []string{"header", "recommend", "nav"}
	if len(got) != len(want) {
		t.Fatalf("占位名不对：got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 个占位名不对：got=%v want=%v", i, got, want)
		}
	}
}

func TestRenderMissingSlotStaysBlankAndProvidedSlotRenders(t *testing.T) {
	// 底层引擎保持宽松：未提供的插槽渲染空白、不报错（契约校验在 slot/api 层）。
	layout := "<b>{{slot:body}}</b><i>{{slot:aside}}</i>"
	out, err := Render(layout, nil, map[string]string{"body": "正文"}, model.Page{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "<b>正文</b>") {
		t.Fatalf("已提供插槽应渲染内容：%s", out)
	}
	if !strings.Contains(out, "<i></i>") {
		t.Fatalf("未提供插槽应渲染空白：%s", out)
	}
}

func TestRenderEmptyLayoutErrors(t *testing.T) {
	if _, err := Render("", nil, nil, model.Page{}); err == nil {
		t.Fatal("空布局应报错")
	}
}
