# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级、前端路由与菜单排序。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/route/` 路径匹配、参数解析、守卫链；`Rank` 按路径段数生成导航基线序
- `internal/menu/` 菜单树排序：父子约束写成偏序、业务权重写成目标，
  解出各兄弟层满足偏序的权重区间；区间归零的层转人工定序。
  设计与实测曲线见 [`docs/menu-ordering.md`](docs/menu-ordering.md)
- `cmd/goweb/` 命令行演示

```
make test
go run ./cmd/goweb demo     # 渲染 / 表单 / 会话 / BFF 聚合
go run ./cmd/goweb menu     # 菜单排序实测：旧段数序复现、权重区间与兄弟数衰减
go run ./cmd/goweb menu -json
```

菜单排序的核心结论：每条父子偏序约束对权重混合系数 λ 都是一个线性半直线
不等式，所有约束的交必为区间 `[Lo,Hi]` 而非一个点；兄弟越多约束越多，
可用宽度占比实测 100%→60%→40%→20%→0%，宽度为 0（点或矛盾）的层
只能靠 `Node.Manual` 人工定序。
