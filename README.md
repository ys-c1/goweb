# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级。

- `api/` 对外入口，`Options` 是参数声明处；`api/order_http.go` 是下单幂等 HTTP 链路
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误（含 `phone`）
- `internal/session/` 带 TTL 的会话表（含会话 Data 槽，锚定下单令牌）
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/route/` 前端路由匹配、参数解析与守卫链
- `internal/idempotency/` 幂等键构造、请求体指纹与原子 TTL 去重存储
- `internal/order/` 下单服务：校验 → 幂等键 → 原子抢占 → 建单 → 回放
- `internal/idemsim/` 重复订单与键字段消融的蒙特卡洛核对（复用真实幂等代码）
- `cmd/goweb/` 命令行演示（`demo`）与下单幂等 HTTP 服务（`serve [addr]`）
- `cmd/idemsim/` 消融核对命令，产物在 `artifacts/idempotency/`

```
make test
go run ./cmd/goweb demo
go run ./cmd/goweb serve :18080          # 然后 GET /login?user=ann -> /orders/new
go run ./cmd/idemsim                    # 生成 artifacts/idempotency/{metrics.json,ablation-table.md}
```

重复提交/幂等键字段的完整分析与消融数字见
[`artifacts/idempotency-report.md`](artifacts/idempotency-report.md) 与
[`docs/idempotency.md`](docs/idempotency.md)；真实 HTTP 双击/并发留痕见
[`artifacts/idempotency/live-curl.txt`](artifacts/idempotency/live-curl.txt)。
