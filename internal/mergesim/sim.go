// Package mergesim 是“客户端操作合并字段”的确定性消融核对器。
//
// 它不另写一套合并逻辑：每条会话都交给真实的 merge.MergeState 处理，
// 只在输入里逐个抹掉某个时间字段，再数最终结果与“用户当前输入”不一致的条数。
//
// 口径：
//   - 锚点来自线上事故：无客户端时间戳的合并，状态回退占比 25.00%（1000/4000）。
//   - 语料按固定比例构造，同一份会话重放给所有策略，消融只改一个变量。
package mergesim

import (
	"goweb/internal/merge"
	"goweb/internal/routecache"
	"goweb/internal/ssr"
)

// Class 是会话类型。
type Class string

const (
	// ClassRace：快照三秒前生成、值冲突，用户刚打的字更新。
	ClassRace Class = "race"
	// ClassOutOfOrder：同一字段两条编辑乱序到达，较旧的一条后到。
	ClassOutOfOrder Class = "out_of_order"
	// ClassPersisted：旧操作已经落库后又被客户端重放，与当前输入冲突。
	ClassPersisted Class = "persisted"
	// ClassStale：超过新鲜度窗口的排队操作，与页面快照冲突。
	ClassStale Class = "stale"
	// ClassTie：同一客户端同一毫秒内的两次编辑，需要次序字段打破并列。
	ClassTie Class = "same_ms"
	// ClassQuiet：无冲突，所有策略都不应回退。
	ClassQuiet Class = "quiet"
)

// Session 是一次页面会话。
type Session struct {
	ID       string
	Class    Class
	Route    string
	Snapshot merge.Snapshot
	Ops      []merge.Op // 按到达顺序
	Expect   string     // 用户当前应有的可见值
}

// Config 是仿真参数。
type Config struct {
	N      int   // 会话总数，须为 4000 的倍数
	Now    int64 // 合并时刻（毫秒）
	Seed   int64 // 保留给扩展，语料本身是确定性的
	Routes []string
}

// DefaultConfig 返回默认参数：4000 条会话，25.00% 回退锚点。
func DefaultConfig() Config {
	return Config{N: 4000, Now: 10000, Seed: 20261208,
		Routes: []string{"/home", "/orders", "/settings", "/profile"}}
}

// Corpus 构造确定性语料：
//
//	race        10.0% (400)
//	out_of_order 10.0% (400)
//	stale        5.0% (200)
//	persisted    5.0% (200)
//	same_ms      5.0% (200)
//	quiet       65.0% (2600)
//
// 缺 ClientTS 时（no_client_ts）回退 = race + out_of_order + stale
// = 1000/4000 = 25.00%，即事故里“无戳版”的回退占比。
func Corpus(cfg Config) []Session {
	n := cfg.N
	if n <= 0 {
		return nil
	}
	scale := float64(n) / 4000.0
	races := int(400 * scale)
	ooo := int(400 * scale)
	persisted := int(200 * scale)
	stale := int(200 * scale)
	ties := int(200 * scale)
	quiet := n - races - ooo - persisted - stale - ties
	if quiet < 0 {
		quiet = 0
	}

	var out []Session
	add := func(class Class, count int) {
		offset := len(out)
		for i := 0; i < count; i++ {
			out = append(out, build(class, offset+i, cfg))
		}
	}
	add(ClassRace, races)
	add(ClassOutOfOrder, ooo)
	add(ClassStale, stale)
	add(ClassPersisted, persisted)
	add(ClassTie, ties)
	add(ClassQuiet, quiet)
	return out
}

