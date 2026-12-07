package rendersim

import "testing"

// 标定剖面参数（与 cmd/warmupbench/scenario.go 同口径）。
func calibrated(c int, seed int64) Config {
	return Config{
		Seed: seed, Workers: 5, ServiceMean: 0.20, ServiceCV: 0.30,
		OnlineRate: 9.0, Horizon: 60, OnlineDeadline: 1.0,
		WarmN: 300, Concurrency: c,
	}
}

// TestUnlimitedReproducesIncident19Percent 固定种子下，不限量事故版必须复现
// 事故实测的“正常请求超时占比一成九”（锚点 19%）。
func TestUnlimitedReproducesIncident19Percent(t *testing.T) {
	r := Run(calibrated(0, 20261208))
	if r.OnlineArrived != 554 {
		t.Fatalf("线上请求数应为 554，实为 %d", r.OnlineArrived)
	}
	if r.OnlineTimeout != 107 {
		t.Fatalf("超时数应标定为 107，实为 %d", r.OnlineTimeout)
	}
	if got := r.OnlineTimeoutRate; got < 0.18 || got > 0.21 {
		t.Fatalf("不限量超时率应落在 19%% 附近，实为 %.4f", got)
	}
	if r.MaxWarmActive != 300 {
		t.Fatalf("不限量 t=0 应 300 预热同时在途，峰值实为 %d", r.MaxWarmActive)
	}
	if r.WarmDone != 300 {
		t.Fatalf("预热页最终应全部完成，done=%d timeout=%d", r.WarmDone, r.WarmTimeout)
	}
}

// TestCapEndpointChecks 核对两端并发的约束：
// C=3 满足 30s 预热 SLA；C=2 不满足；C=12 线上零超时；C=16 破 1% SLO。
func TestCapEndpointChecks(t *testing.T) {
	c2 := Run(calibrated(2, 20261208))
	c3 := Run(calibrated(3, 20261208))
	c12 := Run(calibrated(12, 20261208))
	c16 := Run(calibrated(16, 20261208))

	if c3.WarmMakespan > 30 {
		t.Fatalf("C=3 预热 %.1fs 应 ≤30s", c3.WarmMakespan)
	}
	if c2.WarmMakespan <= 30 {
		t.Fatalf("C=2 预热 %.1fs 应超过 30s（下限端点的反证）", c2.WarmMakespan)
	}
	if c3.OnlineTimeout != 0 || c12.OnlineTimeout != 0 {
		t.Fatalf("C=3/C=12 线上应零超时：c3=%d c12=%d", c3.OnlineTimeout, c12.OnlineTimeout)
	}
	if c12.OnlineQueueP95All >= 1.0 {
		t.Fatalf("C=12 排队 P95 %.3f 应低于截止 1.0s", c12.OnlineQueueP95All)
	}
	if c16.OnlineTimeoutRate <= 0.01 {
		t.Fatalf("C=16 超时率 %.4f 应破 1%% SLO", c16.OnlineTimeoutRate)
	}
	// 并发上限模型：在途预热峰值不得超过 C。
	for _, tc := range []struct {
		c    int
		peak int
	}{{3, c3.MaxWarmActive}, {12, c12.MaxWarmActive}, {16, c16.MaxWarmActive}} {
		if tc.peak > tc.c {
			t.Fatalf("C=%d 但预热在途峰值=%d，上限失效", tc.c, tc.peak)
		}
	}
}

// TestMultiSeedBaselineStable 多种子下不限量超时率围绕 19% 波动，不出现塌缩。
func TestMultiSeedBaselineStable(t *testing.T) {
	seeds := []int64{1, 7, 42, 20261208, 99}
	var sum float64
	for _, sd := range seeds {
		r := Run(calibrated(0, sd))
		sum += r.OnlineTimeoutRate
		if r.OnlineTimeoutRate < 0.12 {
			t.Fatalf("种子 %d 不限量超时率 %.4f 异常偏低", sd, r.OnlineTimeoutRate)
		}
	}
	if mean := sum / float64(len(seeds)); mean < 0.15 || mean > 0.22 {
		t.Fatalf("多种子均值 %.4f 应在 19%% 附近", mean)
	}
}

// TestYieldRescuesSpike 突增场景下，让路把 C=6 的线上超时从破 SLO 拉回零。
func TestYieldRescuesSpike(t *testing.T) {
	bursts := []Burst{{Start: 6, End: 18, Rate: 10}}
	off := Run(Config{
		Seed: 20261208, Workers: 5, ServiceMean: 0.2, ServiceCV: 0.3,
		OnlineRate: 9, Horizon: 60, OnlineDeadline: 1.0,
		WarmN: 300, Concurrency: 6, Bursts: bursts,
	})
	on := Run(Config{
		Seed: 20261208, Workers: 5, ServiceMean: 0.2, ServiceCV: 0.3,
		OnlineRate: 9, Horizon: 60, OnlineDeadline: 1.0,
		WarmN: 300, Concurrency: 6, Bursts: bursts,
		Yield: &YieldConfig{Watermark: 8, Resume: 4},
	})
	if off.OnlineTimeoutRate <= 0.01 {
		t.Fatalf("不让路突增应破 1%% SLO，实为 %.4f（%d/%d）",
			off.OnlineTimeoutRate, off.OnlineTimeout, off.OnlineArrived)
	}
	if on.OnlineTimeout != 0 {
		t.Fatalf("让路后线上应零超时，实为 %d/%d", on.OnlineTimeout, on.OnlineArrived)
	}
	if on.YieldPauses == 0 {
		t.Fatal("让路策略应至少触发一次暂停")
	}
	if on.WarmMakespan > 30 {
		t.Fatalf("让路后预热 %.1fs 仍应在 30s SLA 内", on.WarmMakespan)
	}
}

// TestDeterministicSameSeed 同参数同种子两次运行指标完全一致。
func TestDeterministicSameSeed(t *testing.T) {
	a := Run(calibrated(8, 123))
	b := Run(calibrated(8, 123))
	if a.OnlineTimeout != b.OnlineTimeout || a.WarmMakespan != b.WarmMakespan ||
		a.OnlineQueueP95All != b.OnlineQueueP95All {
		t.Fatalf("同种子结果应可复现：%+v vs %+v", a, b)
	}
}

// TestNoOnlineTrafficWarmOnly 无线上流量时预热按 C 拉取且全部完成。
func TestNoOnlineTrafficWarmOnly(t *testing.T) {
	r := Run(Config{Seed: 1, Workers: 4, ServiceMean: 0.1, ServiceCV: 0,
		OnlineRate: 0, Horizon: 1, WarmN: 100, Concurrency: 4})
	if r.WarmDone != 100 || r.WarmTimeout != 0 {
		t.Fatalf("纯预热应 100 页全成功：done=%d timeout=%d", r.WarmDone, r.WarmTimeout)
	}
	if r.MaxWarmActive > 4 {
		t.Fatalf("预热在途峰值 %d 不应超过 C=4", r.MaxWarmActive)
	}
	// 固定耗时、W=4、s=0.1、C=4：理想耗时 100*0.1/4=2.5s。
	if r.WarmMakespan < 2.4 || r.WarmMakespan > 3.2 {
		t.Fatalf("纯预热耗时 %.2fs 偏离理论 2.5s 过多", r.WarmMakespan)
	}
}
