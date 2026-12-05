package slot

import (
	"errors"
	"strings"
	"testing"

	"goweb/internal/model"
)

// 题目里的首屏 IA：6 个不可缺区块 + 2 个选填区块。
func testSpec(t *testing.T) *Spec {
	t.Helper()
	spec, err := New(
		Slot{Name: "header", Label: "站点头部", Required: true},
		Slot{Name: "nav", Label: "主导航", Required: true},
		Slot{Name: "hero", Label: "首屏主视觉", Required: true},
		Slot{Name: "recommend", Label: "推荐位", Required: true},
		Slot{Name: "feed", Label: "最新信息流", Required: true},
		Slot{Name: "footer", Label: "页脚", Required: true},
		Slot{Name: "aside", Label: "侧边栏榜单", Required: false},
		Slot{Name: "banner", Label: "活动横幅", Required: false},
	)
	if err != nil {
		t.Fatalf("声明插槽不应失败：%v", err)
	}
	return spec
}

func fullSupply() map[string]string {
	return map[string]string{
		"header": "h", "nav": "n", "hero": "v", "recommend": "rec",
		"feed": "f", "footer": "ft", "aside": "a", "banner": "b",
	}
}

func TestNewRejectsBadDeclarations(t *testing.T) {
	cases := []struct {
		name string
		decl Slot
	}{
		{"空插槽名", Slot{Name: "  ", Label: "区块"}},
		{"空区块名", Slot{Name: "recommend", Label: ""}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := New(c.decl)
			if !errors.Is(err, model.ErrBadOption) {
				t.Fatalf("应包装 model.ErrBadOption，实为 %v", err)
			}
		})
	}

	if _, err := New(
		Slot{Name: "recommend", Label: "推荐位", Required: true},
		Slot{Name: "recommend", Label: "重复推荐位", Required: false},
	); !errors.Is(err, model.ErrBadOption) || !strings.Contains(err.Error(), "recommend") {
		t.Fatalf("重名插槽应报错且带插槽名，实为 %v", err)
	}
}

func TestRequiredSetEqualsIndispensableBlocks(t *testing.T) {
	spec := testSpec(t)
	req := spec.Required()
	opt := spec.Optional()
	if spec.Len() != 8 || len(req) != 6 || len(opt) != 2 {
		t.Fatalf("声明分区不对：total=%d required=%d optional=%d", spec.Len(), len(req), len(opt))
	}
	// 必填集合里必须包含事故区块“推荐位”。
	var hasRecommend bool
	for _, d := range req {
		if d.Name == "recommend" && d.Label == "推荐位" {
			hasRecommend = true
		}
	}
	if !hasRecommend {
		t.Fatalf("推荐位应在必填集合中：%+v", req)
	}
	if _, ok := spec.Get("aside"); !ok {
		t.Fatal("Get 应能取到选填插槽")
	}
}

func TestAuditClassifiesSupplyStates(t *testing.T) {
	spec := testSpec(t)

	// 全部有内容。
	rep := spec.Audit(fullSupply())
	if len(rep.Checks) != 8 || rep.HasRequiredMissing() || len(rep.Warnings) != 0 {
		t.Fatalf("齐全供给不应有缺省：checks=%d warnings=%d reqMissing=%v",
			len(rep.Checks), len(rep.Warnings), rep.HasRequiredMissing())
	}
	for _, c := range rep.Checks {
		if c.State != StateFilled {
			t.Fatalf("插槽 %s 应为已填充，实为 %s", c.Decl.Name, c.State)
		}
	}

	// 键不存在 = 未提供。
	missing := fullSupply()
	delete(missing, "recommend")
	rep = spec.Audit(missing)
	if len(rep.MissingRequired) != 1 || rep.MissingRequired[0].Name != "recommend" {
		t.Fatalf("推荐位未提供应记入必填缺失：%+v", rep.MissingRequired)
	}
	if rep.Checks[3].State != StateAbsent { // 声明顺序第 4 个是 recommend
		t.Fatalf("推荐位状态应为 StateAbsent，实为 %s", rep.Checks[3].State)
	}

	// 键在但空白 = 内容为空，与未提供区分。
	blank := fullSupply()
	blank["recommend"] = "   \n\t "
	rep = spec.Audit(blank)
	if rep.Checks[3].State != StateEmpty {
		t.Fatalf("空白内容应为 StateEmpty，实为 %s", rep.Checks[3].State)
	}
	if len(rep.MissingRequired) != 1 {
		t.Fatalf("必填插槽空白也应算未满足：%+v", rep.MissingRequired)
	}
}

func TestRequiredMissingErrorCarriesBlockNames(t *testing.T) {
	spec := testSpec(t)
	supply := fullSupply()
	delete(supply, "recommend")
	delete(supply, "header")
	rep := spec.Audit(supply)

	err := NewMissingRequiredError(rep.MissingRequired)
	if err == nil {
		t.Fatal("存在必填缺失时应构造错误")
	}
	if !errors.Is(err, model.ErrSlotMissing) {
		t.Fatalf("错误应可 errors.Is 到 model.ErrSlotMissing：%v", err)
	}
	msg := err.Error()
	for _, want := range []string{"推荐位", "recommend", "站点头部", "header"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("必填报错必须带区块名/插槽名 %q，实际文案：%s", want, msg)
		}
	}
	if NewMissingRequiredError(nil) != nil {
		t.Fatal("无缺失时应返回 nil 错误")
	}
}

