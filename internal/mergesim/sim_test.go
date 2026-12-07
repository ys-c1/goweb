package mergesim

import "testing"

// find 按名字取一条策略结果。
func find(res []VariantResult, name string) VariantResult {
	for _, r := range res {
		if r.Name == name {
			return r
		}
	}
	panic("策略未找到: " + name)
}

// TestAnchor25Percent 锚定事故数字：缺客户端时间戳时回退 1000/4000 = 25.00%。
func TestAnchor25Percent(t *testing.T) {
	cfg := DefaultConfig()
	res := Run(cfg)
	r := find(res, "no_client_ts")
	if r.Rollbacks != 1000 || r.Sessions != 4000 {
		t.Fatalf("缺 ClientTS 应回退 1000/4000，实为 %d/%d", r.Rollbacks, r.Sessions)
	}
	for _, c := range []Class{ClassRace, ClassOutOfOrder, ClassStale} {
		if r.RollbackByClass[c] == 0 {
			t.Fatalf("缺 ClientTS 时 %s 应有回退", c)
		}
	}
	if r.RollbackByClass[ClassQuiet] != 0 {
		t.Fatal("无冲突会话不应回退")
	}
}

// TestFullPolicyNoRollback 字段齐备时不应有任何回退。
func TestFullPolicyNoRollback(t *testing.T) {
	if r := find(Run(DefaultConfig()), "full"); r.Rollbacks != 0 {
		t.Fatalf("全字段策略不应回退，实为 %d", r.Rollbacks)
	}
}

// TestEachFieldIsolates 每个字段缺失的回归都只落在它的对应会话类里。
func TestEachFieldIsolates(t *testing.T) {
	res := Run(DefaultConfig())
	cases := map[string]Class{
		"no_client_seq":   ClassTie,
		"no_persisted_at": ClassPersisted,
		"no_staleness":    ClassStale,
	}
	for name, class := range cases {
		r := find(res, name)
		if r.Rollbacks != 200 {
			t.Fatalf("%s 应回退 200 条，实为 %d", name, r.Rollbacks)
		}
		if r.RollbackByClass[class] != r.Rollbacks {
			t.Fatalf("%s 的回退应全部落在 %s，实为 %v", name, class, r.RollbackByClass)
		}
	}
}

// TestPersistedRebuildCounted 缺落库标记时，已落库操作会被重复合并。
func TestPersistedRebuildCounted(t *testing.T) {
	res := Run(DefaultConfig())
	if r := find(res, "full"); r.Remerged != 0 {
		t.Fatalf("全字段策略不应重复合并已落库操作，实为 %d", r.Remerged)
	}
	if r := find(res, "legacy_no_ts"); r.Remerged != 200 {
		t.Fatalf("旧策略应重复合并 200 条已落库操作，实为 %d", r.Remerged)
	}
}

// TestRouteIsolation 首屏缓存必须按路由分区：带路由前缀零串用，无前缀全串用。
func TestRouteIsolation(t *testing.T) {
	cfg := DefaultConfig()
	r := RunRoutes(cfg.Routes, 10)
	if r.WrongRoute != 0 {
		t.Fatalf("带路由前缀不应跨路由命中，实为 %d", r.WrongRoute)
	}
	if r.Lookups != 40 {
		t.Fatalf("回读次数应为 40，实为 %d", r.Lookups)
	}
	// 4 条路由共用同一无前缀键，只有最后写入的那条能命中；其余 3 条 × 10 次串用。
	if r.WithoutRoute != r.Lookups-10 {
		t.Fatalf("无路由前缀应串用 %d 次，实为 %d", r.Lookups-10, r.WithoutRoute)
	}
}

// TestCorpusDeterministic 同一参数下语料与结论可复现。
func TestCorpusDeterministic(t *testing.T) {
	a, b := Corpus(DefaultConfig()), Corpus(DefaultConfig())
	if len(a) != len(b) || len(a) != 4000 {
		t.Fatalf("语料长度不对: %d %d", len(a), len(b))
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Class != b[i].Class || a[i].Expect != b[i].Expect {
			t.Fatalf("第 %d 条语料不一致", i)
		}
	}
}
