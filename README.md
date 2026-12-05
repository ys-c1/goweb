# goweb

全栈方向骨架：布局与插槽渲染、插槽必填/选填契约、表单校验、服务端会话、BFF 并发聚合与降级。

- `api/` 对外入口，`Options` 是参数声明处；插槽契约走 `NewSlotSpec` + `NewWithSlots` + `RenderChecked`
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽；`SlotNames` 解析布局占位）
- `internal/slot/` 插槽声明契约：必填/选填分开声明、缺省分类核对、带区块名的告警与必填报错、缺省统计
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `cmd/goweb/` 命令行演示（`demo` 末尾有插槽契约复盘）

```
make test
go run ./cmd/goweb demo
```

## 插槽缺省为什么必须分必填与选填

布局里的 `{{slot:name}}` 没拿到内容时，模板引擎只渲染空白：不报错、不告警，
于是“这个区块本该有内容却漏供了”和“这个区块本来就允许为空”在页面上完全同形。
事故里设计认为首页少了一块**推荐位**，开发认为模板里没写，两人对着代码找了很久。

把首屏信息架构（IA）的区块逐个声明成 `slot.Slot`，用 `Required` 分开两类后再统计缺省：
静默空白只会落在**必填插槽**上（复盘样本 10 起缺省中必填 4 起，约四成）；
选填插槽的空白才是预期。由此定出的必填插槽集合，大小恰好等于首屏 IA 里不可缺的区块数。

`internal/slot` 的契约规则：

- **声明**：`Slot{Name, Label, Required}`。`Name` 是模板占位名（如 `recommend`），
  `Label` 是区块名（如 `推荐位`）——所有告警与报错都带 `Label`，改版核对不用再人肉比对截图。
  `slot.New(...)` 校验名称/区块名非空、插槽名不重复。
- **核对**：`Spec.Audit(slots)` 把每个插槽分成 `StateFilled`（有可见内容）、
  `StateAbsent`（键不存在，没提供）、`StateEmpty`（键在但全是空白，提供了空内容），
  一次收集全部缺省，风格与表单全量校验一致。
- **必填缺失必须报错**：`App.RenderChecked` 遇到 `MissingRequired` 时不产出 HTML，
  返回 `*slot.MissingRequiredError`（`errors.Is(err, api.ErrSlotMissing)` 为 true），
  文案逐个列出区块名，例如
  `必填插槽缺失：1 个必填插槽缺省：「推荐位」(recommend) …`。
- **选填空白是预期**：只缺选填时正常渲染空白标签，同时返回 `[]slot.Warning`，
  每条文案带区块名，例如 `选填插槽缺省：区块「侧边栏榜单」(slot=aside) 未提供，按预期渲染空白`。
- **声明与模板双向绑定**：`NewWithSlots` 构造时用 `tmpl.SlotNames(layout)` 核对占位——
  声明了区块但布局没有 `{{slot:name}}`（“模板里没写”）、或布局有占位却没声明，
  都在启动期返回带区块名的错误。
- **缺省统计**：`Report.Stats()` 与 `slot.AggregateStats(...)` 汇总多场渲染的
  未提供/空白/必填/选填计数，`Stats.RequiredMissingShare()` 给出必填缺省占比。

不带契约的旧入口 `api.New` + `Render`/`Submit` 行为不变（缺插槽仍渲染空白），
现有调用与测试不受影响；新页面建议一律走 `NewWithSlots` + `RenderChecked`。

最小用法：

```go
spec, _ := api.NewSlotSpec(
    api.Slot{Name: "header", Label: "站点头部", Required: true},
    api.Slot{Name: "recommend", Label: "推荐位", Required: true}, // 首屏不可缺
    api.Slot{Name: "aside", Label: "侧边栏榜单", Required: false}, // 允许留空
)
app, _ := api.NewWithSlots(api.DefaultOptions(), layout, partials, spec)

html, warnings, err := app.RenderChecked(page, map[string]string{
    "header": "<header>…</header>",
    "recommend": "<ul>…推荐…</ul>",
    // aside 可以不给：渲染空白，warnings 里有一条带「侧边栏榜单」的告警
})
// err 非空且 errors.Is(err, api.ErrSlotMissing)：必填区块缺失（错误带区块名）
```

`go run ./cmd/goweb demo` 末尾的“插槽契约”段落用 7 个渲染现场复现了
“必填 4 起 / 选填 6 起（必填占 40%）”的统计，并依次演示：推荐位缺失报错、
补齐后正常渲染、仅选填缺省带名告警、旧入口静默空白对照、模板缺占位的启动期报错。
