// Package slot 声明布局插槽的必填/选填契约，并在渲染前核对缺省情况。
//
// 背景：布局里的 {{slot:name}} 只要没拿到内容，模板引擎就一律渲染成空白，
// 既不报错也不告警——“区块缺内容”与“区块本来就是空的”在产物上无法区分
// （设计说首页少了一块推荐位，开发说模板里没写，两人对着代码找了半天）。
//
// 做法是把首屏信息架构里的区块逐个声明成 Slot，用 Required 把
// “首屏不可缺的区块”（必填）与“允许留空的区块”（选填）分开：
//
//   - 必填插槽未提供、或只给到空白内容：Audit 记为未满足，
//     App.RenderChecked 聚合返回 MissingRequiredError（可 errors.Is 到
//     model.ErrSlotMissing），错误逐个带上区块名（Label）与插槽名（Name）；
//   - 选填插槽缺省：渲染空白是预期行为，但产出带区块名的 Warning（缺省告警），
//     改版核对时直接看告警名单，不必再人肉比对截图；
//   - 声明与布局里的 {{slot:name}} 占位由 Spec.BindLayout 双向核对，
//     “声明了区块但模板没写占位”在应用启动期就报错。
//
// 必填插槽集合 = 首屏信息架构中不可缺的区块数，即 len(Spec.Required())。
package slot

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"goweb/internal/model"
)

// State 描述一个声明插槽在某次渲染供给中的状态。
type State int

const (
	// StateFilled 已提供且去掉首尾空白后非空，区块有可见内容。
	StateFilled State = iota
	// StateAbsent 供给表里没有这个键：插槽根本没被提供。
	StateAbsent
	// StateEmpty 键存在，但内容去空白后为空：提供了空内容（与“没提供”区分开）。
	StateEmpty
	// StateUndeclared 供给表里有这个插槽，但声明集合里没有它（IA 声明漂移）。
	StateUndeclared
)

// String 返回状态的中文说法，用于告警与统计输出。
func (s State) String() string {
	switch s {
	case StateFilled:
		return "已填充"
	case StateAbsent:
		return "未提供"
	case StateEmpty:
		return "内容为空"
	case StateUndeclared:
		return "未声明"
	default:
		return "未知"
	}
}

// Slot 是一个布局插槽的声明，同时对应首屏信息架构里的一个区块。
type Slot struct {
	// Name 是模板占位符名，对应布局里的 {{slot:Name}}，如 "recommend"。
	Name string
	// Label 是区块名（首屏 IA 里的名称），缺省告警与必填报错都带上它，如 "推荐位"。
	Label string
	// Required 为 true 表示该区块是首屏不可缺区块（必填插槽），缺省必须报错；
	// 为 false 表示选填插槽，缺省渲染空白是预期，只出带名告警。
	Required bool
}

// Spec 是一套插槽声明（一个页面/一套布局的首屏 IA 契约），创建后只读。
type Spec struct {
	slots  []Slot
	byName map[string]Slot
}

// New 建立插槽声明集合。校验 Name/Label 非空、Name 不重复；
// 声明顺序即报告与错误里区块的出现顺序。
func New(decls ...Slot) (*Spec, error) {
	s := &Spec{byName: make(map[string]Slot, len(decls))}
	for _, d := range decls {
		if strings.TrimSpace(d.Name) == "" {
			return nil, fmt.Errorf("%w: 插槽名(Name)不能为空", model.ErrBadOption)
		}
		if strings.TrimSpace(d.Label) == "" {
			return nil, fmt.Errorf("%w: 插槽 %s 的区块名(Label)不能为空——缺省告警要带区块名",
				model.ErrBadOption, d.Name)
		}
		if _, dup := s.byName[d.Name]; dup {
			return nil, fmt.Errorf("%w: 插槽名重复 %s", model.ErrBadOption, d.Name)
		}
		s.byName[d.Name] = d
		s.slots = append(s.slots, d)
	}
	return s, nil
}

// Len 返回声明的插槽总数（必填 + 选填）。
func (s *Spec) Len() int { return len(s.slots) }

// All 返回全部声明的副本，保持声明顺序。
func (s *Spec) All() []Slot { return append([]Slot(nil), s.slots...) }

// Required 返回必填插槽（首屏不可缺区块）的副本；其长度就是必填插槽集合大小。
func (s *Spec) Required() []Slot {
	out := make([]Slot, 0, len(s.slots))
	for _, d := range s.slots {
		if d.Required {
			out = append(out, d)
		}
	}
	return out
}

// Optional 返回选填插槽（允许留空的区块）的副本。
func (s *Spec) Optional() []Slot {
	out := make([]Slot, 0, len(s.slots))
	for _, d := range s.slots {
		if !d.Required {
			out = append(out, d)
		}
	}
	return out
}

