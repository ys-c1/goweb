// Package idemsim 是“重复订单 vs 幂等键字段”的受控蒙特卡洛核对器。
//
// 它不是另起炉灶的概率脚本：所有键都用 internal/idempotency.EncodeKey 构造，
// 所有去重判定都走真实的 idempotency.Store（Begin/Complete/回放/冲突），
// 订单计数走真实的 order.Repository / order.Service。
//
// 口径：
//   - 基线锚点来自线上观测：无任何防护时“重复订单占比”= 15%（一成五）。
//   - 仿真先固定主意图数 N，再由锚点反推重复请求总数
//     D = round(N * 0.15 / (1 - 0.15))，使 none 策略实测重复占比恰为 15.00%。
//   - 同一份场景流量重放给所有策略，保证消融只改“防护方式”这一个变量。
//   - 时间戳对每个请求唯一递增；双击/重试请求的区别仅在来源与到达时刻，
//     业务字段与下单令牌按来源语义决定是否稳定。
package idemsim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"goweb/internal/idempotency"
	"goweb/internal/order"
)

// Source 标识重复请求的来源。
type Source string

const (
	// SourceDoubleClick 同一张表单上的双击：同一渲染页、同一隐藏令牌。
	SourceDoubleClick Source = "double_click"
	// SourceRetrySame 同一 POST 的技术重试（网关/SDK/超时后同请求重发）：
	// 请求体逐字节相同，携带同一令牌。
	SourceRetrySame Source = "retry_same"
	// SourceRetryRerender 超时后用户刷新/后退重填再提交：表单重渲染，令牌换新；
	// 业务内容仍完全相同。属于“重试家族”的最坏子情形。
	SourceRetryRerender Source = "retry_rerender"
)

// Config 是仿真参数。
type Config struct {
	N              int           // 主下单意图数
	Seed           int64         // 固定种子，保证可复现
	DupShareTarget float64       // 基线重复订单占比锚点（0.15）
	ShareDC        float64       // 重复事件中双击占比
	ShareRetrySame float64       // 重复事件中同请求重试占比
	ShareRerender  float64       // 重复事件中刷新重提（换令牌）占比
	FEBlockDC      float64       // 前端禁按钮对双击第二击的拦截率
	LegitRepeat    float64       // 刻意用相同内容再次下单的意图占比（检验过宽键误杀）
	Users          int           // 用户池大小
	Forms          []string      // 表单池（权重见 formWeights）
	TTL            time.Duration // 幂等记录 TTL
	ProbePairs     int           // 隔离/内容探针对数
}

// DefaultConfig 返回主核对配置：N=100000，基线 15%。
// 主场景严格对应题目点名的两类来源——双击与重试，二者都复用同一下单令牌
// （HTTP 实现把令牌锚定在会话结账槽里，刷新表单也不变），
// 因此完整键在主场景应做到 0 重复。
// “重试中换令牌的刷新重提”这一最坏子情形放到 SensitivityConfig 扫掠。
func DefaultConfig() Config {
	return Config{
		N:              100000,
		Seed:           20261207,
		DupShareTarget: 0.15,
		ShareDC:        0.60,
		ShareRetrySame: 0.40,
		ShareRerender:  0.00,
		FEBlockDC:      0.90,
		LegitRepeat:    0.03,
		Users:          2000,
		Forms:          []string{order.FormID, "invoice.apply.v1", "coupon.redeem.v1"},
		TTL:            24 * time.Hour,
		ProbePairs:     200,
	}
}

// SensitivityConfig 是来源结构压力扫掠配置：重试家族中换令牌比例更高。
func SensitivityConfig() Config {
	c := DefaultConfig()
	c.N = 20000
	c.Seed = 20261208
	c.ShareDC = 0.55
	c.ShareRetrySame = 0.30
	c.ShareRerender = 0.15
	c.ProbePairs = 0
	return c
}

// Intent 是一个真实下单意图（一次用户购买）。
type Intent struct {
	ID          int
	User        string
	Form        string
	Token       string // 下单意图令牌（设计上同一次意图稳定）
	PayloadFP   string
	Fields      map[string]string
	LegitRepeat bool // 是否为“刻意同内容复购”的新意图
}

