# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级、前端路由与守卫。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/route/` 路由匹配、`:param` 解析、守卫链；参数按段百分号编解码
  （含 `/` 的编号如 `SO/2026/0001` 必须 `BuildPath` 逐段编码，详见
  [`docs/order-path-encoding.md`](docs/order-path-encoding.md)）
- `internal/order/` 订单详情链路的故障审计实证：固定语料、旧算法复现、
  按段编解码对照、必须编码字段集合、SHA-256 缓存键与 HTTP 端到端
- `cmd/goweb/` 命令行演示（`demo` 骨架、`order-audit` 斜杠编号审计）

```
make test
go run ./cmd/goweb demo
go run ./cmd/goweb order-audit            # 生成 artifacts/order-audit/ 统计表与报告
go run ./cmd/goweb order-audit --json
```

`order-audit` 用 100 个固定订单（30 个订单号含斜杠，占比三成）复现：
修复前 30/30 必然错配、70/70 正常；按段编码修复后 100/100 往返还原；
缓存键切换为 SHA-256 定长摘要后 100 键零碰撞。产物见
`artifacts/order-audit/REPORT.md` 与 `broken-orders.csv`。
