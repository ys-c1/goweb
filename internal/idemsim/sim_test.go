package idemsim

import (
	"math"
	"testing"

	"goweb/internal/idempotency"
)

// testCfg 是测试用小流量配置；定量的 10 万级核对由 cmd/idemsim 跑并落盘。
func testCfg() Config {
	c := DefaultConfig()
	c.N = 2000
	c.Seed = 4242
	c.ProbePairs = 20
	return c
}

func naturalKey(m idempotency.Materials) string {
	return idempotency.EncodeKey(
		idempotency.Part{Name: idempotency.PartUser, Value: m.UserID},
		idempotency.Part{Name: idempotency.PartForm, Value: m.FormID},
		idempotency.Part{Name: idempotency.PartPayload, Value: m.PayloadFP},
	)
}

func TestScenarioCalibratesBaselineTo15Percent(t *testing.T) {
	cfg := testCfg()
	sc := BuildScenario(cfg)
	if len(sc.Requests) != cfg.N+sc.DupTotal {
		t.Fatalf("请求数应为 N+D=%d，实得 %d", cfg.N+sc.DupTotal, len(sc.Requests))
	}
	row := runNone(sc)
	if math.Abs(row.DupShare-0.15) > 0.002 {
		t.Fatalf("无防护基线重复占比应校准到 15%% 附近，实得 %.4f", row.DupShare*100)
	}
	if row.DuplicateRows != sc.DupTotal {
		t.Fatalf("none 策略重复行应等于 D=%d，实得 %d", sc.DupTotal, row.DuplicateRows)
	}
}

func TestScenarioDeterministic(t *testing.T) {
	cfg := testCfg()
	a := BuildScenario(cfg)
	b := BuildScenario(cfg)
	if len(a.Requests) != len(b.Requests) {
		t.Fatal("同种子请求数应一致")
	}
	for i := range a.Requests {
		if a.Requests[i].TS != b.Requests[i].TS || a.Requests[i].Token != b.Requests[i].Token {
			t.Fatalf("同种子场景第 %d 个请求不确定", i)
		}
	}
}

func TestFullKeyEliminatesDuplicatesOnTwoSources(t *testing.T) {
	// 主场景只含题目点名的双击 + 重试（令牌在两类来源中都稳定）。
	cfg := testCfg()
	cfg.ShareRerender = 0
	cfg.ShareRetrySame = 0.40
	sc := BuildScenario(cfg)
	row := runKeyPolicy(sc, "full", "H(U,F,T)", idempotency.FullKey, true, "")
	if row.DuplicateRows != 0 {
		t.Fatalf("完整键下重复订单行应为 0，实得 %d（回放 %d）", row.DuplicateRows, row.Replays)
	}
	if row.CreatedOrders != cfg.N {
		t.Fatalf("应恰好建成 N=%d 张主订单，实得 %d", cfg.N, row.CreatedOrders)
	}
	if row.Replays != sc.DupTotal {
		t.Fatalf("全部 %d 个重复请求都应回放，实得回放 %d", sc.DupTotal, row.Replays)
	}
}

func TestTimestampOnlyLeavesBaseline(t *testing.T) {
	sc := BuildScenario(testCfg())
	row := runKeyPolicy(sc, "ts", "H(TS)", idempotency.TimestampOnlyKey, true, "")
	if row.DuplicateRows != sc.DupTotal {
		t.Fatalf("时间戳键无法去重：重复行应为 %d，实得 %d", sc.DupTotal, row.DuplicateRows)
	}
	if math.Abs(row.DupShare-0.15) > 0.002 {
		t.Fatalf("时间戳键重复占比应回到 15%%，实得 %.2f%%", row.DupShare*100)
	}
}

func TestFrontendButtonReducesButDoesNotEliminate(t *testing.T) {
	sc := BuildScenario(testCfg())
	row := runButton(sc, 0.90, "button90")
	if row.BlockedByFrontend == 0 || row.BlockedByFrontend >= sc.SourceCounts[SourceDoubleClick] {
		t.Fatalf("禁按钮应拦截一部分双击：blocked=%d dc=%d", row.BlockedByFrontend, sc.SourceCounts[SourceDoubleClick])
	}
	if row.DupShare >= 0.15 {
		t.Fatalf("前端禁用应把重复占比降到基线以下，实得 %.2f%%", row.DupShare*100)
	}
	if row.DuplicateRows == 0 {
		t.Fatal("仅前端禁用对重试/漏网双击仍会产生重复订单，不应为 0")
	}
	// 即使按钮 100% 拦住双击，重试来源仍穿透。
	ceiling := runButton(sc, 1.0, "button100")
	if ceiling.DuplicateRows == 0 {
		t.Fatal("理想禁按钮也挡不住重试来源")
	}
}