func build(class Class, i int, cfg Config) Session {
	route := cfg.Routes[i%len(cfg.Routes)]
	s := Session{ID: classID(class, i), Class: class, Route: route}
	switch class {
	case ClassRace:
		// 快照后到（到达序 1）：无戳合并里它最后写入，盖掉新输入。
		s.Snapshot = merge.Snapshot{TS: cfg.Now - 3000, Arrival: 1, Fields: map[string]string{"msg": "三秒前的旧值"}}
		s.Ops = []merge.Op{{ID: s.ID + "-edit", Kind: "input", Field: "msg",
			Value: "刚打的字", ClientTS: cfg.Now - 200}}
		s.Expect = "刚打的字"
	case ClassOutOfOrder:
		s.Snapshot = merge.Snapshot{TS: cfg.Now - 3000, Arrival: 0, Fields: map[string]string{"msg": "旧"}}
		// 较旧编辑后到：按到达顺序合并会被旧值盖回。
		s.Ops = []merge.Op{
			{ID: s.ID + "-new", Kind: "input", Field: "msg", Value: "现在", ClientTS: cfg.Now - 100},
			{ID: s.ID + "-old", Kind: "input", Field: "msg", Value: "更早的字", ClientTS: cfg.Now - 1500},
		}
		s.Expect = "现在"
	case ClassPersisted:
		s.Snapshot = merge.Snapshot{TS: cfg.Now - 3000, Arrival: 0, Fields: map[string]string{"msg": "旧"}}
		// 另一标签页已落库的操作，离线队列重连后补发；补发时客户端时钟已刷新，
		// ClientTS 反而比当前输入更晚，只有“已落库”标记能挡住它。
		s.Ops = []merge.Op{
			{ID: s.ID + "-new", Kind: "input", Field: "msg", Value: "现在", ClientTS: cfg.Now - 100},
			{ID: s.ID + "-persisted", Kind: "input", Field: "msg", Value: "已落库的旧值",
				ClientTS: cfg.Now - 50, PersistedAt: cfg.Now - 1900},
		}
		s.Expect = "现在"
	case ClassStale:
		s.Snapshot = merge.Snapshot{TS: cfg.Now - 10000, Arrival: 0, Fields: map[string]string{"msg": "服务器当前值"}}
		// 超过新鲜度窗口的排队操作，晚于快照但已过期。
		s.Ops = []merge.Op{{ID: s.ID + "-stale", Kind: "input", Field: "msg",
			Value: "过期草稿", ClientTS: cfg.Now - 4000}}
		s.Expect = "服务器当前值"
	case ClassTie:
		// 同一毫秒内的两次输入：ClientTS 相同，全靠 ClientSeq 决定先后。
		// 到达顺序与操作顺序一致；缺 ClientSeq 时后一条被判“并列不更新”，
		// 页面停在先打的字上。
		s.Snapshot = merge.Snapshot{TS: cfg.Now - 3000, Arrival: 0, Fields: map[string]string{"msg": "旧"}}
		s.Ops = []merge.Op{
			{ID: s.ID + "-first", Kind: "input", Field: "msg", Value: "先打的字",
				ClientTS: cfg.Now - 200, ClientSeq: 1},
			{ID: s.ID + "-second", Kind: "input", Field: "msg", Value: "后打的字",
				ClientTS: cfg.Now - 200, ClientSeq: 2},
		}
		s.Expect = "后打的字"
	default:
		s.Snapshot = merge.Snapshot{TS: cfg.Now - 3000, Arrival: 0, Fields: map[string]string{"msg": "一致"}}
		s.Ops = []merge.Op{{ID: s.ID + "-edit", Kind: "input", Field: "msg",
			Value: "一致", ClientTS: cfg.Now - 200}}
		s.Expect = "一致"
	}
	return s
}

func classID(c Class, i int) string {
	return string(c) + "-" + itoa(i)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}

// Variant 是一种合并策略配置。
type Variant struct {
	Name     string
	Policy   merge.Policy
	DropData func(*merge.Op)       // 抹掉输入里的字段，模拟该字段缺失
	Fallback func(*merge.Snapshot) // 快照时间字段缺失时的等价回退
}

// Variants 返回对照的策略集合。
func Variants(cfg Config) []Variant {
	full := merge.Recommended(cfg.Now)
	return []Variant{
		{Name: "full", Policy: full},
		{Name: "no_client_ts", Policy: withClientTS(full, false), DropData: func(o *merge.Op) { o.ClientTS = 0 }},
		{Name: "no_client_seq", Policy: full, DropData: func(o *merge.Op) { o.ClientSeq = 0 }},
		{Name: "no_snapshot_ts", Policy: withSnapshotTS(full, false),
			Fallback: func(s *merge.Snapshot) {
				s.TS = 0
				if s.Arrival < 0 {
					s.Arrival = len(s.Fields) // 视为最后到达
				}
			}},
		{Name: "no_persisted_at", Policy: withSkipPersisted(full, false), DropData: func(o *merge.Op) { o.PersistedAt = 0 }},
		{Name: "no_staleness", Policy: withStale(full, false)},
		{Name: "legacy_no_ts", Policy: merge.Legacy(cfg.Now)},
	}
}

