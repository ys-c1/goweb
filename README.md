# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/domain/` 热更子域清单：cookie 作用域与主机准入的唯一配置来源
- `internal/cookiex/` 会话 cookie 构造：host-only 与父域共享两版作用域
- `internal/auth/` 会话校验、滑动续期与子域清单准入的 HTTP 守卫
- `internal/bff/` 预算内并发聚合并允许部分失败
- `cmd/goweb/` 命令行演示

跨子域会话共享的完整论证见 `docs/session-cookie-scope.md`。

```
make test
go run ./cmd/goweb demo
```