func TestOptionalMissingWarnsWithBlockNameAndNoHardError(t *testing.T) {
	spec := testSpec(t)
	supply := fullSupply()
	delete(supply, "aside") // 选填：侧边栏榜单

	rep := spec.Audit(supply)
	if rep.HasRequiredMissing() {
		t.Fatalf("只缺选填不应有必填缺失：%+v", rep.MissingRequired)
	}
	if len(rep.MissingOptional) != 1 || rep.MissingOptional[0].Name != "aside" {
		t.Fatalf("应记入选填缺失：%+v", rep.MissingOptional)
	}
	if len(rep.Warnings) != 1 {
		t.Fatalf("应有 1 条缺省告警，实为 %d：%+v", len(rep.Warnings), rep.Warnings)
	}
	w := rep.Warnings[0]
	if w.Required || w.State != StateAbsent {
		t.Fatalf("告警分类不对：%+v", w)
	}
	for _, want := range []string{"侧边栏榜单", "aside", "选填"} {
		if !strings.Contains(w.Message, want) {
			t.Fatalf("选填告警必须带区块名并标明选填 %q：%s", want, w.Message)
		}
	}
}

func TestUndeclaredSupplyReported(t *testing.T) {
	spec := testSpec(t)
	supply := fullSupply()
	supply["mystery"] = "x"
	rep := spec.Audit(supply)
	if len(rep.Undeclared) != 1 || rep.Undeclared[0] != "mystery" {
		t.Fatalf("应报告未声明插槽：%v", rep.Undeclared)
	}
	var found bool
	for _, w := range rep.Warnings {
		if w.Slot == "mystery" && strings.Contains(w.Message, "mystery") {
			found = true
		}
	}
	if !found {
		t.Fatalf("未声明插槽应有带名告警：%+v", rep.Warnings)
	}
}

func TestBindLayoutReconcilesPlaceholders(t *testing.T) {
	spec := testSpec(t)
	// 与声明完全一致的布局占位（顺序任意、重复占位去重由 tmpl.SlotNames 负责）。
	names := []string{"header", "nav", "hero", "recommend", "feed", "footer", "aside", "banner"}
	if err := spec.BindLayout(names); err != nil {
		t.Fatalf("声明与占位一致不应报错：%v", err)
	}

	// 声明了推荐位，布局里却没有占位：模板里没写。
	err := spec.BindLayout([]string{"header", "nav", "hero", "feed", "footer", "aside", "banner"})
	if !errors.Is(err, model.ErrBadOption) || !strings.Contains(err.Error(), "推荐位") ||
		!strings.Contains(err.Error(), "recommend") {
		t.Fatalf("缺占位应报带区块名的契约错误：%v", err)
	}

	// 布局有占位但声明漏了。
	err = spec.BindLayout(append(names, "extra_block"))
	if err == nil || !strings.Contains(err.Error(), "extra_block") {
		t.Fatalf("未声明占位应报错并带占位名：%v", err)
	}
}

func TestStatsRequiredShareIsFortyPercent(t *testing.T) {
	// 复现题目复盘样本：7 个现场累计必填缺省 4 起、选填缺省 6 起（必填占约四成）。
	spec := testSpec(t)
	scenarios := []map[string]string{
		func() map[string]string { m := fullSupply(); delete(m, "recommend"); return m }(),
		func() map[string]string { m := fullSupply(); delete(m, "header"); return m }(),
		func() map[string]string { m := fullSupply(); delete(m, "banner"); delete(m, "aside"); return m }(),
		func() map[string]string {
			m := fullSupply()
			delete(m, "aside")
			m["recommend"] = "   "
			return m
		}(),
		func() map[string]string { m := fullSupply(); delete(m, "banner"); return m }(),
		func() map[string]string {
			m := fullSupply()
			delete(m, "feed")
			delete(m, "aside")
			delete(m, "banner")
			return m
		}(),
		fullSupply(),
	}
	reports := make([]Report, 0, len(scenarios))
	for _, s := range scenarios {
		reports = append(reports, spec.Audit(s))
	}
	st := AggregateStats(reports...)
	if st.ReqUnsatisfied != 4 || st.OptUnsatisfied != 6 {
		t.Fatalf("缺省计数应为 必填4/选填6，实为 必填%d/选填%d", st.ReqUnsatisfied, st.OptUnsatisfied)
	}
	if st.Absent != 9 || st.Empty != 1 {
		t.Fatalf("状态计数应为 未提供9/空白1，实为 未提供%d/空白%d", st.Absent, st.Empty)
	}
	if got := st.RequiredMissingShare(); got != 0.4 {
		t.Fatalf("必填缺省占比应为 0.4，实为 %.4f", got)
	}
	empty := Stats{}
	if empty.RequiredMissingShare() != 0 {
		t.Fatal("无缺省时占比应为 0")
	}
}