// Request 是流中的一次 HTTP 请求。
type Request struct {
	Seq      int
	IntentID int
	Primary  bool // true=该意图的首次请求；false=重复事件
	Source   Source
	User     string
	Form     string
	Token    string
	Payload  string
	TS       string  // 每次请求唯一的逻辑时间戳
	DCRoll   float64 // 双击事件的前端拦截随机数（公共随机数，便于不同拦截率对比）
}

// Scenario 是一次生成的固定流量场景。
type Scenario struct {
	Cfg           Config
	Intents       []Intent
	Requests      []Request
	DupTotal      int
	TargetDupRows int
	SourceCounts  map[Source]int
	LegitRepeats  int
}

func formWeighted(r *rand.Rand, forms []string) string {
	// 下单表单占 80%，其余两个表单各 10%，用于检验 form 作用域。
	r0 := r.Float64()
	switch {
	case len(forms) == 0:
		return order.FormID
	case len(forms) == 1:
		return forms[0]
	case r0 < 0.80:
		return forms[0]
	case r0 < 0.90 && len(forms) > 1:
		return forms[1]
	default:
		return forms[2%len(forms)]
	}
}

func randToken(r *rand.Rand) string {
	const hexchars = "0123456789abcdef"
	b := make([]byte, 32)
	for i := range b {
		b[i] = hexchars[r.Intn(16)]
	}
	return string(b)
}

// buildFields 生成一组满足 order.Fields 校验规则的确定性业务字段。
func buildFields(r *rand.Rand, i int) map[string]string {
	skus := []string{"sku-a", "sku-b", "sku-c"}
	return map[string]string{
		"name":    fmt.Sprintf("测试用户%05d", i%100000),
		"phone":   fmt.Sprintf("139%08d", i%100000000),
		"sku":     skus[r.Intn(len(skus))],
		"qty":     fmt.Sprintf("%d", 1+r.Intn(5)),
		"address": fmt.Sprintf("北京市朝阳区测试路%d号%d室", i%10000, 1+r.Intn(200)),
	}
}

// BuildScenario 按配置生成确定性场景：先建 N 个意图，再按 15% 锚点造 D 个重复事件。
func BuildScenario(cfg Config) *Scenario {
	r := rand.New(rand.NewSource(cfg.Seed))
	n := cfg.N
	dTarget := int(math.Round(float64(n) * cfg.DupShareTarget / (1 - cfg.DupShareTarget)))

	sc := &Scenario{Cfg: cfg, TargetDupRows: dTarget, SourceCounts: map[Source]int{}}
	intents := make([]Intent, 0, n)

	for i := 0; i < n; i++ {
		// 刻意同内容再次下单的 cohort：复制某个旧意图的用户/表单/业务字段
		// （因此载荷指纹完全相同），但签发全新的下单令牌——这是合法的新意图，
		// 用来检验“只靠 U+F+P 自然键”会不会误杀复购。
		if i > 0 && r.Float64() < cfg.LegitRepeat {
			old := intents[r.Intn(i)]
			intents = append(intents, Intent{
				ID:          i,
				User:        old.User,
				Form:        old.Form,
				Token:       randToken(r),
				PayloadFP:   old.PayloadFP,
				Fields:      old.Fields,
				LegitRepeat: true,
			})
			sc.LegitRepeats++
			continue
		}

		user := fmt.Sprintf("u%05d", r.Intn(cfg.Users))
		form := formWeighted(r, cfg.Forms)
		fields := buildFields(r, i)
		fp := idempotency.Fingerprint(idempotency.CanonicalForm(fields))
		intents = append(intents, Intent{
			ID: i, User: user, Form: form, Token: randToken(r), PayloadFP: fp, Fields: fields,
		})
	}
	sc.Intents = intents

	// 生成 D 个重复事件，挂到随机意图上；按来源权重抽类型。
	events := make([]Request, 0, dTarget)
	seq := 0
	nextTS := func() string { seq++; return fmt.Sprintf("ts-%09d-%d", cfg.Seed%100000, seq) }
	for e := 0; e < dTarget; e++ {
		ii := r.Intn(n)
		it := intents[ii]
		roll := r.Float64()
		var src Source
		switch {
		case roll < cfg.ShareDC:
			src = SourceDoubleClick
		case roll < cfg.ShareDC+cfg.ShareRetrySame:
			src = SourceRetrySame
		default:
			src = SourceRetryRerender
		}
		sc.SourceCounts[src]++

		req := Request{
			Seq:      seq,
			IntentID: ii,
			Primary:  false,
			Source:   src,
			User:     it.User,
			Form:     it.Form,
			Payload:  it.PayloadFP,
			TS:       nextTS(),
			DCRoll:   r.Float64(),
		}
		// 令牌稳定性是键设计的核心变量：
		// 双击与同请求重试复用同一隐藏令牌；刷新重提会拿到新令牌。
		if src == SourceRetryRerender {
			req.Token = randToken(r)
		} else {
			req.Token = it.Token
		}
		events = append(events, req)
	}
	sc.DupTotal = len(events)

	// 按意图聚合并排成“主请求 + 该意图的重复事件”的时间链，保证回放顺序确定。
	byIntent := map[int][]Request{}
	for _, e := range events {
		byIntent[e.IntentID] = append(byIntent[e.IntentID], e)
	}
	for i := range intents {
		it := intents[i]
		sc.Requests = append(sc.Requests, Request{
			Seq: seq + 1, IntentID: i, Primary: true, Source: "",
			User: it.User, Form: it.Form, Token: it.Token, Payload: it.PayloadFP,
			TS: fmt.Sprintf("ts-%09d-primary-%06d", cfg.Seed%100000, i),
		})
		seq++
		for _, e := range byIntent[i] {
			sc.Requests = append(sc.Requests, e)
		}
	}
	return sc
}

