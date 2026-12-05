package form

import (
	"encoding/json"
	"fmt"
)

// Batch 是一次提交响应交付的错误分片。
//
// 分片策略把“遇错即返（每轮 1 条，E 个错误要 E 次提交）”与
// “一次全返（1 次提交，但响应体随 E 线性变大）”折中成每轮至多 B 条：
// 报错提交轮数 R = ceil(E/B)，响应体 S(B) ≈ 外壳 + B·单条成本。
type Batch struct {
	Index     int     `json:"index"`      // 分片序号，从 0 开始
	BatchSize int     `json:"batch_size"` // 批大小上限 B
	Offset    int     `json:"offset"`     // 本片首条错误在全量列表中的下标
	Count     int     `json:"count"`      // 本片实际错误数
	Total     int     `json:"total"`      // 全量错误数 E
	HasMore   bool    `json:"has_more"`   // 全量列表后面是否还有分片
	Errors    []Error `json:"errors"`     // 本片错误（空片序列化为 [] 而非 null）
}

// JSONBytes 返回分片自身序列化后的真实字节数，用于响应体预算核对。
func (b Batch) JSONBytes() int {
	raw, _ := json.Marshal(b) // 字段均为基础类型与字符串，不会失败
	return len(raw)
}

// Report 是一次分片提交的完整结果：校验层全量收集的错误、
// 本次实际交付的分片，以及批大小区间规划。
type Report struct {
	Total     int     `json:"total"`      // E：本次校验收集到的错误总数
	BatchSize int     `json:"batch_size"` // 本次选用的批大小 B
	BodyBytes int     `json:"body_bytes"` // 本次分片 JSON 的实际字节数
	Batch     Batch   `json:"batch"`      // 交付给前端的本片
	Plan      Plan    `json:"plan"`       // 批大小可用区间与推荐值
	Errors    []Error `json:"all_errors"` // 校验层一次收集的全部错误
}

// Shard 把全量错误按 size 切成有序分片，各片拼接后与 all 完全一致。
// size<=0 或 size>=len(all) 时返回单片（全量交付）；空列表返回一个空片。
func Shard(all []Error, size int) []Batch {
	n := len(all)
	if n == 0 {
		return []Batch{{
			Index: 0, BatchSize: size, Offset: 0, Count: 0,
			Total: 0, HasMore: false, Errors: []Error{},
		}}
	}
	if size <= 0 || size >= n {
		return []Batch{newBatch(all, 0, n, size, 0, n)}
	}
	var out []Batch
	for off := 0; off < n; off += size {
		end := off + size
		if end > n {
			end = n
		}
		out = append(out, newBatch(all[off:end], off, end-off, size, off/size, n))
	}
	return out
}

// FirstBatch 返回一次新提交应拿到的首片。
// 本骨架是无状态 SSR/API 入口：客户端修掉上一片后重新提交，
// 校验层重新全量收集，已修复的错误消失，稳定顺序下最靠前的未修复
// 错误自然构成下一片，不需要服务端保存游标。
func FirstBatch(all []Error, size int) Batch {
	return Shard(all, size)[0]
}

func newBatch(piece []Error, offset, count, size, index, total int) Batch {
	if piece == nil {
		piece = []Error{}
	}
	return Batch{
		Index:     index,
		BatchSize: size,
		Offset:    offset,
		Count:     count,
		Total:     total,
		HasMore:   offset+count < total,
		Errors:    piece,
	}
}

// Rounds 返回把 E 条错误按“每轮至多 size 条”暴露完所需的报错提交轮数：
//
//	R(E, B) = ceil(E/B)
//
// 遇错即返等价 B=1，故 R(E,1)=E（提交次数等于错误数）；
// 全收集全返等价 B>=E，故 R(E,B>=E)=1（恒为一）。
// E=0 时没有报错轮，返回 0。
func Rounds(total, size int) int {
	if total <= 0 {
		return 0
	}
	if size <= 0 || size >= total {
		return 1
	}
	return (total + size - 1) / size
}

// RoundPoint 是“批大小 -> 提交轮数（及首片体积）”曲线上的一个点，
// 用于把提交次数与错误数的关系摊开成表。
type RoundPoint struct {
	BatchSize      int `json:"batch_size"`
	Rounds         int `json:"rounds"`
	FirstBodyBytes int `json:"first_body_bytes,omitempty"`
}

// RoundCurve 计算给定批大小序列各自需要的报错轮数；
// 传入 sample（一次校验的真实错误）时附带每档首片的真实 JSON 字节数。
func RoundCurve(total int, sizes []int, sample []Error) []RoundPoint {
	out := make([]RoundPoint, 0, len(sizes))
	for _, b := range sizes {
		p := RoundPoint{BatchSize: b, Rounds: Rounds(total, b)}
		if total > 0 && len(sample) > 0 {
			all := sample
			if len(all) > total {
				all = all[:total]
			}
			nb := b
			if nb <= 0 || nb > total {
				nb = total
			}
			p.FirstBodyBytes = FirstBatch(all, nb).JSONBytes()
		}
		out = append(out, p)
	}
	return out
}