// VariantResult 是一个策略的结果。
type VariantResult struct {
	Name            string
	Sessions        int
	Rollbacks       int
	Applied         int
	Skipped         int
	Dropped         int
	Rejected        int
	Remerged        int // 已落库却仍被重复合并的操作条数
	RollbackByClass map[Class]int
}

func withClientTS(p merge.Policy, v bool) merge.Policy      { p.UseClientTS = v; return p }
func withSnapshotTS(p merge.Policy, v bool) merge.Policy    { p.UseSnapshotTS = v; return p }
func withSkipPersisted(p merge.Policy, v bool) merge.Policy { p.SkipPersisted = v; return p }
func withStale(p merge.Policy, v bool) merge.Policy {
	p.CheckStale = v
	if !v {
		p.StaleAfter = 0
	}
	return p
}

// Run 重放语料并统计每个策略的回退条数。
func Run(cfg Config) []VariantResult {
	corpus := Corpus(cfg)
	vs := Variants(cfg)
	out := make([]VariantResult, 0, len(vs))
	for _, v := range vs {
		r := VariantResult{Name: v.Name, Sessions: len(corpus), RollbackByClass: map[Class]int{}}
		for _, s := range corpus {
			ops := make([]merge.Op, len(s.Ops))
			for i, op := range s.Ops {
				ops[i] = op
				if v.DropData != nil {
					v.DropData(&ops[i])
				}
			}
			snap := s.Snapshot
			if v.Fallback != nil {
				v.Fallback(&snap)
			}
			state, ds := merge.MergeState(nil, snap, ops, v.Policy)
			remerged := rebuildsPersisted(s.Ops, ds)
			r.Remerged += remerged
			for _, d := range ds {
				switch d.Verdict {
				case merge.Applied:
					r.Applied++
				case merge.SkippedPersisted:
					r.Skipped++
				case merge.DroppedStale:
					r.Dropped++
				case merge.RejectedOlder, merge.RejectedSkew, merge.RejectedMissing:
					r.Rejected++
				}
			}
			if got := state["msg"].Value; got != s.Expect {
				r.Rollbacks++
				r.RollbackByClass[s.Class]++
			}
		}
		out = append(out, r)
	}
	return out
}

// rebuildsPersisted 统计“本来已落库、却被当成新操作重新合并”的条数。
// 判定对齐到输入顺序：ds[i] 对应 s.Ops[i]。
func rebuildsPersisted(orig []merge.Op, ds []merge.Decision) int {
	n := 0
	for i, d := range ds {
		if i >= len(orig) {
			break
		}
		if orig[i].Persisted() && d.Verdict == merge.Applied {
			n++
		}
	}
	return n
}

// RouteResult 是首屏缓存路由隔离的核对结果。
type RouteResult struct {
	Routes       []string
	Lookups      int
	WrongRoute   int
	WithoutRoute int
}

// RunRoutes 对每条路由各做一次首屏缓存回读：
// 带路由前缀的键应各自命中；缺少路由前缀的键会被同路径同状态的其他路由串用。
func RunRoutes(routes []string, perRoute int) RouteResult {
	res := RouteResult{Routes: routes}
	now := int64(0)
	withRoute := routecache.New(0)
	global := ssr.CacheKey("/p", ssr.Snapshot{"x": "1"})
	globalEntries := map[string]routecache.Entry{}

	for i, r := range routes {
		st := ssr.Snapshot{"hero": r}
		withRoute.Put(r, "/p", st, now)
		_ = i
		// 旧实现：键里不带路由，四条路由共用同一个键。
		globalEntries[global] = routecache.Entry{Route: r, Path: "/p", Key: global, State: st, CreatedMS: now}
	}

	for i, r := range routes {
		want := r
		_ = want
		for k := 0; k < perRoute; k++ {
			res.Lookups++
			st := ssr.Snapshot{"hero": r}
			if e, ok := withRoute.Get(r, "/p", st, now); !ok || e.State["hero"] != r {
				res.WrongRoute++
			}
			// 旧实现回读：永远命中最后写入的那条路由。
			if e, ok := globalEntries[global]; !ok || e.State["hero"] != r {
				res.WithoutRoute++
			}
		}
		_ = i
	}
	return res
}