// PolicyRow 是一个防护策略在同一场景上的核对结果。
type PolicyRow struct {
	Policy            string  `json:"policy"`
	KeyFormula        string  `json:"key_formula"`
	Requests          int     `json:"requests"`
	CreatedOrders     int     `json:"created_orders"`
	DuplicateRows     int     `json:"duplicate_rows"`
	DupShare          float64 `json:"dup_share"`
	Replays           int     `json:"replays"`
	BlockedByFrontend int     `json:"blocked_by_frontend"`
	FalseBlocks       int     `json:"false_blocks"`
	Mismatches        int     `json:"mismatches"`
	WrongReplays      int     `json:"wrong_replays"`
	Note              string  `json:"note,omitempty"`
}

func dupShare(dup, created int) float64 {
	if created == 0 {
		return 0
	}
	return float64(dup) / float64(created)
}

// runNone 无任何防护：每个请求都直接建单（等价于“按钮没禁用、后端没幂等”）。
func runNone(sc *Scenario) PolicyRow {
	repo := order.NewRepository()
	for _, req := range sc.Requests {
		repo.Create(&order.Order{UserID: req.User, FormID: req.Form, SKU: "sim", Qty: "1"})
	}
	dup := sc.DupTotal
	created := repo.Count()
	return PolicyRow{
		Policy: "none", KeyFormula: "无键（每请求建单）",
		Requests: len(sc.Requests), CreatedOrders: created, DuplicateRows: dup,
		DupShare: dupShare(dup, created),
		Note:     "线上观测基线，锚定 15%",
	}
}

// runButton 仅前端禁按钮：双击第二击按 FEBlockDC 概率在浏览器被拦；
// 到达后端的请求仍无幂等，全部直接建单。重试来源不受按钮影响。
func runButton(sc *Scenario, blockRate float64, label string) PolicyRow {
	repo := order.NewRepository()
	blocked, survivingDup := 0, 0
	for _, req := range sc.Requests {
		if !req.Primary && req.Source == SourceDoubleClick && req.DCRoll < blockRate {
			blocked++
			continue
		}
		repo.Create(&order.Order{UserID: req.User, FormID: req.Form, SKU: "sim", Qty: "1"})
		if !req.Primary {
			survivingDup++
		}
	}
	created := repo.Count()
	return PolicyRow{
		Policy: label, KeyFormula: "无后端键（前端 disabled）",
		Requests: len(sc.Requests), CreatedOrders: created, DuplicateRows: survivingDup,
		DupShare: dupShare(survivingDup, created), BlockedByFrontend: blocked,
		Note: fmt.Sprintf("双击拦截率 %.0f%%；重试/刷新重提/直连请求不经过按钮", blockRate*100),
	}
}

