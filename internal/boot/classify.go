package boot

// Spec 描述一个状态叶子的首屏属性。
//
// 划分原则：凡“服务端首屏 HTML/CSS 已经消费、且客户端自有来源可能给出不同值”
// 的状态叶子，必须进入 MustShip 集合并随页面内联下发；其余状态留在集合外，
// 允许水合后再拉取/由客户端来源维护，其差异不计入闪烁。
type Spec struct {
	// Key 是点分叶子路径，与信封 data、JS data-bind 一致。
	Key string `json:"key"`
	// Critical=true 表示必须随首屏下发（MustShip 集合）。
	Critical bool `json:"critical"`
	// Binding 描述该键绑定的首屏 DOM/CSS；空串表示没有首屏绑定。
	Binding string `json:"binding"`
	// Selector 是绑定节点选择器（便于测试与运行时约定）。
	Selector string `json:"selector,omitempty"`
	// Source 是服务端这份状态的权威来源。
	Source string `json:"source"`
	// Why 说明划入/划出的理由。
	Why string `json:"why"`
}

// Catalog 是本次查验划定的完整状态目录：8 个必下发叶子 + 7 个集合外叶子。
// 顺序即首屏渲染依赖顺序。
var Catalog = []Spec{
	// ---- 必须随首屏下发的状态集合（MustShip）----
	{
		Key: "route.path", Critical: true,
		Binding:  "导航高亮 aria-current、守卫拦截结果与重定向目标",
		Selector: `nav a[data-route]`,
		Source:   "internal/route Router.Resolve(r.URL.Path)",
		Why:      "路由与守卫在服务端渲染时已决定首屏导航态；客户端若用自己的路由来源重算，会出现激活态/拦截结果跳变。",
	},
	{
		Key: "route.params", Critical: true,
		Binding:  "详情页首屏标题与主体内容（如 /user/:id）",
		Selector: `[data-route-params]`,
		Source:   "route.match 解析出的路径参数",
		Why:      "路径参数是首屏内容的输入，必须与服务端渲染所用参数逐字一致。",
	},
	{
		Key: "session.authenticated", Critical: true,
		Binding:  "顶栏登录/头像、CTA 文案与可见性",
		Selector: `[data-bind="session.authenticated"]`,
		Source:   "internal/session Store + 会话 Cookie",
		Why:      "登录态决定首屏出现的是“登录”还是“注册/提交”按钮；客户端若先按未登录渲染再翻正，就是一次可见闪烁。",
	},
	{
		Key: "session.user", Critical: true,
		Binding:  "顶栏用户名、表单默认用户值",
		Selector: `[data-bind="session.user"]`,
		Source:   "session.Store.Get(sid).User",
		Why:      "用户名直接出现在首屏文本中，必须复用服务端会话结果。",
	},
	{
		Key: "ui.theme", Critical: true,
		Binding:  `<html data-theme> 与首屏 CSS 变量（配色/明暗）`,
		Selector: `html`,
		Source:   "服务端读取的主题偏好 Cookie/默认值",
		Why:      "主题在首屏样式中生效；客户端本地偏好若不同，水合后整页配色跳变。",
	},
	{
		Key: "ui.cta.variant", Critical: true,
		Binding:  `主按钮 #cta 的修饰 class：btn--gray / btn--blue（本次灰→蓝闪烁的直接绑定）`,
		Selector: `#cta`,
		Source:   "服务端标志解析后得到的“已投影视图值”",
		Why:      "这是事故键：服务端按来源 A 投影为 gray 并渲染灰按钮，客户端水合时改用跨源标志来源 B 投影为 blue。下发投影值而非原始标志位，客户端只能复用快照。",
	},
	{
		Key: "form.signup.values", Critical: true,
		Binding:  `注册表单 input[name] 的 value 回填`,
		Selector: `form[data-form="signup"]`,
		Source:   "渲染上下文 / 提交失败后的回填输入",
		Why:      "回填值已在首屏 HTML 中；水合若用空表单或客户端缓存覆盖，用户已输入内容会跳变。",
	},
	{
		Key: "form.signup.errors", Critical: true,
		Binding:  "字段错误文案 .field-error 与 aria-invalid",
		Selector: `form[data-form="signup"] .field-error`,
		Source:   "internal/form Validate 一次收集的全部错误",
		Why:      "服务端校验错误属于首屏渲染结果，必须随状态下发以保证水合后不丢错误、不重复弹错。",
	},

	// ---- 集合外状态：允许水合后获取/由客户端来源维护，差异不触及首屏绑定 ----
	{
		Key: "analytics.sessionId", Critical: false,
		Binding:  "无首屏绑定（埋点 SDK 初始化后才使用）",
		Selector: "",
		Source:   "埋点 SDK / 客户端生成",
		Why:      "不参与任何首屏 DOM/CSS；两侧取值不同不会产生视觉闪烁，无需内联。",
	},
	{
		Key: "perf.lcp", Critical: false,
		Binding:  "无首屏绑定（性能采集上报）",
		Selector: "",
		Source:   "浏览器 PerformanceObserver",
		Why:      "指标只上报不渲染，水合差异无用户可见影响。",
	},
	{
		Key: "bff.orders.count", Critical: false,
		Binding:  "无首屏绑定（#orders 异步区域，水合后由 BFF 聚合填充）",
		Selector: `#orders`,
		Source:   "internal/bff Aggregate 的 orders 下游结果（含降级）",
		Why:      "订单数在预算内并发聚合、允许部分失败，本就是水合后的异步区域；其差异由加载态/降级态承接，不进入首屏。",
	},
	{
		Key: "cart.count", Critical: false,
		Binding:  "无首屏节点（购物车角标为延迟挂载）",
		Selector: `#cart-badge`,
		Source:   "购物车服务 / 客户端本地购物车",
		Why:      "角标节点不在首屏关键渲染路径；水合后更新角标不属于首屏闪烁。",
	},
	{
		Key: "flags.raw.ctaBlueExperiment", Critical: false,
		Binding:  "无直接 DOM 绑定（原始实验标志包中的一个叶子）",
		Selector: "",
		Source:   "标志服务（同源 / 跨源两版查验的来源分歧点）",
		Why:      "原始标志不直接渲染；凡影响首屏的标志都必须先在服务端投影成 ui.cta.variant 这类视图键再下发。该原始叶子在跨源语料中差异 40 次，正是灰→蓝事故的根因，但被投影键隔离在 MustShip 集合之外。",
	},
	{
		Key: "ui.toast.message", Critical: false,
		Binding:  "#toast 瞬态提示（水合后由交互/异步事件产生）",
		Selector: `#toast`,
		Source:   "客户端通知事件",
		Why:      "初始无提示；水合后的提示出现是预期交互，不是首屏状态跳变。",
	},
	{
		Key: "ui.modal.open", Critical: false,
		Binding:  "弹窗开关（首屏初始关闭）",
		Selector: `#modal`,
		Source:   "客户端 UI 状态",
		Why:      "纯客户端瞬态 UI 状态，服务端首屏固定为关闭。",
	},
}

