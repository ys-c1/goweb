// Package state 按首屏可见范围裁剪页面状态：只把服务端渲染必须用到的字段
// 序列化进页面，下拉框才用的枚举与详情页字段改为按需取；裁剪按端与屏分档，
// 并把内联体积压到档位预算内。
package state

import (
	"fmt"
	"sort"
	"strings"

	"goweb/internal/catalog"
	"goweb/internal/model"
	"goweb/internal/ssr"
	"goweb/internal/tier"
)

// Scope 是字段的可见范围。
type Scope int

const (
	ScopePage     Scope = iota // 全页一次，首屏可见
	ScopeRow                   // 每行一次，首屏可见
	ScopeSelector              // 只在下拉框展开时用到，按需取
	ScopeDetail                // 只在详情页用到，首屏不取
)

func (s Scope) String() string {
	switch s {
	case ScopePage:
		return "page"
	case ScopeRow:
		return "row"
	case ScopeSelector:
		return "selector"
	case ScopeDetail:
		return "detail"
	}
	return "?"
}

// Field 是一个候选状态字段。
// Platforms/Devices 为空表示全档可见；非空时只在这些端/屏上进入首屏。
type Field struct {
	Key       string
	Scope     Scope
	Priority  int // 同一 Scope 内越小越先入选
	Platforms []tier.Platform
	Devices   []tier.Device
}

