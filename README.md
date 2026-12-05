# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验：`ValidateAll` 一次收集全部结构化错误（含同字段多条规则），`Shard` 分片交付，`PlanBatch` 按提交次数目标与响应体预算划出批大小区间
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/route/` 前端路由：路径匹配、参数解析与守卫链
- `cmd/goweb/` 命令行演示

```
make test
go run ./cmd/goweb demo
```

## 表单错误分片

遇错即返（每轮 1 条）时，`E` 个错误需要 `E` 次提交；一次全收集全返恒为 1 次，
但响应体随 `E` 线性变大。分片以批大小 `B` 折中：报错轮数 `R=ceil(E/B)`，
可用区间由两端约束夹出：

```
B_lo = ceil(E/K)                 // 下界：提交次数目标 K
B_hi = min(E, floor((W-H)/c))    // 上界：响应体预算 W（代码按真实 JSON 实测）
B ∈ [B_lo, B_hi]
```

`api.Options` 的 `ErrorBatchSize`（`0` 自动取推荐下界）、`ErrorMaxRounds`（默认 2）、
`ErrorBudgetBytes`（默认 1024）是三个旋钮；`App.SubmitBatched` 返回全量错误、
本片分片与区间规划。推导、实测数字与三错误现场的三轮→两轮验证见
[`docs/form-validation-batching.md`](docs/form-validation-batching.md)，
demo 末尾会打印完整曲线与修复循环。