// Get 按插槽名取声明。
func (s *Spec) Get(name string) (Slot, bool) {
	d, ok := s.byName[name]
	return d, ok
}

// Warning 是一条缺省/漂移告警；Message 已带上区块名，可直接写日志或渲染到监控。
type Warning struct {
	// Slot 是模板插槽名。
	Slot string
	// Label 是区块名；未声明插槽退化为插槽名。
	Label string
	// Required 表示对应声明是否必填（未声明项为 false）。
	Required bool
	// State 是核对出的供给状态。
	State State
	// Message 是可直接展示的告警文案，包含区块名。
	Message string
}

// String 返回告警文案。
func (w Warning) String() string { return w.Message }

// Check 是单个声明插槽在一次核对里的结果。
type Check struct {
	Decl    Slot
	State   State
	Content string // 供给表里的原始内容（未做 trim）
}

// Report 是一次渲染前核对的完整结果，一次收集全部缺省（与 form 全收集错误同风格）。
type Report struct {
	// Checks 按声明顺序给出每个插槽的状态。
	Checks []Check
	// Warnings 包含所有未满足声明插槽的缺省告警，以及未声明供给的漂移告警。
	Warnings []Warning
	// MissingRequired 是未满足（未提供或空白）的必填插槽，非空即必须阻断渲染。
	MissingRequired []Slot
	// MissingOptional 是未满足的选填插槽；空白属预期，只需告警。
	MissingOptional []Slot
	// Undeclared 是供给表里出现、但声明中不存在的插槽名（已排序）。
	Undeclared []string
}

// HasRequiredMissing 报告是否存在必填插槽缺省。
func (r Report) HasRequiredMissing() bool { return len(r.MissingRequired) > 0 }

// Audit 按声明核对供给表 provided（key=插槽名，value=插槽 HTML），不修改输入。
// 它只做分类与告警：是否阻断渲染由调用方决定（App.RenderChecked 在必填缺失时返回错误）。
func (s *Spec) Audit(provided map[string]string) Report {
	r := Report{}
	declared := make(map[string]bool, len(s.slots))
	for _, d := range s.slots {
		declared[d.Name] = true
		content, ok := provided[d.Name]
		st := classify(ok, content)
		r.Checks = append(r.Checks, Check{Decl: d, State: st, Content: content})
		if st == StateFilled {
			continue
		}
		r.Warnings = append(r.Warnings, Warning{
			Slot: d.Name, Label: d.Label, Required: d.Required,
			State: st, Message: warningMessage(d, st),
		})
		if d.Required {
			r.MissingRequired = append(r.MissingRequired, d)
		} else {
			r.MissingOptional = append(r.MissingOptional, d)
		}
	}
	for name := range provided {
		if !declared[name] {
			r.Undeclared = append(r.Undeclared, name)
			r.Warnings = append(r.Warnings, Warning{
				Slot: name, Label: name, Required: false, State: StateUndeclared,
				Message: fmt.Sprintf("未声明插槽：%q 有内容供给，但不在首屏 IA 插槽声明中（声明与模板可能漂移）", name),
			})
		}
	}
	sort.Strings(r.Undeclared)
	return r
}

func classify(present bool, content string) State {
	if !present {
		return StateAbsent
	}
	if strings.TrimSpace(content) == "" {
		return StateEmpty
	}
	return StateFilled
}

func warningMessage(d Slot, st State) string {
	block := fmt.Sprintf("区块「%s」(slot=%s)", d.Label, d.Name)
	switch st {
	case StateAbsent:
		if d.Required {
			return fmt.Sprintf("必填插槽缺省：%s 未提供内容，该区块为首屏不可缺区块", block)
		}
		return fmt.Sprintf("选填插槽缺省：%s 未提供，按预期渲染空白", block)
	case StateEmpty:
		if d.Required {
			return fmt.Sprintf("必填插槽内容为空：%s 提供了空白内容，必填区块必须有可见内容", block)
		}
		return fmt.Sprintf("选填插槽内容为空：%s 为空白，按预期留白", block)
	default:
		return fmt.Sprintf("插槽状态异常：%s state=%s", block, st)
	}
}

// Stats 是缺省统计的计数汇总，用于“分开声明后统计缺省占比”这类复盘。
type Stats struct {
	Declared       int // 声明插槽数
	Required       int // 其中必填数
	Optional       int // 其中选填数
	Filled         int // 有可见内容的插槽数
	Absent         int // 未提供的插槽数
	Empty          int // 提供了空白内容的插槽数
	Undeclared     int // 未声明供给数
	ReqUnsatisfied int // 必填缺省数（Absent+Empty）
	OptUnsatisfied int // 选填缺省数（Absent+Empty）
}