// runKeyPolicy 用真实 order.Service + 真实 idempotency.Store 跑一个键构造变体。
// checkPayload=false 用于模拟“键与记录都不绑定载荷”的朴素实现。
func runKeyPolicy(sc *Scenario, label, formula string, keyer idempotency.KeyFunc, checkPayload bool, note string) PolicyRow {
	st := idempotency.NewStoreWithOptions(idempotency.Options{TTL: sc.Cfg.TTL, CheckPayload: checkPayload})
	repo := order.NewRepository()
	svc := order.NewService(st, repo, keyer)
	row := PolicyRow{Policy: label, KeyFormula: formula, Requests: len(sc.Requests), Note: note}
	ctx := context.Background()
	for _, req := range sc.Requests {
		in := order.CreateInput{
			UserID:    req.User,
			FormID:    req.Form,
			Token:     req.Token,
			Timestamp: req.TS,
			RequestID: req.TS,
			Fields:    sc.Intents[req.IntentID].Fields,
		}
		o, replay, err := svc.Create(ctx, in)
		_ = o
		if err != nil {
			if errors.Is(err, idempotency.ErrPayloadMismatch) {
				row.Mismatches++
				continue
			}
			// 仿真数据不应触发其它错误；抛出以便暴露模型问题。
			panic(fmt.Sprintf("policy %s request seq=%d: %v", label, req.Seq, err))
		}
		if replay {
			row.Replays++
			if req.Primary {
				// 一个新意图的首次请求被判定为回放：合法下单被过宽的键吞掉。
				row.FalseBlocks++
			}
			continue
		}
		row.CreatedOrders++
		if !req.Primary {
			row.DuplicateRows++
		}
	}
	row.DupShare = dupShare(row.DuplicateRows, row.CreatedOrders)
	return row
}

// runLayered 推荐加固：令牌键（U+F+T，24h）为主，内容自然键（U+F+P，短窗）兜底
// 换令牌的刷新重提。两层都用真实 Store；代价是短窗内同内容的刻意复购会被自然键合并。
func runLayered(sc *Scenario) PolicyRow {
	tokenStore := idempotency.NewStore(sc.Cfg.TTL)
	naturalStore := idempotency.NewStore(10 * time.Minute)
	repo := order.NewRepository()
	row := PolicyRow{Policy: "key_layered", KeyFormula: "H(U,F,T) 主 + H(U,F,P) 短窗兜底",
		Requests: len(sc.Requests), Note: "令牌键覆盖双击/重试；自然键兜住换令牌的刷新重提"}
	ctx := context.Background()
	for _, req := range sc.Requests {
		m := idempotency.Materials{UserID: req.User, FormID: req.Form, Token: req.Token, PayloadFP: req.Payload, Timestamp: req.TS}
		tk := idempotency.FullKey(m)
		nk := idempotency.EncodeKey(
			idempotency.Part{Name: idempotency.PartUser, Value: req.User},
			idempotency.Part{Name: idempotency.PartForm, Value: req.Form},
			idempotency.Part{Name: idempotency.PartPayload, Value: req.Payload},
		)
		fp := req.Payload
		tc, err := tokenStore.Begin(ctx, tk, fp)
		if err != nil {
			if errors.Is(err, idempotency.ErrPayloadMismatch) {
				row.Mismatches++
			}
			continue
		}
		if !tc.Won {
			row.Replays++
			if req.Primary {
				row.FalseBlocks++
			}
			continue
		}
		nc, err := naturalStore.Begin(ctx, nk, fp)
		if err != nil {
			if errors.Is(err, idempotency.ErrPayloadMismatch) {
				row.Mismatches++
			}
			tokenStore.Fail(tk, err)
			continue
		}
		if !nc.Won {
			// 内容自然键已有首单：把令牌键也指向那张订单后回放。
			_ = tokenStore.Complete(tk, idempotency.Outcome{OrderID: nc.Record.Outcome.OrderID})
			row.Replays++
			if req.Primary {
				row.FalseBlocks++
			}
			continue
		}
		o := repo.Create(&order.Order{UserID: req.User, FormID: req.Form, SKU: "sim", Qty: "1"})
		_ = tokenStore.Complete(tk, idempotency.Outcome{OrderID: o.ID})
		_ = naturalStore.Complete(nk, idempotency.Outcome{OrderID: o.ID})
		row.CreatedOrders++
		if !req.Primary {
			row.DuplicateRows++
		}
	}
	row.DupShare = dupShare(row.DuplicateRows, row.CreatedOrders)
	return row
}

