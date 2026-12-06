# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级、
以及 **SSR 首屏水合状态同源（版本化内联状态 + 降级重取）**。

- `api/` 对外入口，`Options` 是参数声明处；`api/boot.go` 把首屏关键状态注入页面，`api/server.go` 提供 HTTP 路由
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/route/` 前端路由匹配、参数解析与守卫链
- `internal/boot/` 水合同源核心：必下发状态目录、版本化信封、差异核对、降级决策与浏览器运行时
- `cmd/goweb/` 命令行演示（`demo`）与 HTTP 服务（`serve`）
- `cmd/auditor/` 首屏状态查验器，产出 `artifacts/hydration-audit.{json,md}`
- `scripts/browser-check.mjs` 零依赖 CDP 真浏览器核验脚本（需本机 Chrome）

```
make test                 # go vet + go test（node 存在时会顺带真实执行 boot.js 的 8 个运行时用例）
go run ./cmd/goweb demo   # 原有链路演示 + boot 信封往返 + 40% 闪烁查验摘要
go run ./cmd/auditor     # 重新生成 artifacts/hydration-audit.md / .json
go run ./cmd/goweb serve  # 启动 http://127.0.0.1:8080
```

## 水合闪烁与状态同源

事故现象：首屏按钮由服务端状态源渲染为灰色（`btn--gray`），水合后客户端改用
自有状态源（跨源标志服务 / 本地存储）把按钮染成蓝色（`btn--blue`），用户看到一次闪烁。
同源（50 样本）与不同源（50 样本）两版确定性查验复现：**闪烁 40/100 = 40%**，
且全部来自单一关键绑定 `ui.cta.variant`；集合外状态共 154 次水合差异，均无首屏绑定。
完整划分与逐键次数见 [`artifacts/hydration-audit.md`](artifacts/hydration-audit.md)。

修复契约（`internal/boot`）：

1. **划出必须随首屏下发的状态集合（MustShip，8 个叶子）**：
   `route.path`、`route.params`、`session.authenticated`、`session.user`、
   `ui.theme`、`ui.cta.variant`、`form.signup.values`、`form.signup.errors`。
   它们直接决定首屏 DOM/CSS，由服务端权威投影后写入信封；集合外的
   埋点/性能指标、BFF 异步订单数、购物车角标、原始标志包、瞬态 UI 不内联。
2. **状态序列化进页面**：`<script id="__BOOT_STATE__" type="application/json">`
   内联 `Envelope{v:1, schema:"goweb.boot/v1", data:{...}}`，不允许客户端再请求一遍首屏状态；
   按钮 class 与信封值由同一个纯投影 `boot.CTAClass` 生成，构造上不可能不一致。
3. **版本号门控**：信封最外层带 `v`；老客户端读到不认识的版本（如 `v:99`）或损坏/缺结构，
   按不可读处理。
4. **降级重取一次**：`internal/boot/static/boot.js` 解析失败即向同源
   `GET /api/boot-state` 重取恰好一次；重取仍不可读则保留服务端首屏 DOM，不循环重试。
   Go 侧同构决策见 `boot.PlanHydration`，HTTP 端点见 `api.Server`。

人工核验：

```
go run ./cmd/goweb serve :18080
curl -s --noproxy '*' http://127.0.0.1:18080/ | grep -o 'id="__BOOT_STATE__"'
curl -s --noproxy '*' 'http://127.0.0.1:18080/?variant=gray' | grep -o 'btn btn--gray'
curl -s --noproxy '*' 'http://127.0.0.1:18080/?bootfault=version'   # 内联 v99，boot.js 会重取 /api/boot-state
```

真实 Chromium（CDP）核验结果见 `artifacts/browser-check.json` 与
`artifacts/cta-blue.png`、`artifacts/cta-gray.png`；汇总见 `artifacts/verification.md`。
