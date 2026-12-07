# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/route/` 前端路由：路径匹配、参数解析、守卫链、路由表版本与指纹
- `internal/ssr/` 首屏状态序列化、**含构建号/路由版本/设备档位的版本化缓存键**、
  设备档位裁剪、带版本索引的缓存、失效+预热发布编排
- `internal/cacheaudit/` 缓存版本化对照实验（35% 旧文案复现、键集合、耗时核对）
- `cmd/goweb/` 命令行演示与审计

```
make test
go run ./cmd/goweb demo
make audit          # = go run ./cmd/goweb cache-audit，产物在 artifacts/cache-version/
make bench          # ssr 缓存键/命中/裁剪基准
```

## SSR 缓存版本化（构建号 + 路由版本 + 设备档位）

事故：按钮仍是上一版文案——旧缓存键只有 `路径 + 状态摘要`（`ssr.CacheKey`，
保留为 v1 对照），发布新构建后键不变，旧构建渲染的 HTML 被持续命中；
且键里没有路由版本（SPA 路由也会换）与设备档位（同一份状态不能全端通用）。

生产键 `ssr.Key(KeySpec)`：

```
ssr:v2:b<构建号>:r<路由版本>:d<mobile|tablet|desktop>:p<路径摘要12>:h<裁剪后状态摘要16>
```

- 构建号/路由版本/档位以明文入键，可按前缀圈定失效集合
  （`ssr.BuildKeyPrefix(build)`，Redis `SCAN MATCH ssr:v2:b<build>:*`）；
- 状态先经 `Profile.Trim` 按档位裁剪（手机砍 graph/map/audit 重区块并截断列表，
  平板丢 map 并截断，桌面全量）再摘要；
- `ssr.Cache` 维护构建号/路由版本反查索引，`InvalidateRelease(from)` 精确返回
  必须随发布失效的键集合；
- `ssr.Rollout.Deploy` 的顺序是 **预热新版本键 → 切换版本指针 → 失效旧键集合**，
  预热与失效同一次发布完成，避免“先失效、预热未完成”的冷首屏窗口。

对照实验与量化核对（固定种子，全部走生产代码）：

```
go run ./cmd/goweb cache-audit
```

产出 `artifacts/cache-version/metrics.json`、`stale-events.csv`（旧方案 7001 条
旧文案命中事件）、`two-versions.csv`（8 路由 × 3 档新旧键摊开）、`key-set.txt`
（实际失效的 24 个旧键与预热的 27 个新键清单）、`bench.txt`（基准）。
完整结论见 `artifacts/cache-version-report.md`，设计说明见 `docs/ssr-cache-version.md`。