// RunMain 跑主核对表（同一主场景重放全部策略）。
func RunMain(cfg Config) ([]PolicyRow, *Scenario) {
	sc := BuildScenario(cfg)
	rows := []PolicyRow{
		runNone(sc),
		runButton(sc, cfg.FEBlockDC, "frontend_button_90"),
		runButton(sc, 1.0, "frontend_button_100_ceiling"),
		runKeyPolicy(sc, "key_timestamp_only", "H(TS)", idempotency.TimestampOnlyKey, true,
			"反例：双击时间戳不同，键必然不同"),
		runKeyPolicy(sc, "key_UF_timestamp", "H(U,F,TS)", func(m idempotency.Materials) string {
			return idempotency.EncodeKey(
				idempotency.Part{Name: idempotency.PartUser, Value: m.UserID},
				idempotency.Part{Name: idempotency.PartForm, Value: m.FormID},
				idempotency.Part{Name: idempotency.PartTS, Value: m.Timestamp},
			)
		}, true, "含用户与表单，但稳定锚点错放成时间戳，仍失效"),
		runKeyPolicy(sc, "key_full_UFT", "H(U,F,T)", idempotency.FullKey, true,
			"推荐生产键：用户作用域+表单+下单意图令牌；载荷指纹随记录校验"),
		runKeyPolicy(sc, "key_no_user_FT", "H(F,T)", func(m idempotency.Materials) string {
			return idempotency.EncodeKey(
				idempotency.Part{Name: idempotency.PartForm, Value: m.FormID},
				idempotency.Part{Name: idempotency.PartToken, Value: m.Token},
			)
		}, true, "消融：键里去掉用户；同用户重复对仍命中，但失去用户作用域（见隔离探针）"),
		runKeyPolicy(sc, "key_no_form_UT", "H(U,T)", func(m idempotency.Materials) string {
			return idempotency.EncodeKey(
				idempotency.Part{Name: idempotency.PartUser, Value: m.UserID},
				idempotency.Part{Name: idempotency.PartToken, Value: m.Token},
			)
		}, true, "消融：键里去掉表单；同表单重复对仍命中，但跨表单失去隔离（见隔离探针）"),
		runKeyPolicy(sc, "key_no_token_UFP", "H(U,F,P)", func(m idempotency.Materials) string {
			return idempotency.EncodeKey(
				idempotency.Part{Name: idempotency.PartUser, Value: m.UserID},
				idempotency.Part{Name: idempotency.PartForm, Value: m.FormID},
				idempotency.Part{Name: idempotency.PartPayload, Value: m.PayloadFP},
			)
		}, true, "消融：去掉令牌、改用内容自然键；重复全消，但同内容刻意复购被误合并"),
		runKeyPolicy(sc, "key_UF_only", "H(U,F)", func(m idempotency.Materials) string {
			return idempotency.EncodeKey(
				idempotency.Part{Name: idempotency.PartUser, Value: m.UserID},
				idempotency.Part{Name: idempotency.PartForm, Value: m.FormID},
			)
		}, true, "过宽键 + 载荷校验：同作用域不同内容被 409 拦截（大声失败）"),
		runKeyPolicy(sc, "key_UF_only_nobind", "H(U,F)", func(m idempotency.Materials) string {
			return idempotency.EncodeKey(
				idempotency.Part{Name: idempotency.PartUser, Value: m.UserID},
				idempotency.Part{Name: idempotency.PartForm, Value: m.FormID},
			)
		}, false, "过宽键且不绑定载荷：同作用域一切请求回放首单，合法新单被静默吞掉"),
		runKeyPolicy(sc, "key_full_UFTP", "H(U,F,T,P)", idempotency.FullKeyWithPayload, true,
			"四字段全含（载荷入键）；与 H(U,F,T)+记录绑定 在本流等价"),
		runLayered(sc),
	}
	return rows, sc
}

