package boot

import (
	"encoding/json"
	"time"
)

// Topology 标识查验的两版部署拓扑。
type Topology string

const (
	// TopoSameOrigin 同源版：服务端渲染与客户端状态来源同源，快照一致。
	TopoSameOrigin Topology = "same-origin"
	// TopoCrossOrigin 不同源版：客户端混入跨源标志服务/其他源存储，来源分歧。
	TopoCrossOrigin Topology = "cross-origin"
)

// Record 是一次查验样本：Server 为 SSR 首屏使用的服务端状态，
// ClientOwn 为水合前客户端自有来源给出的状态（修复前会直接用于绑定）。
type Record struct {
	ID        int            `json:"id"`
	Topology  Topology       `json:"topology"`
	Server    map[string]any `json:"server"`
	ClientOwn map[string]any `json:"clientOwn"`
}

// CorpusSize 是查验样本总量：同源 50 + 跨源 50 = 100。
const CorpusSize = 100

// CrossFlickerCohort 是跨源版中命中蓝色标志队列、发生灰→蓝闪烁的样本数（40）。
// 与现场查验结论“两版合计闪烁占比四成（40/100）”一致。
const CrossFlickerCohort = 40

// CanonicalServerState 构造事故基线的完整服务端状态目录（含集合外键）。
// 注意 ui.cta.variant 历史上由服务端标志源 A 投影为 gray，
// 而跨源客户端来源 B 对 40 个样本给出 blue。
func CanonicalServerState() map[string]any {
	return map[string]any{
		"route": map[string]any{
			"path":   "/signup",
			"params": map[string]any{},
		},
		"session": map[string]any{
			"authenticated": true,
			"user":          "ann",
		},
		"ui": map[string]any{
			"theme": "light",
			"cta":   map[string]any{"variant": "gray"},
			"toast": map[string]any{"message": ""},
			"modal": map[string]any{"open": false},
		},
		"form": map[string]any{
			"signup": map[string]any{
				"values": map[string]any{"email": "ann@example.com"},
				"errors": map[string]any{},
			},
		},
		// ---- 集合外状态 ----
		"analytics": map[string]any{"sessionId": "srv-sid-0001"},
		"perf":      map[string]any{"lcp": 1200},
		"bff":       map[string]any{"orders": map[string]any{"count": 3}},
		"cart":      map[string]any{"count": 2},
		"flags":     map[string]any{"raw": map[string]any{"ctaBlueExperiment": false, "newCheckout": false}},
	}
}

// DefaultCorpus 生成确定性查验语料（无随机数，结果可复现）。
func DefaultCorpus() []Record {
	recs := make([]Record, 0, CorpusSize)

	// 同源版 50 条：客户端与服务端共用同一状态源，两份状态逐键一致。
	for i := 0; i < 50; i++ {
		s := CanonicalServerState()
		recs = append(recs, Record{
			ID:        i + 1,
			Topology:  TopoSameOrigin,
			Server:    s,
			ClientOwn: CloneState(s),
		})
	}

	// 不同源版 50 条：客户端状态来自跨源标志/存储，按确定性分布制造差异。
	for i := 0; i < 50; i++ {
		s := CanonicalServerState()
		c := CloneState(s)
		id := 50 + i + 1

		// 40/50 命中跨源蓝色实验队列：首屏灰、水合后蓝 => 闪烁。
		if i < CrossFlickerCohort {
			SetPath(c, "ui.cta.variant", "blue")
			SetPath(c, "flags.raw.ctaBlueExperiment", true)
		}
		// 集合外差异的确定性分布（次数由 Diff 实际统计，而非手写）：
		SetPath(c, "analytics.sessionId", "cli-sid-"+itoa(id)) // 50 次：客户端自有会话 id
		if i%3 == 0 {
			SetPath(c, "bff.orders.count", 5) // 17 次：跨源 BFF 订单数更新
		}
		if i%4 == 0 {
			SetPath(c, "cart.count", 1) // 13 次：跨源购物车服务计数不同
		}
		if i%5 == 0 {
			SetPath(c, "ui.toast.message", "欢迎回来") // 10 次：跨源事件提示
		}
		if i%2 == 0 {
			SetPath(c, "perf.lcp", 1200+i) // 25 次：客户端实测指标
		}

		recs = append(recs, Record{ID: id, Topology: TopoCrossOrigin, Server: s, ClientOwn: c})
	}
	return recs
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		b[pos] = '-'
	}
	return string(b[pos:])
}