// PlanConfig 是分片批大小的两组约束。
type PlanConfig struct {
	TotalErrors int     // E：同一次校验全量收集到的错误总数
	MaxRounds   int     // K：可接受的报错提交轮数目标（下界约束来源）；<=0 按 1
	BudgetBytes int     // W：单个错误响应体预算（字节，上界约束来源）；<=0 表示不设预算
	Errors      []Error // 真实错误样本，用于按实际 JSON 体积测定 B_hi
}

// Plan 是批大小的可用区间与推荐取值。
type Plan struct {
	TotalErrors       int    `json:"total_errors"`
	MaxRounds         int    `json:"max_rounds"`
	BudgetBytes       int    `json:"budget_bytes"`
	MinBatch          int    `json:"min_batch"`               // B_lo = ceil(E/K)
	MaxBatch          int    `json:"max_batch"`               // B_hi：预算内可容纳的最大条数
	Preferred         int    `json:"preferred"`               // 推荐 B：可行时取 B_lo
	RoundsAtPreferred int    `json:"rounds_at_preferred"`     // 推荐 B 下的报错轮数
	BodyBytes         int    `json:"body_bytes_at_preferred"` // 推荐片真实 JSON 字节
	Feasible          bool   `json:"feasible"`                // 区间是否非空
	Reason            string `json:"reason,omitempty"`        // 不可行时的差距与处置建议
}

// IntervalBounds 给出批大小区间的解析形式（与 PlanBatch 的实测互为印证）：
//
//	下界由提交次数目标 K 定：R(B)=ceil(E/B) ≤ K  ⇒  B_lo = ceil(E/K)
//	上界由响应体预算 W 定：S(B) ≈ H + B·c ≤ W     ⇒  B_hi = floor((W-H)/c)
//
// H 为响应外壳固定开销，c 为单条错误的保守字节成本；结果截断到 [1,E]。
// W<=0 表示不设预算，此时 B_hi=E。区间非空当且仅当 lo<=hi。
func IntervalBounds(E, K, W, H, c int) (lo, hi int) {
	if E <= 0 {
		return 0, 0
	}
	if K <= 0 {
		K = 1
	}
	lo = (E + K - 1) / K
	hi = E
	if W > 0 {
		if c <= 0 {
			c = 1
		}
		room := W - H
		if room < 0 {
			room = 0
		}
		hi = room / c
		if hi > E {
			hi = E
		}
	}
	if hi < 0 {
		hi = 0
	}
	return lo, hi
}

// PlanBatch 综合轮数目标与响应体预算划出可用区间。
// 下界用解析公式 B_lo=ceil(E/K)；上界用真实错误序列化出的 Batch 体积
// 逐档测定（体积随 B 单调不减，命中预算后即停），避免对中文消息长度
// 做脆弱的手工估算。
//
// 可行时推荐取 B_lo：它是满足“不超过 K 次提交”的最小批，
// 因而响应体最小、每轮反馈最聚焦；调用方也可用显式 BatchSize 覆盖。
// 区间为空时 Preferred 退化为预算允许的最大批 B_hi，并在 Reason 说明差距。
func PlanBatch(cfg PlanConfig) Plan {
	E := cfg.TotalErrors
	K := cfg.MaxRounds
	if K <= 0 {
		K = 1
	}
	W := cfg.BudgetBytes
	p := Plan{TotalErrors: E, MaxRounds: K, BudgetBytes: W}

	if E <= 0 {
		p.Feasible = true
		p.Reason = "无校验错误，无需分片"
		return p
	}

	p.MinBatch = (E + K - 1) / K

	// 测定预算内可容纳的最大批大小 B_hi。
	p.MaxBatch = E
	if W > 0 {
		p.MaxBatch = 0
		for b := 1; b <= E; b++ {
			if batchBodyBytes(cfg.Errors, E, b) <= W {
				p.MaxBatch = b
			} else {
				break // 每多一条错误，JSON 体积严格不减
			}
		}
	}

	if p.MinBatch <= p.MaxBatch {
		p.Feasible = true
		p.Preferred = p.MinBatch
		p.RoundsAtPreferred = Rounds(E, p.Preferred)
		p.BodyBytes = batchBodyBytes(cfg.Errors, E, p.Preferred)
		return p
	}

	p.Preferred = p.MaxBatch
	if p.Preferred > 0 {
		p.RoundsAtPreferred = Rounds(E, p.Preferred)
		p.BodyBytes = batchBodyBytes(cfg.Errors, E, p.Preferred)
	}
	p.Reason = fmt.Sprintf(
		"批大小区间为空：提交次数目标 K=%d 要求 B≥%d，而响应体预算 W=%d 仅容纳 B≤%d。"+
			"请放宽提交轮数目标（增大 K）、提高响应体预算（增大 W），或压缩单条错误体积（稳定字段码 + 短消息、去除重复标签）",
		K, p.MinBatch, W, p.MaxBatch)
	return p
}

// batchBodyBytes 返回首片含 b 条错误时 Batch 信封的真实 JSON 字节数。
func batchBodyBytes(sample []Error, E, b int) int {
	piece := sample
	if len(piece) > b {
		piece = piece[:b]
	}
	batch := Batch{
		Index: 0, BatchSize: b, Offset: 0, Count: len(piece),
		Total: E, HasMore: b < E, Errors: piece,
	}
	return batch.JSONBytes()
}
