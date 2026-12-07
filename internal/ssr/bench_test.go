package ssr

import "testing"

var benchSpec = KeySpec{
	Build:  Build{Number: "20261208.1", RouteVersion: "route-v4"},
	Device: Device{Tier: TierDesktop},
	Path:   "/",
	Snapshot: Snapshot{
		"feed.items":  `["f01","f02","f03","f04","f05","f06","f07","f08","f09","f10","f11","f12","f13","f14","f15","f16","f17","f18","f19","f20"]`,
		"graph.nodes": `["n1","n2","n3","n4","n5","n6","n7","n8","n9","n10","n11","n12","n13","n14","n15","n16","n17","n18","n19","n20","n21","n22","n23","n24","n25","n26","n27","n28","n29","n30"]`,
	},
}

func BenchmarkKeyV2(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = Key(benchSpec)
	}
}

func BenchmarkLegacyCacheKey(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = CacheKey(benchSpec.Path, benchSpec.Snapshot)
	}
}

func BenchmarkCacheGetHit(b *testing.B) {
	c := NewCache()
	key := c.Set(benchSpec, "<html>cached</html>")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = c.Get(key)
	}
}

func BenchmarkCacheGetSpecHit(b *testing.B) {
	c := NewCache()
	c.Set(benchSpec, "<html>cached</html>")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = c.GetSpec(benchSpec)
	}
}

func BenchmarkProfileTrimMobile(b *testing.B) {
	p := ProfileFor(TierMobile)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = p.Trim(benchSpec.Snapshot)
	}
}