// RunSensitivity 在“重试含换令牌刷新重提”的压力场景上对比令牌键与双层方案。
func RunSensitivity(cfg Config) []PolicyRow {
	sc := BuildScenario(cfg)
	return []PolicyRow{
		runNone(sc),
		runKeyPolicy(sc, "key_full_UFT", "H(U,F,T)", idempotency.FullKey, true, "令牌键"),
		runKeyPolicy(sc, "key_no_token_UFP", "H(U,F,P)", func(m idempotency.Materials) string {
			return idempotency.EncodeKey(
				idempotency.Part{Name: idempotency.PartUser, Value: m.UserID},
				idempotency.Part{Name: idempotency.PartForm, Value: m.FormID},
				idempotency.Part{Name: idempotency.PartPayload, Value: m.PayloadFP},
			)
		}, true, "内容自然键"),
		runLayered(sc),
	}
}

// ProbeReport 是字段作用域与载荷绑定的定向探针结果。
type ProbeReport struct {
	ScopeUserPairs       int            `json:"scope_user_pairs"`
	ScopeUserLeaks       map[string]int `json:"scope_user_leaks"`
	ScopeFormPairs       int            `json:"scope_form_pairs"`
	ScopeFormLeaks       map[string]int `json:"scope_form_leaks"`
	DriftSequences       int            `json:"drift_sequences"`
	DriftMismatchBlocked int            `json:"drift_mismatch_blocked"`
	DriftNaiveWrong      int            `json:"drift_naive_wrong_replays"`
}

// RunProbes 用真实 Store 做三组定向核对：
//  1. 同一令牌被两个用户使用（客户端键复用/可预测令牌）时，缺 user 的键是否串单；
//  2. 同一令牌被两个表单使用（会话级 CSRF 令牌跨表单）时，缺 form 的键是否误命中；
//  3. 同键不同内容时，开启载荷校验是否 409、关闭校验是否静默回放旧单（错单）。
func RunProbes(pairs int) ProbeReport {
	rep := ProbeReport{
		ScopeUserPairs: pairs, ScopeUserLeaks: map[string]int{},
		ScopeFormPairs: pairs, ScopeFormLeaks: map[string]int{},
	}
	ctx := context.Background()

	userPolicies := []struct {
		label string
		keyer idempotency.KeyFunc
	}{
		{"full_UFT", idempotency.FullKey},
		{"no_user_FT", func(m idempotency.Materials) string {
			return idempotency.EncodeKey(
				idempotency.Part{Name: idempotency.PartForm, Value: m.FormID},
				idempotency.Part{Name: idempotency.PartToken, Value: m.Token},
			)
		}},
	}
	for _, p := range userPolicies {
		st := idempotency.NewStore(time.Hour)
		repo := order.NewRepository()
		leaks := 0
		for k := 0; k < pairs; k++ {
			tok := fmt.Sprintf("shared-token-%d", k)
			ka := p.keyer(idempotency.Materials{UserID: "uA", FormID: order.FormID, Token: tok, PayloadFP: "fp-shared"})
			ca, err := st.Begin(ctx, ka, "fp-shared")
			if err != nil {
				panic(err)
			}
			if ca.Won {
				o := repo.Create(&order.Order{UserID: "uA"})
				_ = st.Complete(ka, idempotency.Outcome{OrderID: o.ID})
			}
			kb := p.keyer(idempotency.Materials{UserID: "uB", FormID: order.FormID, Token: tok, PayloadFP: "fp-shared"})
			cb, err := st.Begin(ctx, kb, "fp-shared")
			if err != nil {
				panic(err)
			}
			if !cb.Won {
				leaks++ // uB 的请求回放了 uA 的订单
			} else {
				o := repo.Create(&order.Order{UserID: "uB"})
				_ = st.Complete(kb, idempotency.Outcome{OrderID: o.ID})
			}
		}
		rep.ScopeUserLeaks[p.label] = leaks
	}

	formPolicies := []struct {
		label string
		keyer idempotency.KeyFunc
	}{
		{"full_UFT", idempotency.FullKey},
		{"no_form_UT", func(m idempotency.Materials) string {
			return idempotency.EncodeKey(
				idempotency.Part{Name: idempotency.PartUser, Value: m.UserID},
				idempotency.Part{Name: idempotency.PartToken, Value: m.Token},
			)
		}},
	}
	for _, p := range formPolicies {
		st := idempotency.NewStore(time.Hour)
		repo := order.NewRepository()
		leaks := 0
		for k := 0; k < pairs; k++ {
			tok := fmt.Sprintf("shared-form-token-%d", k)
			k1 := p.keyer(idempotency.Materials{UserID: "u1", FormID: order.FormID, Token: tok, PayloadFP: "fp-shared"})
			c1, err := st.Begin(ctx, k1, "fp-shared")
			if err != nil {
				panic(err)
			}
			if c1.Won {
				o := repo.Create(&order.Order{UserID: "u1", FormID: order.FormID})
				_ = st.Complete(k1, idempotency.Outcome{OrderID: o.ID})
			}
			k2 := p.keyer(idempotency.Materials{UserID: "u1", FormID: "invoice.apply.v1", Token: tok, PayloadFP: "fp-shared"})
			c2, err := st.Begin(ctx, k2, "fp-shared")
			if err != nil {
				panic(err)
			}
			if !c2.Won {
				leaks++ // 开票表单的请求误命中了下单表单的记录
			} else {
				o := repo.Create(&order.Order{UserID: "u1", FormID: "invoice.apply.v1"})
				_ = st.Complete(k2, idempotency.Outcome{OrderID: o.ID})
			}
		}
		rep.ScopeFormLeaks[p.label] = leaks
	}

	// 载荷漂移探针：同令牌、不同内容。
	rep.DriftSequences = pairs
	secure := idempotency.NewStore(time.Hour)
	naive := idempotency.NewStoreWithOptions(idempotency.Options{TTL: time.Hour, CheckPayload: false})
	repo1, repo2 := order.NewRepository(), order.NewRepository()
	for k := 0; k < pairs; k++ {
		key := idempotency.FullKey(idempotency.Materials{UserID: "u1", FormID: order.FormID, Token: fmt.Sprintf("drift-%d", k)})
		c1, err := secure.Begin(ctx, key, "fp-v1")
		if err != nil {
			panic(err)
		}
		if !c1.Won {
			panic("漂移探针首次请求应赢得执行权")
		}
		o1 := repo1.Create(&order.Order{UserID: "u1"})
		_ = secure.Complete(key, idempotency.Outcome{OrderID: o1.ID})
		_, err = secure.Begin(ctx, key, "fp-v2")
		if errors.Is(err, idempotency.ErrPayloadMismatch) {
			rep.DriftMismatchBlocked++
		}

		n1, err := naive.Begin(ctx, key, "fp-v1")
		if err != nil {
			panic(err)
		}
		if !n1.Won {
			panic("朴素探针首次请求应赢得执行权")
		}
		on := repo2.Create(&order.Order{UserID: "u1"})
		_ = naive.Complete(key, idempotency.Outcome{OrderID: on.ID})
		n2, err := naive.Begin(ctx, key, "fp-v2")
		if err == nil && !n2.Won {
			rep.DriftNaiveWrong++ // 新内容被静默回放成旧订单
		}
	}
	return rep
}

