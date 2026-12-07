package merge

import "testing"

func TestClientTSBeatsArrivalOrder(t *testing.T) {
	// 三秒前的快照晚于新输入到达：无戳旧合并会把新输入盖回。
	snap := Snapshot{TS: 100, Arrival: 1, Fields: map[string]string{"msg": "旧值"}}
	typed := Op{ID: "o1", Kind: "input", Field: "msg", Value: "新打的字",
		ClientTS: 3000, ServerRecvTS: 1000}

	// 旧合并：按到达顺序，快照最后写入。
	legacyState, _ := MergeState(nil, snap, []Op{typed}, Legacy(4000))
	if legacyState["msg"].Value != "旧值" {
		t.Fatalf("旧合并应发生回退，实为 %q", legacyState["msg"].Value)
	}

	// 推荐合并：客户端操作时间更新，快照不得覆盖。
	state, _ := MergeState(nil, snap, []Op{typed}, Recommended(4000))
	if state["msg"].Value != "新打的字" {
		t.Fatalf("合并应保留新输入，实为 %q", state["msg"].Value)
	}
}

func TestPersistedOpsSkipped(t *testing.T) {
	state, ds := MergeState(nil, Snapshot{TS: 100}, []Op{
		{ID: "p1", Kind: "input", Field: "msg", Value: "已落库", ClientTS: 2000, PersistedAt: 2500},
		{ID: "p2", Kind: "input", Field: "msg", Value: "未落库", ClientTS: 3000, PersistedAt: 0},
	}, Recommended(4000))
	if ds[0].Verdict != SkippedPersisted {
		t.Fatalf("已落库操作应跳过，实为 %s", ds[0].Verdict)
	}
	if state["msg"].Value != "未落库" {
		t.Fatalf("未落库操作应合并，实为 %q", state["msg"].Value)
	}
}

func TestStaleOpsDropped(t *testing.T) {
	state, ds := MergeState(nil, Snapshot{TS: 0}, []Op{
		{ID: "s1", Kind: "input", Field: "msg", Value: "三秒前的输入", ClientTS: 1000},
		{ID: "s2", Kind: "input", Field: "msg", Value: "当前输入", ClientTS: 3900},
	}, Recommended(4000))
	if ds[0].Verdict != DroppedStale {
		t.Fatalf("过期操作应丢弃，实为 %s", ds[0].Verdict)
	}
	if state["msg"].Value != "当前输入" {
		t.Fatalf("应保留当前输入，实为 %q", state["msg"].Value)
	}
}

func TestOlderOpRejected(t *testing.T) {
	_, ds := MergeState(State{"msg": {Value: "现在", TS: 3000, Seq: 1}}, Snapshot{TS: 100},
		[]Op{{ID: "a", Field: "msg", Value: "更早", ClientTS: 2000, ClientSeq: 5}}, Recommended(4000))
	if ds[0].Verdict != RejectedOlder {
		t.Fatalf("更旧的操作应拒绝，实为 %s", ds[0].Verdict)
	}
}

func TestSkewRejected(t *testing.T) {
	_, ds := MergeState(nil, Snapshot{}, []Op{
		{ID: "x", Field: "msg", Value: "未来", ClientTS: 9000},
	}, Recommended(4000))
	if ds[0].Verdict != RejectedSkew {
		t.Fatalf("超前时钟应拒绝，实为 %s", ds[0].Verdict)
	}
}

func TestMissingClientTSRejectedWithStamp(t *testing.T) {
	// 有戳路径下，缺 ClientTS 的操作排不进时间轴，必须明确拒绝而不是猜。
	_, ds := MergeState(nil, Snapshot{TS: 2000, Fields: map[string]string{"msg": "旧值"}},
		[]Op{{ID: "m", Field: "msg", Value: "新字", ClientSeq: 2, ClientTS: 0}},
		Recommended(4000))
	if ds[0].Verdict != RejectedMissing {
		t.Fatalf("缺戳操作应被拒绝，实为 %s", ds[0].Verdict)
	}
	// 旧策略没有时间轴，只能按到达顺序应用。
	state, _ := MergeState(nil, Snapshot{TS: 2000, Fields: map[string]string{"msg": "旧值"}},
		[]Op{{ID: "m", Field: "msg", Value: "新字", ClientSeq: 2}}, Legacy(4000))
	if state["msg"].Value != "新字" {
		t.Fatalf("旧策略应按到达顺序应用，实为 %q", state["msg"].Value)
	}
}
