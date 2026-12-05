package menu

// DemoNodes 还原反馈中的真实菜单场景：
//
//	旧 route.Rank 只按路径斜杠段数排序时，单段路径的“结果设置”
//	(/result-setting) 会排在两段路径的“首页”(/home/index) 之前；
//	菜单树同时包含多级父子层，其中“报表中心”层兄弟多达 5 个且
//	路径段数与父子层级不一致（如 /export 直接挂在 /report-center 下），
//	权重区间退化为点，按反馈结论转人工定序。
//
// 权重是运营给出的业务目标（越大越靠前）；Manual 是零宽度层的人工位次。
func DemoNodes() []Node {
	return []Node{
		// 根层：首页业务权重最高，但路径段数最多（2 段），正是旧排序的受害者。
		{ID: "home", Label: "首页", Path: "/home/index", Parent: "", Weight: 1.00},
		{ID: "result", Label: "结果设置", Path: "/result-setting", Parent: "", Weight: 0.80},
		{ID: "rr", Label: "结果规则", Path: "/result-setting/rule", Parent: "result", Weight: 0.70},

		{ID: "dash", Label: "数据看板", Path: "/dashboard", Parent: "", Weight: 0.70},
		{ID: "dr", Label: "实时结果", Path: "/dashboard/realtime", Parent: "dash", Weight: 0.90},
		{ID: "dh", Label: "历史结果", Path: "/dashboard/history", Parent: "dash", Weight: 0.60},

		// 报表中心：5 个兄弟，路径结构与层级错位，区间宽度为 0，全部人工定序。
		{ID: "report", Label: "报表中心", Path: "/report-center", Parent: "", Weight: 0.60},
		{ID: "rp_ov", Label: "总览报表", Path: "/report/overview", Parent: "report", Weight: 0.90, Manual: 1},
		{ID: "rp_dt", Label: "明细报表", Path: "/report/detail", Parent: "report", Weight: 0.70, Manual: 2},
		{ID: "rp_ex", Label: "导出配置", Path: "/export", Parent: "report", Weight: 0.95, Manual: 3},
		{ID: "rp_sh", Label: "分享设置", Path: "/share", Parent: "report", Weight: 0.10, Manual: 4},
		{ID: "rp_ar", Label: "归档规则", Path: "/report/archive", Parent: "report", Weight: 0.20, Manual: 5},

		{ID: "system", Label: "系统管理", Path: "/system", Parent: "", Weight: 0.50},
		{ID: "su", Label: "用户管理", Path: "/system/users", Parent: "system", Weight: 0.90},
		{ID: "sr", Label: "角色权限", Path: "/system/roles", Parent: "system", Weight: 0.80},
		{ID: "sm", Label: "菜单配置", Path: "/system/menus", Parent: "system", Weight: 0.40},
	}
}

// Demo 构建演示菜单；数据非法时返回错误（演示数据本身应始终合法）。
func Demo() (*Menu, error) { return New(DemoNodes()) }
