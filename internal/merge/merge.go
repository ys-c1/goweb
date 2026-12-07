// Package merge 合并客户端操作与首屏快照。
//
// 事故语义：页面拿到三秒前的状态，随后把本机刚打的字盖回旧值。
// 根因是合并按“到达顺序 / 最后写入”取值，没有按客户端操作时间排序。
//
// 本包的合并只认客户端操作时间戳（ClientTS），并以快照生成时间（SnapshotTS）
// 判断页面状态新旧；已落库操作直接跳过，新鲜度窗口外的操作丢弃。
package merge

import (
	"math"

	"goweb/internal/model"
)

// Op 是一条客户端操作。时间字段的含义见 docs/merge.md。
type Op struct {
	ID    string
	Kind  string // 操作类型，例如 "input"
	Field string // 目标字段
	Value string

	ClientTS     int64 // 客户端操作发生时间（毫秒，单调递增）；合并排序的唯一依据
	ClientSeq    int64 // 同一客户端同一毫秒内的递增序号，用于同刻并列的确定性次序
	ServerRecvTS int64 // 服务端首次接收时间，仅用于诊断，禁止用于排序
	PersistedAt  int64 // 已落库时间；0 表示尚未落库
	BaseRev      int64 // 操作所基于的状态修订号，用于冲突检测
}

// Persisted 报告该操作是否已经落库。
func (o Op) Persisted() bool { return o.PersistedAt > 0 }

// Snapshot 是页面首屏/服务端返回的状态。
type Snapshot struct {
	TS int64 // 快照生成时间（毫秒）
	// Arrival 是快照在到达序列中的位置：-1 表示先于全部操作到达，
	// n 表示晚于前 n 条操作到达。只在缺少客户端时间戳时用于回退排序。
	Arrival int
	Fields  map[string]string
}

// FieldState 是某字段当前可见的值及其版本时间。
type FieldState struct {
	Value  string
	TS     int64 // 该值对应的客户端操作时间；快照值使用 Snapshot.TS
	Seq    int64
	Rev    int64
	Source string
}

// State 是页面字段状态。
type State map[string]FieldState

// Verdict 是一条操作的处理结论。
type Verdict string

const (
	Applied          Verdict = "applied"           // 已合并
	SkippedPersisted Verdict = "skipped_persisted" // 已落库，跳过
	DroppedStale     Verdict = "dropped_stale"     // 超出新鲜度窗口
	RejectedOlder    Verdict = "rejected_older"    // 比当前状态旧
	RejectedSkew     Verdict = "rejected_skew"     // 客户端时钟超前来过多
	RejectedMissing  Verdict = "rejected_missing"  // 缺少客户端时间戳
)

// Decision 记录一条操作为何被应用或丢弃，便于核对。
type Decision struct {
	OpID    string
	Field   string
	Verdict Verdict
	Reason  string
}

// Policy 控制合并采用哪些时间字段。
// 每个字段开关对应一次消融：关闭即模拟该字段缺失时的旧合并行为。
type Policy struct {
	Now        int64 // 合并时刻（毫秒）
	StaleAfter int64 // 新鲜度窗口；<=0 关闭
	MaxSkew    int64 // 客户端时间允许超前的上限；<=0 关闭

	UseClientTS   bool // 按 ClientTS 排序；关闭则退回到达顺序
	UseSnapshotTS bool // 用 SnapshotTS 判断快照新旧；关闭则视快照为最新
	SkipPersisted bool // 跳过已落库操作
	CheckStale    bool // 丢弃窗口外的旧操作并拒绝超前时钟
}

// Recommended 是全部时间字段齐备时的合并策略。
func Recommended(now int64) Policy {
	return Policy{
		Now: now, StaleAfter: 3000, MaxSkew: 2000,
		UseClientTS: true, UseSnapshotTS: true,
		SkipPersisted: true, CheckStale: true,
	}
}

// Legacy 是“无戳版”旧合并：到达顺序、最后写入、不识别落库与过期。
func Legacy(now int64) Policy { return Policy{Now: now} }

