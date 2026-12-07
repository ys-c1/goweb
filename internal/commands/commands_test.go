// Package commands 的测试：对照实验的硬性条件必须成立。
package commands

import (
	"fmt"
	"strings"
	"testing"

	"goweb/internal/catalog"
	"goweb/internal/state"
	"goweb/internal/tier"
)

func run(t *testing.T) []Result {
	t.Helper()
	rs, err := Run(catalog.Seed(3000), state.ProductRegistry(), state.DefaultCost())
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 4 {
		t.Fatalf("应覆盖 4 档，实为 %d", len(rs))
	}
	return rs
}

func TestBaselineMatchesReportedSymptom(t *testing.T) {
	rs := run(t)
	// 用户给的症状是"状态有两兆，首屏多等一秒二"。
	full := rs[0].Full.Raw
	if full < 2<<20 || full > 3<<20 {
		t.Fatalf("全量原始体积应在 2MB 量级，实为 %d", full)
	}
	if rs[0].FullCost < 1_200_000_000 {
		t.Fatalf("全量首屏应显著超过 1.2s，实为 %.0fms", float64(rs[0].FullCost)/1e6)
	}
}

func TestTrimmedIsOrdersFaster(t *testing.T) {
	rs := run(t)
	for _, r := range rs {
		if r.TrimCost >= r.FullCost/3 {
			t.Fatalf("%s 裁剪首屏未达到 3 倍提速：full=%d trim=%d", r.Profile, r.FullCost, r.TrimCost)
		}
	}
}

func TestVolumeMonotonicAcrossProfiles(t *testing.T) {
	rs := run(t)
	seen := map[tier.Profile]int{}
	for _, r := range rs {
		seen[r.Profile] = r.Plan.InlineBytes
	}
	check := func(a, b tier.Profile) {
		if seen[a] <= seen[b] {
			t.Fatalf("%s(%d) 应大于 %s(%d)", a, seen[a], b, seen[b])
		}
	}
	check(tier.Profile{Platform: tier.Web, Device: tier.Large}, tier.Profile{Platform: tier.Web, Device: tier.Small})
	check(tier.Profile{Platform: tier.Web, Device: tier.Large}, tier.Profile{Platform: tier.Mini, Device: tier.Large})
	check(tier.Profile{Platform: tier.Mini, Device: tier.Large}, tier.Profile{Platform: tier.Mini, Device: tier.Small})
}

func TestCompressionIsRequiredForLargeProfiles(t *testing.T) {
	rs := run(t)
	need := 0
	for _, r := range rs {
		if CompressionNeeded(r) {
			need++
		}
	}
	if need == 0 {
		t.Fatal("至少大档裁剪后不压缩仍应超预算，才能证明必须压缩")
	}
}

func ExampleWriteVolume() {
	rs, _ := Run(catalog.Seed(3000), state.ProductRegistry(), state.DefaultCost())
	var b strings.Builder
	WriteVolume(&b, rs[:1])
	fmt.Print(b.String())
}