func TestNaturalKeyFalseBlocksLegitRepeats(t *testing.T) {
	cfg := testCfg()
	cfg.LegitRepeat = 0.05
	sc := BuildScenario(cfg)
	if sc.LegitRepeats == 0 {
		t.Fatal("测试配置应产生同内容复购 cohort")
	}
	row := runKeyPolicy(sc, "ufp", "H(U,F,P)", naturalKey, true, "")
	if row.DuplicateRows != 0 {
		t.Fatalf("内容自然键应消掉事故重复，实得重复行 %d", row.DuplicateRows)
	}
	if row.FalseBlocks != sc.LegitRepeats {
		t.Fatalf("同内容复购应被自然键误抑制 %d 起，实得 %d", sc.LegitRepeats, row.FalseBlocks)
	}
}

func TestScopeAndDriftProbes(t *testing.T) {
	p := RunProbes(50)
	if p.ScopeUserLeaks["full_UFT"] != 0 {
		t.Fatalf("完整键不应跨用户串单，实得 %d", p.ScopeUserLeaks["full_UFT"])
	}
	if p.ScopeUserLeaks["no_user_FT"] != p.ScopeUserPairs {
		t.Fatalf("缺 user 的键应在全部 %d 对跨用户复用中串单，实得 %d", p.ScopeUserPairs, p.ScopeUserLeaks["no_user_FT"])
	}
	if p.ScopeFormLeaks["full_UFT"] != 0 {
		t.Fatalf("完整键不应跨表单误命中，实得 %d", p.ScopeFormLeaks["full_UFT"])
	}
	if p.ScopeFormLeaks["no_form_UT"] != p.ScopeFormPairs {
		t.Fatalf("缺 form 的键应在全部 %d 对跨表单复用中误命中，实得 %d", p.ScopeFormPairs, p.ScopeFormLeaks["no_form_UT"])
	}
	if p.DriftMismatchBlocked != p.DriftSequences {
		t.Fatalf("载荷漂移应全部 409 拦截：%d/%d", p.DriftMismatchBlocked, p.DriftSequences)
	}
	if p.DriftNaiveWrong != p.DriftSequences {
		t.Fatalf("关闭载荷校验应全部静默回放旧单：%d/%d", p.DriftNaiveWrong, p.DriftSequences)
	}
}

func TestRunAllRowsConsistent(t *testing.T) {
	sens := SensitivityConfig()
	sens.N = 2000
	sens.Seed = 4243
	m := RunAllWith(testCfg(), sens, 20)
	if len(m.Main) < 10 {
		t.Fatalf("主表策略行数不足：%d", len(m.Main))
	}
	by := map[string]PolicyRow{}
	for _, r := range m.Main {
		by[r.Policy] = r
	}
	if by["none"].DupShare < 0.148 || by["none"].DupShare > 0.152 {
		t.Fatalf("基线行异常：%.4f", by["none"].DupShare)
	}
	full := by["key_full_UFT"]
	if full.DuplicateRows != 0 {
		t.Fatalf("完整键主场景（无双击换令牌）重复应为 0：%+v", full)
	}
	ts := by["key_timestamp_only"]
	if ts.DupShare < 0.148 {
		t.Fatalf("时间戳键应回到基线：%.4f", ts.DupShare)
	}
	// 敏感性场景含换令牌重试，单令牌键应残留少量重复，双层方案归零。
	sensBy := map[string]PolicyRow{}
	for _, r := range m.Sensitivity {
		sensBy[r.Policy] = r
	}
	if sensBy["key_full_UFT"].DuplicateRows == 0 {
		t.Fatal("含换令牌刷新重提的压力场景下，单令牌键应残留重复行")
	}
	if sensBy["key_layered"].DuplicateRows != 0 {
		t.Fatalf("双层兜底应把压力场景重复压到 0，实得 %d", sensBy["key_layered"].DuplicateRows)
	}
	md := RenderMarkdown(m)
	for _, name := range []string{"key_full_UFT", "frontend_button_90", "key_timestamp_only", "定向探针"} {
		if !contains(md, name) {
			t.Fatalf("Markdown 缺少 %s", name)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
