# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/draft/` 表单草稿暂存（按 会话+页面 键控，防御性拷贝）
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `cmd/goweb/` 命令行演示

## 校验规则

- 单字段（只依赖自身值）：`required` / `email` / `int` / `len:min:max` / `oneof:a|b`
- 跨字段（依赖其他字段）：`same:field`（两值一致）、`gt:field`（整数大于）

## 草稿恢复为什么必须重跑跨字段校验

提交路径（`App.Submit` → `form.Validate`）无条件跑全量规则；恢复路径
（`App.RestoreDraft` → `form.ValidateCross`）只重跑跨字段规则，集合恰好是
`form.IsCross` 判定为依赖其他字段的那部分。

单字段规则是只依赖自身值的纯函数：草稿存盘时对值 `v` 成立，恢复原样回填同一个
`v`，结论必然不变，重跑没有信息量。跨字段规则还依赖被引用字段，而该字段在用户
离开期间可能已被服务端改写——草稿自身没变，规则结论却可能翻转。恢复时先把服务端
权威值与草稿合并（服务端打底、草稿覆盖用户自己填的字段），再重跑跨字段规则，冲突
随错误表返回；不重跑，恢复路径就是一条绕过检查的校验后门。提交路径始终全量校验，
是独立于恢复路径的最后一道闸。

```
make test
go run ./cmd/goweb demo
```
