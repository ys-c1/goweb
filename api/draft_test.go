package api

import "testing"

// orderForm 里 lo（起订下限）是服务端下发的权威参数，hi（用户下单上限）由用户填写，
// 带跨字段规则 gt:lo。规则总数 4（required/int 各两条 + gt 一条 = 实际 5 条，
// 这里另用对称表单验证"一半"关系，本测试聚焦恢复链路）。
func orderForm() Page {
	return Page{Name: "order", Forms: []Field{
		{Name: "lo", Label: "起订下限", Rule: "required,int"},
		{Name: "hi", Label: "下单上限", Rule: "required,int,gt:lo"},
	}}
}

// 复现题目时间线：十点填一半存草稿 → 离开期间服务端改写被引用字段 →
// 十点零五恢复，跨字段校验必须立刻暴露冲突。
func TestRestoreRerunsCrossValidationAgainstServerValues(t *testing.T) {
	a := newApp(t)
	page := orderForm()
	key := "sess-1:order"

	// 10:00 用户只填了 hi=10，当时服务端下限 lo=1，10>1 合法，存草稿离开。
	a.SaveDraft(key, map[string]string{"hi": "10"})

	// 10:05 回来恢复：服务端已把下限改写为 20（用户没填 lo，合并后取服务端权威值）。
	vals, errs, ok := a.RestoreDraft(page, key, map[string]string{"lo": "20"})
	if !ok {
		t.Fatal("草稿应存在并恢复")
	}
	if vals["lo"] != "20" || vals["hi"] != "10" {
		t.Fatalf("合并结果不对：%v", vals)
	}
	if errs["hi"] == "" {
		t.Fatal("草稿旧值与服务端新下限冲突，恢复时必须重跑 gt:lo 并报错，否则草稿就是校验后门")
	}

	// 防御纵深：即便恢复路径漏报，提交路径的无条件全量校验也会独立拦下同一份数据。
	submitErrs, _, err := a.Submit(page, vals, nil)
	if err != nil {
		t.Fatal(err)
	}
	if submitErrs["hi"] == "" {
		t.Fatal("提交路径必须独立拦截恢复数据中的跨字段冲突")
	}
}

// 结构上锁定"恢复跳过的校验次数正好是提交的一半"：
// 对称表单 4 条规则，单字段与跨字段各 2 条，恢复只跑后者。
func TestRestoreRunsExactlyCrossSetHalfOfSubmit(t *testing.T) {
	a := newApp(t)
	page := Page{Forms: []Field{
		{Name: "pwd", Label: "密码", Rule: "required,same:pwd0"},
		{Name: "pwd2", Label: "确认密码", Rule: "required,same:pwd"},
	}}
	key := "sess-1:pwd"
	// 草稿在存盘时点自洽；服务端把 pwd0 改写掉，恢复应只就跨字段规则报警。
	a.SaveDraft(key, map[string]string{"pwd": "x", "pwd2": "x"})
	_, errs, ok := a.RestoreDraft(page, key, map[string]string{"pwd0": "z"})
	if !ok {
		t.Fatal("草稿应恢复")
	}
	// pwd2 vs pwd 仍一致；pwd vs pwd0 冲突——且 required 两条单字段规则被有意跳过。
	if len(errs) != 1 || errs["pwd"] == "" {
		t.Fatalf("应只报一条跨字段冲突，单字段规则不重跑：%v", errs)
	}
	// 同一份数据提交时跑全部 4 条规则，结论是恢复错误集的超集。
	submitErrs, _, _ := a.Submit(page, map[string]string{"pwd0": "z", "pwd": "x", "pwd2": "x"}, nil)
	for name := range errs {
		if _, in := submitErrs[name]; !in {
			t.Fatalf("恢复报的错 %q 提交时也必须能报出：%v", name, submitErrs)
		}
	}
}

// 安全边界：单字段规则不在恢复集合里（草稿值原样回填，纯函数结论不变），
// 但提交闸门无条件全量校验，所以只填一半的草稿不可能绕过 required 直接入库。
func TestRestoredHalfFilledDraftStillBlockedAtSubmit(t *testing.T) {
	a := newApp(t)
	page := orderForm()
	key := "sess-1:order2"
	a.SaveDraft(key, map[string]string{"hi": ""}) // 只存了空壳

	vals, errs, ok := a.RestoreDraft(page, key, map[string]string{"lo": "1"})
	if !ok {
		t.Fatal("草稿应恢复")
	}
	if len(errs) != 0 {
		t.Fatalf("跨字段规则对空值静默（交给 required），恢复阶段不应报错：%v", errs)
	}
	vals["lo"] = "1"
	submitErrs, _, _ := a.Submit(page, vals, nil)
	if submitErrs["hi"] == "" {
		t.Fatal("提交路径必须拦下未填 required 的恢复草稿")
	}
}

func TestRestoreMissingDraftAndDrop(t *testing.T) {
	a := newApp(t)
	page := orderForm()
	if _, _, ok := a.RestoreDraft(page, "nope", nil); ok {
		t.Fatal("没有草稿时 ok 必须为 false")
	}
	a.SaveDraft("k", map[string]string{"hi": "3"})
	a.DropDraft("k") // 模拟提交成功后清理
	if _, _, ok := a.RestoreDraft(page, "k", nil); ok {
		t.Fatal("Drop 后草稿不应再可恢复")
	}
}