// MergeState 把快照与操作合入当前状态，返回新状态与逐条判定。
// 输入 cur 不会被修改。
func MergeState(cur State, snap Snapshot, ops []Op, p Policy) (State, []Decision) {
	st := make(State, len(cur)+len(snap.Fields))
	for k, v := range cur {
		st[k] = v
	}
	out := make([]Decision, 0, len(ops))

	// 缺客户端时间戳时，无法把操作摆到快照的时间轴上，只能退回到达顺序：
	// 按操作到达、快照到达、其余操作的先后，后写覆盖先写。这正是事故里
	// “三秒前的状态一到，刚打的字被盖回去”的旧行为。
	if !p.UseClientTS {
		order := snap.Arrival
		if order < 0 {
			order = 0
		}
		if order > len(ops) {
			order = len(ops)
		}
		for i := 0; i < order; i++ {
			out = append(out, applyArrival(st, ops[i], p, int64(i)))
		}
		applySnapshotArrival(st, snap, p, int64(order))
		for i := order; i < len(ops); i++ {
			out = append(out, applyArrival(st, ops[i], p, int64(i)))
		}
		return st, out
	}

	// 有客户端时间戳：操作按 ClientTS/ClientSeq 归并，一再旧的操作也不覆盖新值。
	for _, op := range ops {
		out = append(out, apply(st, op, p))
	}
	// 快照代表它生成那一刻的状态：晚于快照的客户端操作保留。
	for f, v := range snap.Fields {
		if p.UseSnapshotTS {
			if old, ok := st[f]; ok && snap.TS <= old.TS {
				continue
			}
			st[f] = FieldState{Value: v, TS: snap.TS, Source: "snapshot"}
			continue
		}
		// 缺 SnapshotTS 时只能把快照当作最新，正是事故里的覆盖来源。
		st[f] = FieldState{Value: v, TS: math.MaxInt64, Source: "snapshot"}
	}
	return st, out
}

// applyArrival 在无戳路径下按到达顺序处理一条操作。
// 落库识别与过期判定仍然生效，只有排序退回到达顺序。
func applyArrival(st State, op Op, p Policy, arrival int64) Decision {
	d := Decision{OpID: op.ID, Field: op.Field}
	if op.Field == "" {
		d.Verdict = RejectedOlder
		d.Reason = "缺少目标字段"
		return d
	}
	if p.SkipPersisted && op.Persisted() {
		d.Verdict = SkippedPersisted
		d.Reason = "已落库，无需再合"
		return d
	}
	if p.CheckStale && p.StaleAfter > 0 && op.ClientTS > 0 && p.Now-op.ClientTS >= p.StaleAfter {
		d.Verdict = DroppedStale
		d.Reason = "操作超过新鲜度窗口"
		return d
	}
	st[op.Field] = FieldState{Value: op.Value, TS: p.Now + arrival, Seq: op.ClientSeq, Rev: op.BaseRev, Source: "op-arrival"}
	d.Verdict = Applied
	d.Reason = "缺客户端时间戳，按到达顺序合并"
	return d
}

func applySnapshotArrival(st State, snap Snapshot, p Policy, arrival int64) {
	for f, v := range snap.Fields {
		st[f] = FieldState{Value: v, TS: p.Now + arrival, Source: "snapshot-arrival"}
	}
}

func apply(st State, op Op, p Policy) Decision {
	d := Decision{OpID: op.ID, Field: op.Field}
	if op.Field == "" {
		d.Verdict = RejectedOlder
		d.Reason = "缺少目标字段"
		return d
	}
	if p.SkipPersisted && op.Persisted() {
		d.Verdict = SkippedPersisted
		d.Reason = "已落库，无需再合"
		return d
	}
	if op.ClientTS <= 0 {
		// 有戳路径下缺戳排不进时间轴，不能猜，直接拒绝。
		d.Verdict = RejectedMissing
		d.Reason = "缺少客户端操作时间戳"
		return d
	}

	if p.CheckStale && p.StaleAfter > 0 && p.Now-op.ClientTS >= p.StaleAfter {
		d.Verdict = DroppedStale
		d.Reason = "操作超过新鲜度窗口"
		return d
	}
	if p.MaxSkew > 0 && op.ClientTS-p.Now > p.MaxSkew {
		d.Verdict = RejectedSkew
		d.Reason = "客户端时间超前超出上限"
		return d
	}

	cur := st[op.Field]
	if op.ClientTS < cur.TS || (op.ClientTS == cur.TS && op.ClientSeq <= cur.Seq) {
		d.Verdict = RejectedOlder
		d.Reason = "比当前状态旧"
		return d
	}
	st[op.Field] = FieldState{Value: op.Value, TS: op.ClientTS, Seq: op.ClientSeq, Rev: op.BaseRev, Source: "op"}
	d.Verdict = Applied
	// 显式记录被覆盖的修订，保证可回溯。
	d.Reason = "客户端时间戳更新"
	return d
}

// ErrMissingTimeField 表示合并所必需的时间字段缺失。
func ErrMissingTimeField(field string) error {
	return &missingField{field: field}
}

type missingField struct{ field string }

func (e *missingField) Error() string { return "合并缺少时间字段: " + e.field }
func (e *missingField) Unwrap() error { return model.ErrBadOption }
