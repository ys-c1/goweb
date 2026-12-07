# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级、客户端操作合并与首屏缓存分区。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/merge/` 客户端操作合并：按 `ClientTS/ClientSeq` 排序、识别落库、丢弃过期
- `internal/routecache/` 首屏缓存按路由分区，缓存键带路由前缀
- `internal/mergesim/` 时间字段消融核对（复用真实合并代码）
- `cmd/goweb/` 命令行演示
- `cmd/mergesim/` 消融核对命令，产物在 `artifacts/merge/`

```
make test
go run ./cmd/goweb demo
go run ./cmd/mergesim     # 回退占比与逐字段消融
```

合并时间字段与首屏缓存分区规范见 [`docs/merge.md`](docs/merge.md)，
核对数字与逐字段对照见 [`artifacts/merge-report.md`](artifacts/merge-report.md)。