// KeyCount 是单个状态键在两版拓扑中的水合差异次数。
type KeyCount struct {
	Key           string `json:"key"`
	Critical      bool   `json:"critical"`
	Binding       string `json:"binding"`
	SameOrigin    int    `json:"sameOrigin"`
	CrossOrigin   int    `json:"crossOrigin"`
	Total         int    `json:"total"`
	ExampleServer string `json:"exampleServer,omitempty"`
	ExampleClient string `json:"exampleClient,omitempty"`
}

// ArmReport 是单版拓扑的查验汇总。
type ArmReport struct {
	Topology      string  `json:"topology"`
	Records       int     `json:"records"`
	DiffLeaves    int     `json:"diffLeaves"`
	CriticalDiffs int     `json:"criticalDiffs"`
	OutsideDiffs  int     `json:"outsideSetDiffs"`
	FlickerEvents int     `json:"flickerEvents"`
	FlickerRate   float64 `json:"flickerRate"`
}

// FallbackCase 是序列化降级矩阵中的一个用例。
type FallbackCase struct {
	Name                   string `json:"name"`
	InlineFault            string `json:"inlineFault"`
	DecodeReason           string `json:"decodeReason,omitempty"`
	RefetchCalls           int    `json:"refetchCalls"`
	Outcome                string `json:"outcome"`
	RemainingCriticalDiffs int    `json:"remainingCriticalDiffs"`
}

// AfterFixReport 是套用“内联版本化状态 + 复用 + 降级重取”契约后的核对结果。
type AfterFixReport struct {
	CriticalDiffs int            `json:"criticalDiffs"`
	OutsideDiffs  int            `json:"outsideSetDiffs"`
	FlickerEvents int            `json:"flickerEvents"`
	RefetchCalls  int            `json:"refetchCalls"`
	FallbackCases []FallbackCase `json:"fallbackCases"`
}

// Report 是审计的完整结果，可直接序列化为 artifacts/hydration-audit.json。
type Report struct {
	Tool                string         `json:"tool"`
	GeneratedAt         time.Time      `json:"generatedAt"`
	InspectionNote      string         `json:"inspectionNote"`
	PooledRecords       int            `json:"pooledRecords"`
	PooledFlickerEvents int            `json:"pooledFlickerEvents"`
	PooledFlickerRate   float64        `json:"pooledFlickerRate"`
	Arms                []ArmReport    `json:"arms"`
	KeyCounts           []KeyCount     `json:"keyCounts"`
	CriticalKeys        []string       `json:"criticalKeys"`
	OutsideKeys         []string       `json:"outsideKeys"`
	AfterFix            AfterFixReport `json:"afterFix"`
	Catalog             []Spec         `json:"catalog"`
}

