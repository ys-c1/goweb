package boot

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	data := map[string]any{
		"ui": map[string]any{"cta": map[string]any{"variant": "blue"}},
		"n":  3,
	}
	env := NewEnvelope(data)
	raw, err := Encode(env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"v":1`) || !strings.Contains(string(raw), Schema) {
		t.Fatalf("信封必须带版本号与 schema：%s", raw)
	}
	dec, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := GetPath(dec.Data, "ui.cta.variant"); v != "blue" {
		t.Fatalf("往返后状态不对：%v", v)
	}
	if dec.V != Version {
		t.Fatalf("版本应为 %d，实为 %d", Version, dec.V)
	}

	// 编码必须 HTML 安全：不得出现可闭合 script 的字面量。
	tag, err := ScriptTag(env)
	if err != nil {
		t.Fatal(err)
	}
	inner, err := ExtractTag(tag)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(inner)), "</script") {
		t.Fatalf("内联 JSON 含 script 闭合序列：%s", inner)
	}
	again, err := Decode(inner)
	if err != nil {
		t.Fatalf("从标签提取的 JSON 无法解码：%v", err)
	}
	if again.V != Version {
		t.Fatal("标签往返版本丢失")
	}
}

func TestDecodeVersionGate(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want error
	}{
		{"损坏 JSON", `{not json`, ErrBadPayload},
		{"缺版本号", `{"schema":"x","data":{}}`, ErrBadPayload},
		{"未知新版本", `{"v":99,"schema":"goweb.boot/v2","data":{}}`, ErrUnsupportedVersion},
		{"缺 data", `{"v":1,"schema":"goweb.boot/v1"}`, ErrBadPayload},
		{"data 是数组", `{"v":1,"data":[]}`, ErrBadPayload},
		{"同版本错 schema", `{"v":1,"schema":"wrong","data":{}}`, ErrBadPayload},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Decode([]byte(c.raw))
			if !errors.Is(err, c.want) {
				t.Fatalf("期望错误包装 %v，实为 %v", c.want, err)
			}
		})
	}
}

func TestInjectAndExtractInPage(t *testing.T) {
	page := "<html><head><title>注册</title></head><body><button id=\"cta\" class=\"btn btn--blue\">x</button></body></html>"
	env := NewEnvelope(map[string]any{"ui": map[string]any{"cta": map[string]any{"variant": "blue"}}})
	tag, err := ScriptTag(env)
	if err != nil {
		t.Fatal(err)
	}
	html := InjectBeforeBody(page, tag, RuntimeScriptTag())
	if !strings.Contains(html, `id="__BOOT_STATE__"`) {
		t.Fatal("页面应包含内联状态标签")
	}
	if !strings.Contains(html, `src="`+RuntimePath+`"`) {
		t.Fatal("页面应包含运行时引用")
	}
	if strings.LastIndex(html, TagID) > strings.Index(html, "<button") {
		// 标签在按钮之后（body 末尾注入），不影响首屏已渲染 DOM。
	}
	raw, err := ExtractTag(html)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := GetPath(dec.Data, "ui.cta.variant"); v != "blue" {
		t.Fatalf("注入后提取状态错误：%v", v)
	}

	// 无 </body> 的片段布局也能追加。
	flat := "<div>no body close</div>"
	html2 := InjectBeforeBody(flat, tag)
	if _, err := ExtractTag(html2); err != nil {
		t.Fatalf("无 body 闭合时应追加并可提取：%v", err)
	}
}

func TestCTAClassProjectionSingleSource(t *testing.T) {
	if got := CTAClass("gray"); got != "btn btn--gray" {
		t.Fatalf("gray 投影错误：%s", got)
	}
	if got := CTAClass("blue"); got != "btn btn--blue" {
		t.Fatalf("blue 投影错误：%s", got)
	}
	if got := CTAClass("weird"); got != "btn btn--gray" {
		t.Fatalf("未知变体应安全回退灰色：%s", got)
	}
	m := CTABindMap()
	if m["gray"] != "btn--gray" || m["blue"] != "btn--blue" {
		t.Fatalf("绑定映射与投影不一致：%v", m)
	}
}

func TestCriticalSubsetExcludesOutsideKeys(t *testing.T) {
	full := CanonicalServerState()
	ship := CriticalSubset(full)
	for _, k := range OutsideKeys() {
		// 集合外的顶层分组键不应以原值出现在信封里；
		// 注意 flags.raw 是嵌套路径，检查其叶子路径取不到即可。
		if _, ok := GetPath(ship, k); ok {
			t.Fatalf("集合外状态 %s 不应进入首屏信封", k)
		}
	}
	for _, k := range CriticalKeys() {
		if _, ok := GetPath(ship, k); !ok {
			t.Fatalf("必下发键 %s 必须在信封子集中", k)
		}
	}
}

func TestDiffCountsAndClassification(t *testing.T) {
	s := map[string]any{"a": 1, "ui": map[string]any{"cta": map[string]any{"variant": "gray"}}}
	c := map[string]any{"a": 1, "ui": map[string]any{"cta": map[string]any{"variant": "blue"}}, "x": 2}
	diffs := Diff(s, c)
	if len(diffs) != 2 {
		t.Fatalf("应有 2 个叶子差异（cta 与新增 x），实为 %+v", diffs)
	}
	var cta *KeyDiff
	for i := range diffs {
		if diffs[i].Key == "ui.cta.variant" {
			cta = &diffs[i]
		}
	}
	if cta == nil || !cta.Critical {
		t.Fatalf("ui.cta.variant 应被标记为关键差异：%+v", diffs)
	}
	if cta.Server != "gray" || cta.Client != "blue" {
		t.Fatalf("差异值错误：%+v", cta)
	}
	crit, outside := SplitCritical(diffs)
	if len(crit) != 1 || len(outside) != 1 || outside[0].Key != "x" {
		t.Fatalf("分组错误：crit=%+v outside=%+v", crit, outside)
	}
}

func TestPlanHydrationContract(t *testing.T) {
	server := CriticalSubset(CanonicalServerState())
	good, _ := Encode(NewEnvelope(server))

	// 合法内联：不重取，零关键差异。
	p := PlanHydration(good, func() ([]byte, error) {
		t.Fatal("合法内联不应触发重取")
		return nil, nil
	}, server)
	if p.Source != SourceInline || p.RefetchCalls != 0 || p.RemainingCriticalDiffs != 0 {
		t.Fatalf("合法内联处置错误：%+v", p)
	}

	// 损坏内联 + 一次成功重取。
	calls := 0
	p = PlanHydration([]byte("bad"), func() ([]byte, error) {
		calls++
		return good, nil
	}, server)
	if p.Source != SourceRefetch || calls != 1 || p.RefetchCalls != 1 || p.RemainingCriticalDiffs != 0 {
		t.Fatalf("降级重取处置错误：%+v calls=%d", p, calls)
	}

	// 内联与重取都坏：保留 SSR DOM，只调一次。
	calls = 0
	p = PlanHydration([]byte("bad"), func() ([]byte, error) {
		calls++
		return []byte("also bad"), nil
	}, server)
	if p.Source != SourceSSRDOM || calls != 1 || p.RefetchCalls != 1 {
		t.Fatalf("重取仍坏应保留 SSR DOM 且不循环：%+v", p)
	}

	// 没有重取器：直接保留 SSR DOM。
	p = PlanHydration([]byte("bad"), nil, server)
	if p.Source != SourceSSRDOM || p.RefetchCalls != 0 {
		t.Fatalf("无重取器处置错误：%+v", p)
	}
}

func TestAuditHeadlineMatchesRecordedInspection(t *testing.T) {
	r := RunAudit(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if r.PooledRecords != 100 {
		t.Fatalf("样本数应为 100，实为 %d", r.PooledRecords)
	}
	if r.PooledFlickerEvents != 40 {
		t.Fatalf("两版合计闪烁应复现现场结论 40 次，实为 %d", r.PooledFlickerEvents)
	}
	if r.PooledFlickerRate != 0.4 {
		t.Fatalf("闪烁占比应为 40%%，实为 %v", r.PooledFlickerRate)
	}
	if len(r.Arms) != 2 {
		t.Fatalf("应有两版汇总，实为 %d", len(r.Arms))
	}
	byTopo := map[string]ArmReport{}
	for _, a := range r.Arms {
		byTopo[a.Topology] = a
	}
	if byTopo[string(TopoSameOrigin)].FlickerEvents != 0 {
		t.Fatal("同源版不应出现关键差异/闪烁")
	}
	cross := byTopo[string(TopoCrossOrigin)]
	if cross.FlickerEvents != 40 || cross.Records != 50 {
		t.Fatalf("跨源版应为 50 样本 40 闪烁：%+v", cross)
	}

	// 修复后：集合内零差异、零闪烁；集合外差异仍被如实计数。
	if r.AfterFix.CriticalDiffs != 0 || r.AfterFix.FlickerEvents != 0 {
		t.Fatalf("修复后关键差异/闪烁必须归零：%+v", r.AfterFix)
	}
	if r.AfterFix.OutsideDiffs == 0 {
		t.Fatal("集合外差异应被核对并计数，不应为 0")
	}
	if len(r.AfterFix.FallbackCases) != 4 {
		t.Fatalf("应有 4 个降级用例，实为 %d", len(r.AfterFix.FallbackCases))
	}
	for _, c := range r.AfterFix.FallbackCases {
		if c.RefetchCalls > 1 {
			t.Fatalf("%s 重取次数超过一次：%d", c.Name, c.RefetchCalls)
		}
		if c.Outcome == string(SourceRefetch) && c.RemainingCriticalDiffs != 0 {
			t.Fatalf("%s 重取恢复后仍有关键差异", c.Name)
		}
	}

	// 逐键计数中必须能查到事故键 40 次，且集合外键次数为正。
	counts := map[string]KeyCount{}
	for _, k := range r.KeyCounts {
		counts[k.Key] = k
	}
	cta := counts["ui.cta.variant"]
	if cta.Total != 40 || cta.CrossOrigin != 40 || cta.SameOrigin != 0 {
		t.Fatalf("事故键计数不对：%+v", cta)
	}
	flagRaw := counts["flags.raw.ctaBlueExperiment"]
	if flagRaw.Total != 40 || flagRaw.Critical {
		t.Fatalf("原始标志键应在集合外且差异 40 次：%+v", flagRaw)
	}
	for _, key := range []string{"analytics.sessionId", "bff.orders.count", "cart.count"} {
		k := counts[key]
		if k.Total <= 0 || k.Critical {
			t.Fatalf("集合外键 %s 应有正差异计数且非关键：%+v", key, k)
		}
	}

	// Markdown 报告必须包含关键结论与表格。
	md := RenderMarkdown(r)
	for _, want := range []string{"必须随首屏下发的状态集合", "集合外状态的水合差异次数", "40/100 = 40%", "ui.cta.variant", "api/boot-state"} {
		if !strings.Contains(md, want) {
			t.Fatalf("Markdown 报告缺少内容 %q", want)
		}
	}
}
