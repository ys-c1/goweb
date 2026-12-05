# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/route/` 路径匹配与守卫链（`ResolveOutcome` 区分命中/未匹配/拦截）
- `internal/fallback/` 三类可区分错误的兜底策略、按会话跳转计数与上限
- `cmd/goweb/` 命令行演示

## 兜底约定

兜底策略数等于可区分的错误类型数，三类各自有不同的文案与跳转目标：

| 类型 | 场景 | 默认目标 |
| --- | --- | --- |
| `expired` | 未匹配路由、链接失效 | `/` |
| `forbidden` | 守卫拦截、无权限 | `/login` |
| `network` | 下游失败或超时 | `/retry` |

同一会话的自动跳转合计上限由 `Options.MaxFallbackRedirects` 控制（默认 5）；到顶后
兜底页不再自动跳转，只保留人工入口。`Options.FallbackOverrides` 可按类型覆盖标题、文案
或目标（只填要改的字段），但三类目标必须互不相同，否则建应用时报错。

```
make test
go run ./cmd/goweb demo
```