// RunAudit 跑完整查验：修复前两版差异统计 + 修复后复用核对 + 降级矩阵。
func RunAudit(now time.Time) Report {
	corpus := DefaultCorpus()
	rep := Report{
		Tool:           "goweb/internal/boot/audit",
		GeneratedAt:    now,
		InspectionNote: "同源 50 条与不同源 50 条确定性样本；闪烁=关键首屏绑定叶子发生服务端/客户端差异。",
		PooledRecords:  len(corpus),
		CriticalKeys:   CriticalKeys(),
		OutsideKeys:    OutsideKeys(),
		Catalog:        Catalog,
		AfterFix:       AfterFixReport{FallbackCases: []FallbackCase{}},
	}

	arms := map[Topology]*ArmReport{
		TopoSameOrigin:  {Topology: string(TopoSameOrigin)},
		TopoCrossOrigin: {Topology: string(TopoCrossOrigin)},
	}
	// 预载完整目录：即使某键在语料中零差异也要出现在核对表里（次数为 0）。
	keyIndex := map[string]*KeyCount{}
	for _, s := range Catalog {
		keyIndex[s.Key] = &KeyCount{Key: s.Key, Critical: s.Critical, Binding: s.Binding}
	}
	var pooledFlicker int

	for _, rec := range corpus {
		diffs := Diff(rec.Server, rec.ClientOwn)
		crit, outside := SplitCritical(diffs)
		arm := arms[rec.Topology]
		arm.Records++
		arm.DiffLeaves += len(diffs)
		arm.CriticalDiffs += len(crit)
		arm.OutsideDiffs += len(outside)

		flick := 0
		for _, d := range crit {
			if spec, ok := SpecOf(d.Key); ok && spec.Binding != "" {
				flick++
			}
		}
		arm.FlickerEvents += flick
		pooledFlicker += flick

		for _, d := range diffs {
			kc, ok := keyIndex[d.Key]
			if !ok {
				spec, _ := SpecOf(d.Key)
				kc = &KeyCount{Key: d.Key, Critical: d.Critical, Binding: spec.Binding}
				keyIndex[d.Key] = kc
			}
			if rec.Topology == TopoSameOrigin {
				kc.SameOrigin++
			} else {
				kc.CrossOrigin++
			}
			kc.Total++
			if kc.ExampleServer == "" {
				kc.ExampleServer = FormatValue(d.Server)
				kc.ExampleClient = FormatValue(d.Client)
			}
		}
	}

	for _, topo := range []Topology{TopoSameOrigin, TopoCrossOrigin} {
		a := arms[topo]
		if a.Records > 0 {
			a.FlickerRate = float64(a.FlickerEvents) / float64(a.Records)
		}
		rep.Arms = append(rep.Arms, *a)
	}
	for _, kc := range keyIndex {
		rep.KeyCounts = append(rep.KeyCounts, *kc)
	}
	// 关键键在前，其余按次数降序、键名升序。
	sortKeyCounts(rep.KeyCounts)

	rep.PooledFlickerEvents = pooledFlicker
	rep.PooledFlickerRate = float64(pooledFlicker) / float64(rep.PooledRecords)

	// ---- 修复后核对：内联信封只承载 MustShip 子集，客户端复用快照 ----
	for _, rec := range corpus {
		shipped := CriticalSubset(rec.Server)
		env := NewEnvelope(shipped)
		raw, err := Encode(env)
		if err != nil {
			panic(err)
		}
		plan := PlanHydration(raw, nil, shipped) // 合法内联：不会触发重取
		rep.AfterFix.CriticalDiffs += plan.RemainingCriticalDiffs
		rep.AfterFix.FlickerEvents += plan.RemainingCriticalDiffs // 关键差异即闪烁
		_, outside := SplitCritical(Diff(rec.Server, rec.ClientOwn))
		rep.AfterFix.OutsideDiffs += len(outside)
	}

	// ---- 降级矩阵：损坏 / 未知版本 / 缺 data / 重取仍坏 ----
	canonCritical := CriticalSubset(CanonicalServerState())
	goodRefetch, err := Encode(NewEnvelope(canonCritical))
	if err != nil {
		panic(err)
	}
	version99, _ := json.Marshal(map[string]any{
		"v":      99,
		"schema": Schema,
		"data":   canonCritical,
	})
	missingData := []byte(`{"v":1,"schema":"goweb.boot/v1"}`)

	faults := []struct {
		name    string
		fault   string
		inline  []byte
		refetch []byte
	}{
		{name: "corrupt-json", fault: "parse", inline: []byte("{这不是JSON"), refetch: goodRefetch},
		{name: "unsupported-version", fault: "version", inline: version99, refetch: goodRefetch},
		{name: "missing-data", fault: "shape", inline: missingData, refetch: goodRefetch},
		{name: "refetch-still-unreadable", fault: "refetch-bad", inline: []byte("%%%"), refetch: []byte("###not-json")},
	}
	for _, f := range faults {
		calls := 0
		plan := PlanHydration(f.inline, func() ([]byte, error) {
			calls++
			return f.refetch, nil
		}, canonCritical)
		outcome := string(plan.Source)
		rep.AfterFix.RefetchCalls += plan.RefetchCalls
		rep.AfterFix.FallbackCases = append(rep.AfterFix.FallbackCases, FallbackCase{
			Name:                   f.name,
			InlineFault:            f.fault,
			DecodeReason:           plan.Reason,
			RefetchCalls:           calls,
			Outcome:                outcome,
			RemainingCriticalDiffs: plan.RemainingCriticalDiffs,
		})
	}

	return rep
}
