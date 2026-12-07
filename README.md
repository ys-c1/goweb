# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级，
以及首屏状态裁剪（按端/屏分档、压缩内联、枚举按需取）。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/ssr/` 首屏状态序列化、flate+base64 压缩内联、缓存键与预热
- `internal/tier/` 端（web/mini）× 屏（large/small）档位与内联预算
- `internal/state/` 按首屏可见范围裁剪字段集合，逐档压缩到预算内
- `internal/catalog/` 演示用商品表与只在下拉框用到的枚举
- `cmd/goweb/` 命令行演示

```
make test
go run ./cmd/goweb demo
go run ./cmd/goweb trim          # 全量 vs 按需并排对照（默认 3000 件）
```
