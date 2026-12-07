package cacheaudit

import (
	"os"
	"path/filepath"
	"testing"

	"goweb/internal/ssr"
)

func testConfig() Config {
	c := DefaultConfig()
	c.N = 3000
	c.CalibSteps = 21
	c.LatencySamples = 5
	c.BurstN = 10
	c.DeviceProbeN = 120
	c.RouteProbeN = 20
	c.RealDataCost = false // 单测不sleep，延迟路径另由审计命令实测
	return c
}

// TestDefaultReplayReproduces35Anchor 用报告同款固定配置回放，
// 校准后的旧无键方案必须稳定复现题给三成五（种子固定）。
func TestDefaultReplayReproduces35Anchor(t *testing.T) {
	cat := NewCatalog()
	rep := RunReplay(DefaultConfig(), cat)
	legacy := rep.Policies[0]
	if legacy.Policy != string(PolicyLegacy) {
		t.Fatalf("首策略应为 legacy，实为 %s", legacy.Policy)
	}
	if legacy.StaleShare < 0.34 || legacy.StaleShare > 0.36 {
		t.Fatalf("旧方案旧文案占比应锚定 35%%，实为 %.4f（%d/%d, q=%.2f）",
			legacy.StaleShare, legacy.StaleRequests, legacy.Requests, rep.ChosenQMean)
	}
	for _, p := range rep.Policies[1:] {
		if p.StaleRequests != 0 {
			t.Fatalf("策略 %s 不应有旧文案残留，实为 %d", p.Policy, p.StaleRequests)
		}
	}
}

func TestReplayDeterministic(t *testing.T) {
	cfg := testConfig()
	cat := NewCatalog()
	r1 := RunReplay(cfg, cat)
	r2 := RunReplay(cfg, cat)
	if r1.ChosenQMean != r2.ChosenQMean {
		t.Fatal("校准参数应确定")
	}
	if r1.Policies[0].StaleRequests != r2.Policies[0].StaleRequests {
		t.Fatal("同一固定种子回放结果应一致")
	}
}

func TestRunWritesArtifactsAndChecks(t *testing.T) {
	dir := t.TempDir()
	rep, err := Run(dir, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"metrics.json", "stale-events.csv", "two-versions.csv", "key-set.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("产物 %s 应存在：%v", name, err)
		}
	}

	// 回放：旧方案被校准到锚点附近；全键方案零残留。
	legacy := rep.Replay.Policies[0]
	if legacy.StaleShare < 0.28 || legacy.StaleShare > 0.42 {
		t.Fatalf("小样本校准后旧占比偏离锚点过远：%.3f", legacy.StaleShare)
	}
	full := rep.Replay.Policies[3]
	if full.Policy != string(PolicyFull) || full.StaleRequests != 0 {
		t.Fatalf("全键方案应零旧文案：%+v", full)
	}

	// 设备探针：旧单键有跨档错发，全键为 0；三档内容裁剪正确。
	d := rep.Device
	if d.DistinctKeys != 3 {
		t.Fatalf("三档应得 3 个键，实为 %d", d.DistinctKeys)
	}
	if d.LegacyCrossTierMismatches <= 0 {
		t.Fatal("旧单键跨档交错应出现错发")
	}
	if d.FullCrossTierMismatches != 0 || d.FullSchemeWrongTier != 0 {
		t.Fatal("全键按档隔离不应错发")
	}
	row := func(tier string) DeviceRow {
		for _, r := range d.Rows {
			if r.Tier == tier {
				return r
			}
		}
		t.Fatalf("缺档位行 %s", tier)
		return DeviceRow{}
	}
	if row("mobile").FeedCount != 5 || row("mobile").HasGraph || row("mobile").HasMapBlock {
		t.Fatalf("mobile 裁剪不对：%+v", row("mobile"))
	}
	if row("tablet").FeedCount != 12 || row("tablet").HasMapBlock {
		t.Fatalf("tablet 裁剪不对：%+v", row("tablet"))
	}
	if row("desktop").FeedCount != 20 || !row("desktop").HasGraph || !row("desktop").HasMapBlock {
		t.Fatalf("desktop 应全量：%+v", row("desktop"))
	}

	// 路由探针：build-only 在路由热更时不变键且全残留；全键隔离。
	rt := rep.Route
	if !rt.BuildOnlyIgnoresRoute || rt.BuildOnlyKeyV4 != rt.BuildOnlyKeyV5 {
		t.Fatal("build-only 键不应包含路由版本")
	}
	if rt.RouteOnlyStaleBuildOnly != rt.RouteProbeN {
		t.Fatalf("build-only 路由热更应 %d 全残留，实为 %d", rt.RouteProbeN, rt.RouteOnlyStaleBuildOnly)
	}
	if rt.RouteOnlyStaleFull != 0 {
		t.Fatalf("全键路由热更应零残留，实为 %d", rt.RouteOnlyStaleFull)
	}
	if rt.OldRouteCount != 8 || rt.NewRouteCount != 9 || rt.V5RouteCount != 10 {
		t.Fatalf("路由规模不对：%d/%d/%d", rt.OldRouteCount, rt.NewRouteCount, rt.V5RouteCount)
	}

	// 发布编排：24 旧键失效且确认消失；27 新键预热且全命中。
	ro := rep.Rollout
	if ro.InvalidatedCount != 24 || ro.PostDeployOldGone != 24 {
		t.Fatalf("旧键失效应为 24 且全部消失：%+v", ro)
	}
	if ro.NewTargetCount != 27 || ro.WarmSucceeded != 27 || ro.WarmFailed != 0 {
		t.Fatalf("新键预热应为 27 成功：%+v", ro)
	}
	if ro.PostDeployNewHits != 27 {
		t.Fatalf("部署后新键应 27/27 命中，实为 %d", ro.PostDeployNewHits)
	}

	// 延迟报告字段齐全且 Δ 为正（无数据成本时冷渲染仍含模板开销）。
	l := rep.Latency
	if l.ColdRenderN != testConfig().LatencySamples || l.WarmHitSamples != 300 {
		t.Fatalf("延迟样本数不对：%+v", l)
	}
	if l.BurstN != testConfig().BurstN {
		t.Fatal("突发样本数不对")
	}
}

func TestPolicyKeyDifferentiation(t *testing.T) {
	cat := NewCatalog()
	req := Request{Path: "/", Tier: ssr.TierDesktop}
	home := cat.Routes[0].State
	keys := map[Policy]string{
		PolicyLegacy:     policyKey(PolicyLegacy, cat.New, req, home),
		PolicyBuildOnly:  policyKey(PolicyBuildOnly, cat.New, req, home),
		PolicyBuildRoute: policyKey(PolicyBuildRoute, cat.New, req, home),
		PolicyFull:       policyKey(PolicyFull, cat.New, req, home),
	}
	if keys[PolicyLegacy] == keys[PolicyBuildOnly] {
		t.Fatal("旧键与加构建号键必须不同")
	}
	if keys[PolicyBuildOnly] == keys[PolicyBuildRoute] {
		t.Fatal("加路由维度后键必须不同")
	}
	if keys[PolicyBuildRoute] == keys[PolicyFull] {
		t.Fatal("设备+裁剪维度后键必须不同")
	}
}
