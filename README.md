# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/route/` 路由匹配与守卫链：守卫 panic 时兜底渲染与错误上报同生同死
- `cmd/goweb/` 命令行演示

## 守卫失败策略（白屏事故约定）

守卫抛异常被框架吞掉会导致整页不渲染且无任何报错。守卫链按两类处置：

- **Critical（默认）**：登录态、权限、参数校验等影响首屏渲染的守卫。panic 时 recover
  兜底并拦截渲染（交上层渲染兜底页），同时必须经 `Reporter` 上报，二者写在同一执行路径上。
- **Soft（`GuardKind(Soft, ...)`）**：埋点、日志、实验曝光等旁路守卫，失败不影响首屏。
  可豁免兜底——panic 后跳过该守卫继续渲染，但上报不可豁免。

`New(reporter)` 强制传入上报出口；reporter 为 nil 时守卫 panic 会返回 `ErrNoReporter`，
不允许静默兜底。`Router.Audit(path)` 用探针守卫实证统计兜底/上报覆盖，输出：

- `MustFallbackAndReport`：必须兜底且必须上报的 Critical 守卫集合
- `Exempt`：可豁免兜底的 Soft 守卫集合（豁免条件：失败不影响首屏渲染）
- `Silent`：走了兜底却没上报的守卫数，健康系统必须恒为 0

```
make test
go run ./cmd/goweb demo
```