// CriticalKeys 返回 MustShip 集合的叶子路径（目录顺序）。
func CriticalKeys() []string {
	out := make([]string, 0, len(Catalog))
	for _, s := range Catalog {
		if s.Critical {
			out = append(out, s.Key)
		}
	}
	return out
}

// OutsideKeys 返回集合外状态叶子路径。
func OutsideKeys() []string {
	out := make([]string, 0, len(Catalog))
	for _, s := range Catalog {
		if !s.Critical {
			out = append(out, s.Key)
		}
	}
	return out
}

// SpecOf 按路径查目录项；未知键返回 false（按“集合外/无绑定”处理）。
func SpecOf(key string) (Spec, bool) {
	for _, s := range Catalog {
		if s.Key == key {
			return s, true
		}
	}
	return Spec{Key: key, Critical: false}, false
}

// IsCritical 判断叶子键是否属于必须下发集合。
func IsCritical(key string) bool {
	s, ok := SpecOf(key)
	return ok && s.Critical
}

// CriticalSubset 从完整状态中抽取 MustShip 集合对应的嵌套子树，
// 生成信封 Data。集合外的键一律不进入首屏信封。
func CriticalSubset(full map[string]any) map[string]any {
	out := map[string]any{}
	for _, key := range CriticalKeys() {
		if v, ok := GetPath(full, key); ok {
			SetPath(out, key, v)
		}
	}
	return out
}