func (f Field) available(p tier.Profile) bool {
	if len(f.Platforms) > 0 {
		ok := false
		for _, x := range f.Platforms {
			if x == p.Platform {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	if len(f.Devices) > 0 {
		ok := false
		for _, x := range f.Devices {
			if x == p.Device {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// Registry 是一个页面的字段注册表，顺序即优先级顺序。
type Registry struct {
	fields []Field
}

// NewRegistry 校验并构造注册表：键唯一且非空。
func NewRegistry(fields []Field) (Registry, error) {
	seen := map[string]bool{}
	for _, f := range fields {
		if strings.TrimSpace(f.Key) == "" {
			return Registry{}, fmt.Errorf("%w: 字段键为空", model.ErrBadOption)
		}
		if seen[f.Key] {
			return Registry{}, fmt.Errorf("%w: 字段键重复 %q", model.ErrBadOption, f.Key)
		}
		seen[f.Key] = true
	}
	return Registry{fields: append([]Field(nil), fields...)}, nil
}

// Fields 返回注册表副本。
func (r Registry) Fields() []Field { return append([]Field(nil), r.fields...) }

// ProductRegistry 是商品首屏的字段表。
// 行字段里的 specs/desc/imageAlt 只在详情页用；options 只在下拉框用，均不进入首屏。
func ProductRegistry() Registry {
	web := []tier.Platform{tier.Web}
	large := []tier.Device{tier.Large}
	r, err := NewRegistry([]Field{
		{Key: "title", Scope: ScopePage, Priority: 1},
		{Key: "total", Scope: ScopePage, Priority: 2},

		{Key: "id", Scope: ScopeRow, Priority: 1},
		{Key: "name", Scope: ScopeRow, Priority: 2},
		{Key: "price", Scope: ScopeRow, Priority: 3},
		{Key: "stock", Scope: ScopeRow, Priority: 4, Devices: large},
		{Key: "badge", Scope: ScopeRow, Priority: 5, Platforms: web},
		{Key: "tags", Scope: ScopeRow, Priority: 6, Platforms: web, Devices: large},

		{Key: "specs", Scope: ScopeDetail, Priority: 7},
		{Key: "desc", Scope: ScopeDetail, Priority: 8},
		{Key: "imageAlt", Scope: ScopeDetail, Priority: 9},

		{Key: "category", Scope: ScopeSelector, Priority: 1},
		{Key: "supplier", Scope: ScopeSelector, Priority: 2},
		{Key: "warehouse", Scope: ScopeSelector, Priority: 3},
		{Key: "status", Scope: ScopeSelector, Priority: 4},
		{Key: "payment", Scope: ScopeSelector, Priority: 5},
	})
	if err != nil {
		panic(err) // 静态注册表，构建期出错属编程错误
	}
	return r
}

// Data 是未裁剪的页面数据，由业务层填充。
type Data struct {
	Page      map[string]string   // 全页字段
	Rows      []map[string]string // 每行全部字段（含详情字段）
	Selectors map[string]string   // 只在下拉框用的枚举
}

// Plan 是一次首屏裁剪的结果。
type Plan struct {
	Profile     tier.Profile
	PageFields  []string        // 首屏必须服务端取的页面字段
	RowFields   []string        // 首屏必须服务端取的每行字段
	Rows        int             // 首屏内联的行数
	RawBytes    int             // 未压缩序列化体积（用于证明必须压缩）
	InlineBytes int             // 压缩并 base64 后的内联体积
	Dropped     []string        // 本档可见但因 MaxFields 未入选的字段
	OnDemand    []string        // 选择器字段，交互时按需取
	Actions     tier.ActionList // 本档首屏挂载的交互动作
}

// MustFetch 返回必须服务端取的字段集合（页面字段 + 行字段）。
func (p Plan) MustFetch() []string {
	out := make([]string, 0, len(p.PageFields)+len(p.RowFields))
	out = append(out, p.PageFields...)
	out = append(out, p.RowFields...)
	return out
}

// visible 返回某档可见的 page/row 字段（按优先级排序），以及被排除的字段。
func visible(reg Registry, p tier.Profile) (page, row, droppedDetail, selectors []Field) {
	for _, f := range reg.fields {
		if !f.available(p) {
			continue
		}
		switch f.Scope {
		case ScopePage:
			page = append(page, f)
		case ScopeRow:
			row = append(row, f)
		case ScopeDetail:
			droppedDetail = append(droppedDetail, f)
		case ScopeSelector:
			selectors = append(selectors, f)
		}
	}
	sortFields(page)
	sortFields(row)
	sortFields(droppedDetail)
	sortFields(selectors)
	return
}

func sortFields(fs []Field) {
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].Priority != fs[j].Priority {
			return fs[i].Priority < fs[j].Priority
		}
		return fs[i].Key < fs[j].Key
	})
}

// Build 按档位裁剪：
//  1. 页面字段全部保留（首屏必需）；
//  2. 行字段按优先级入选，最多 policy.MaxFields 个；
//  3. 行数不超过 policy.MaxRows，并逐步下调直到压缩内联体积不超预算。
func Build(reg Registry, p tier.Profile, data Data) (Plan, ssr.Snapshot, error) {
	pol, ok := tier.Lookup(p)
	if !ok {
		return Plan{}, nil, fmt.Errorf("%w: 未知档位 %s", model.ErrBadOption, p)
	}
	if err := pol.Validate(); err != nil {
		return Plan{}, nil, err
	}

	pageF, rowF, detailF, selF := visible(reg, p)

	plan := Plan{Profile: p, Actions: tier.Actions(p)}
	for _, f := range pageF {
		plan.PageFields = append(plan.PageFields, f.Key)
	}
	for i, f := range rowF {
		if i >= pol.MaxFields {
			plan.Dropped = append(plan.Dropped, f.Key)
			continue
		}
		plan.RowFields = append(plan.RowFields, f.Key)
	}
	for _, f := range detailF {
		plan.Dropped = append(plan.Dropped, f.Key)
	}
	for _, f := range selF {
		plan.OnDemand = append(plan.OnDemand, f.Key)
	}

	rows := len(data.Rows)
	if rows > pol.MaxRows {
		rows = pol.MaxRows
	}
	for {
		plan.Rows = rows
		snap, err := snapshot(plan, data)
		if err != nil {
			return Plan{}, nil, err
		}
		plan.RawBytes = len(ssr.Encode(snap))
		plan.InlineBytes = len(ssr.Inline(snap))
		if plan.InlineBytes <= pol.MaxInlineBytes || rows == 0 {
			return plan, snap, nil
		}
		rows--
	}
}

// snapshot 把裁剪计划物化成状态：只含首屏可见字段，选择器与详情字段不出现。
func snapshot(plan Plan, data Data) (ssr.Snapshot, error) {
	snap := ssr.Snapshot{}
	for _, k := range plan.PageFields {
		v, ok := data.Page[k]
		if !ok {
			return nil, fmt.Errorf("%w: 页面字段 %q 缺失", model.ErrBadOption, k)
		}
		snap[k] = v
	}
	for i := 0; i < plan.Rows; i++ {
		for _, k := range plan.RowFields {
			v, ok := data.Rows[i][k]
			if !ok {
				return nil, fmt.Errorf("%w: 第 %d 行字段 %q 缺失", model.ErrBadOption, i, k)
			}
			snap[fmt.Sprintf("i%d.%s", i, k)] = v
		}
	}
	return snap, nil
}

// FullSnapshot 是"整张表 + 下拉选项全塞进页面"的对照版本。
func FullSnapshot(reg Registry, data Data) ssr.Snapshot {
	snap := ssr.Snapshot{}
	for k, v := range data.Page {
		snap[k] = v
	}
	rowKeys := rowKeysOf(reg)
	for i, row := range data.Rows {
		for _, k := range rowKeys {
			if v, ok := row[k]; ok {
				snap[fmt.Sprintf("i%d.%s", i, k)] = v
			}
		}
	}
	for k, v := range data.Selectors {
		snap["opt."+k] = v
	}
	return snap
}

func rowKeysOf(reg Registry) []string {
	var out []string
	for _, f := range reg.fields {
		if f.Scope == ScopeRow || f.Scope == ScopeDetail {
			out = append(out, f.Key)
		}
	}
	return out
}

// OnDemandSnapshot 是交互时取的下拉选项包。
func OnDemandSnapshot(plan Plan, data Data) ssr.Snapshot {
	snap := ssr.Snapshot{}
	for _, k := range plan.OnDemand {
		if v, ok := data.Selectors[k]; ok {
			snap["opt."+k] = v
		}
	}
	return snap
}

// Verify 复算裁剪结果，确认：字段集合等于首屏可见范围、行数分档、体积在预算内。
func Verify(plan Plan, data Data) error {
	pol, ok := tier.Lookup(plan.Profile)
	if !ok {
		return fmt.Errorf("%w: 未知档位 %s", model.ErrBadOption, plan.Profile)
	}
	if len(plan.RowFields) > pol.MaxFields {
		return fmt.Errorf("行字段 %d 个，超过档位上限 %d", len(plan.RowFields), pol.MaxFields)
	}
	if plan.Rows > pol.MaxRows {
		return fmt.Errorf("行数 %d 超过档位上限 %d", plan.Rows, pol.MaxRows)
	}
	if plan.InlineBytes > pol.MaxInlineBytes {
		return fmt.Errorf("内联体积 %d 超过档位预算 %d", plan.InlineBytes, pol.MaxInlineBytes)
	}
	snap, err := snapshot(plan, data)
	if err != nil {
		return err
	}
	if plan.RawBytes != len(ssr.Encode(snap)) || plan.InlineBytes != len(ssr.Inline(snap)) {
		return fmt.Errorf("体积记账不一致：raw=%d inline=%d", plan.RawBytes, plan.InlineBytes)
	}
	for k := range snap {
		for _, sel := range plan.OnDemand {
			if strings.HasPrefix(k, "opt.") || (len(k) >= len(sel) && strings.HasSuffix(k, "."+sel)) {
				return fmt.Errorf("首屏状态混入了按需字段 %q", k)
			}
		}
	}
	return nil
}

// CostModel 是并排比较用的确定性成本模型（纳秒）。
// PerByte 校准为 600ns/字节：2,000,000 字节 ≈ 1.2s，对应"两兆多等一秒二"。
type CostModel struct {
	PerByte   int64 // 传输 + 解析的单字节成本
	RoundTrip int64 // 一次按需请求的固定往返
}

// DefaultCost 返回默认模型。
func DefaultCost() CostModel {
	return CostModel{PerByte: 600, RoundTrip: 80_000_000}
}

// Transfer 返回传输并解析 n 字节的耗时。
func (m CostModel) Transfer(n int) int64 {
	if n <= 0 {
		return 0
	}
	return int64(n) * m.PerByte
}

// Fetch 返回一次按需请求（传输 + 往返）的耗时。
func (m CostModel) Fetch(n int) int64 {
	if n <= 0 {
		return m.RoundTrip
	}
	return m.RoundTrip + int64(n)*m.PerByte
}

// ProductData 把商品表摊平成未裁剪的页面数据，供首屏裁剪与全量对照使用。
func ProductData(l catalog.List) Data {
	d := Data{
		Page: map[string]string{
			"title": "商品列表",
			"total": fmt.Sprintf("%d", len(l.Items)),
		},
		Rows:      make([]map[string]string, 0, len(l.Items)),
		Selectors: map[string]string{},
	}
	statuses := []string{"在售", "预售", "缺货", "下架"}
	for i, it := range l.Items {
		d.Rows = append(d.Rows, map[string]string{
			"id":       it.ID,
			"name":     it.Title,
			"price":    fmt.Sprintf("%d", it.Price),
			"stock":    fmt.Sprintf("%d", it.Stock),
			"badge":    statuses[i%len(statuses)],
			"tags":     strings.Join(it.Tags, "/"),
			"specs":    it.Specs,
			"desc":     it.Desc,
			"imageAlt": it.ImageAlt,
		})
	}
	for k, vs := range l.Options {
		d.Selectors[k] = strings.Join(vs, "/")
	}
	return d
}