// Metrics 是一次完整核对的全部产物。
type Metrics struct {
	Title        string         `json:"title"`
	Seed         int64          `json:"seed"`
	N            int            `json:"n_intents"`
	DupTarget    int            `json:"dup_events_calibrated"`
	SourceCount  map[string]int `json:"source_counts"`
	LegitRepeats int            `json:"legit_repeat_intents"`
	Config       Config         `json:"config"`
	Main         []PolicyRow    `json:"main_policies"`
	Sensitivity  []PolicyRow    `json:"sensitivity"`
	Probes       ProbeReport    `json:"probes"`
}

// RunAll 跑主表（cfg）+ 默认敏感性扫掠 + 探针，返回完整指标。
// cmd/idemsim 使用；测试请用 RunAllWith 传入小 N 配置。
func RunAll(cfg Config) *Metrics {
	return RunAllWith(cfg, SensitivityConfig(), cfg.ProbePairs)
}

// RunAllWith 用显式主配置、敏感性配置与探针对数跑完整核对。
func RunAllWith(cfg, sensCfg Config, probePairs int) *Metrics {
	main, sc := RunMain(cfg)
	sens := RunSensitivity(sensCfg)
	probes := RunProbes(probePairs)
	src := map[string]int{}
	for k, v := range sc.SourceCounts {
		src[string(k)] = v
	}
	return &Metrics{
		Title:        "重复订单与幂等键字段消融核对（goweb）",
		Seed:         cfg.Seed,
		N:            cfg.N,
		DupTarget:    sc.DupTotal,
		SourceCount:  src,
		LegitRepeats: sc.LegitRepeats,
		Config:       cfg,
		Main:         main,
		Sensitivity:  sens,
		Probes:       probes,
	}
}