// Stats 汇总单次核对的计数。
func (r Report) Stats() Stats {
	st := Stats{Declared: len(r.Checks), Undeclared: len(r.Undeclared)}
	for _, c := range r.Checks {
		if c.Decl.Required {
			st.Required++
		} else {
			st.Optional++
		}
		switch c.State {
		case StateFilled:
			st.Filled++
		case StateAbsent:
			st.Absent++
		case StateEmpty:
			st.Empty++
		}
		if c.State != StateFilled {
			if c.Decl.Required {
				st.ReqUnsatisfied++
			} else {
				st.OptUnsatisfied++
			}
		}
	}
	return st
}

// AggregateStats 合并多份报告（多个页面/多次渲染/多个版本的缺省记录）的计数。
// 传入的每份报告都来自同一份 Spec；Declared 等按核对事件累加。
func AggregateStats(reports ...Report) Stats {
	var total Stats
	for _, r := range reports {
		st := r.Stats()
		total.Declared += st.Declared
		total.Required += st.Required
		total.Optional += st.Optional
		total.Filled += st.Filled
		total.Absent += st.Absent
		total.Empty += st.Empty
		total.Undeclared += st.Undeclared
		total.ReqUnsatisfied += st.ReqUnsatisfied
		total.OptUnsatisfied += st.OptUnsatisfied
	}
	return total
}

// RequiredMissingShare 返回必填缺省在全部声明插槽缺省（必填+选填）中的占比，
// 取值 [0,1]；没有任何缺省时返回 0。故事里“静默空白约四成发生在必填插槽上”
// 对应的就是这个比值——旧引擎把这 40% 的必填缺省也静默成了空白。
func (st Stats) RequiredMissingShare() float64 {
	missing := st.ReqUnsatisfied + st.OptUnsatisfied
	if missing == 0 {
		return 0
	}
	return float64(st.ReqUnsatisfied) / float64(missing)
}

// BindLayout 用布局模板里实际出现的 {{slot:name}} 占位名核对声明契约
// （names 由 tmpl.SlotNames(layout) 得到，按出现顺序去重）。
//
// 双向漂移一次列全：
//   - 声明了区块但布局没有对应占位：模板里根本没写这个区块（事故中开发的说法）；
//   - 布局有占位但声明里没有：首屏 IA 声明漏了这个区块。
func (s *Spec) BindLayout(names []string) error {
	var problems []error
	layoutSet := make(map[string]bool, len(names))
	for _, n := range names {
		layoutSet[n] = true
	}
	declSet := make(map[string]bool, len(s.slots))
	for _, d := range s.slots {
		declSet[d.Name] = true
		if !layoutSet[d.Name] {
			problems = append(problems, fmt.Errorf(
				"%w: 声明的区块「%s」(slot=%s) 在布局中找不到 {{slot:%s}} 占位（模板里没写该区块）",
				model.ErrBadOption, d.Label, d.Name, d.Name))
		}
	}
	for _, n := range names {
		if !declSet[n] {
			problems = append(problems, fmt.Errorf(
				"%w: 布局占位 {{slot:%s}} 未在插槽声明中（首屏 IA 漏声明，区块名未知）",
				model.ErrBadOption, n))
		}
	}
	return errors.Join(problems...)
}

// MissingRequiredError 聚合一次渲染中全部未满足的必填插槽。
// 错误文本逐个带上区块名；用 errors.Is(err, model.ErrSlotMissing) 判定类型。
type MissingRequiredError struct {
	Missing []Slot
}

// Error 实现 error。
func (e *MissingRequiredError) Error() string {
	blocks := make([]string, 0, len(e.Missing))
	for _, d := range e.Missing {
		blocks = append(blocks, fmt.Sprintf("「%s」(%s)", d.Label, d.Name))
	}
	return fmt.Sprintf("%s：%d 个必填插槽缺省：%s；必填区块是首屏信息架构不可缺的部分，必须补供内容",
		model.ErrSlotMissing, len(e.Missing), strings.Join(blocks, "、"))
}

// Unwrap 指向 model.ErrSlotMissing，便于调用方用 errors.Is 统一判定。
func (e *MissingRequiredError) Unwrap() error { return model.ErrSlotMissing }

// NewMissingRequiredError 构造必填缺失聚合错误；missing 为空时返回 nil。
func NewMissingRequiredError(missing []Slot) error {
	if len(missing) == 0 {
		return nil
	}
	return &MissingRequiredError{Missing: append([]Slot(nil), missing...)}
}