// FormatPct 格式化比率。
func FormatPct(x float64) string { return fmt.Sprintf("%.2f%%", x*100) }

// RenderMarkdown 把指标渲染成 Markdown 表格（机器产物，报告直接引用）。
func RenderMarkdown(m *Metrics) string {
	var b strings.Builder
	b.WriteString("# 幂等键字段消融核对（机器生成）\n\n")
	fmt.Fprintf(&b, "种子 `%d`，主意图 N=%d，按基线 %.0f%% 校准重复事件 D=%d；来源分布 %v；刻意同内容复购意图 %d。\n\n",
		m.Seed, m.N, m.Config.DupShareTarget*100, m.DupTarget, m.SourceCount, m.LegitRepeats)

	b.WriteString("## 主核对：同一流量场景重放全部策略\n\n")
	b.WriteString("| 策略 | 键公式 | 请求数 | 建成订单 | 重复订单行 | 重复订单占比 | 幂等回放 | 前端拦截 | 合法单误抑制 | 载荷冲突 |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, r := range m.Main {
		fmt.Fprintf(&b, "| `%s` | `%s` | %d | %d | %d | **%s** | %d | %d | %d | %d |\n",
			r.Policy, r.KeyFormula, r.Requests, r.CreatedOrders, r.DuplicateRows,
			FormatPct(r.DupShare), r.Replays, r.BlockedByFrontend, r.FalseBlocks, r.Mismatches)
	}

	b.WriteString("\n## 敏感性：重试家族含 15% 换令牌的刷新重提（N=20000, seed=20261208）\n\n")
	b.WriteString("| 策略 | 键公式 | 重复订单行 | 重复订单占比 | 回放 | 合法单误抑制 |\n|---|---|---:|---:|---:|---:|\n")
	for _, r := range m.Sensitivity {
		fmt.Fprintf(&b, "| `%s` | `%s` | %d | **%s** | %d | %d |\n",
			r.Policy, r.KeyFormula, r.DuplicateRows, FormatPct(r.DupShare), r.Replays, r.FalseBlocks)
	}

	p := m.Probes
	b.WriteString("\n## 定向探针（真实 Store）\n\n")
	fmt.Fprintf(&b, "- 用户作用域探针：%d 对“同一令牌跨用户”请求，缺 `user` 的 `H(F,T)` 串单回放 **%d/%d**；完整 `H(U,F,T)` 为 **%d/%d**。\n",
		p.ScopeUserPairs, p.ScopeUserLeaks["no_user_FT"], p.ScopeUserPairs, p.ScopeUserLeaks["full_UFT"], p.ScopeUserPairs)
	fmt.Fprintf(&b, "- 表单作用域探针：%d 对“同一令牌跨表单”请求，缺 `form` 的 `H(U,T)` 误命中 **%d/%d**；完整 `H(U,F,T)` 为 **%d/%d**。\n",
		p.ScopeFormPairs, p.ScopeFormLeaks["no_form_UT"], p.ScopeFormPairs, p.ScopeFormLeaks["full_UFT"], p.ScopeFormPairs)
	fmt.Fprintf(&b, "- 载荷漂移探针：%d 组“同键不同体”，开启载荷校验拦截 **%d** 组（409）；关闭校验则静默回放旧单 **%d** 组（错单/丢新内容）。\n",
		p.DriftSequences, p.DriftMismatchBlocked, p.DriftNaiveWrong)

	b.WriteString("\n## 复现\n\n```bash\ngo run ./cmd/idemsim --out artifacts/idempotency\n```\n")
	return b.String()
}

// WriteMetricsJSON 写 metrics.json。
func WriteMetricsJSON(path string, m *Metrics) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(b, '\n'))
}

// sortedPolicyNames 仅为调试/测试辅助。
func sortedPolicyNames(rs []PolicyRow) []string {
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Policy)
	}
	sort.Strings(out)
	return out
}
