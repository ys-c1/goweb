# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级、
SSR 缓存键，以及**发布后页面预热编排**（并发上限 / 让路 / 断点续做 / 热度排序 / 路由分组）。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/ssr/` 首屏状态序列化与缓存键、顺序预热 `Warm`
- `internal/route/` 前端路由、参数解析与守卫链（`ProtectedPatterns` 列出登录后路由）
- `internal/warmup/` 预热编排：`BuildPlan`（热度降序 + 路由分组分批）、
  `Runner`（有界并发、重试、`YieldPolicy` 给线上让路）、
  `Checkpoint`/`FileCheckpoint`（原子落盘、断点续做）、`DeriveBounds`（并发上下限公式）
- `internal/rendersim/` 渲染服务离散事件队列模型，用于核对并发端点与超时率
- `cmd/goweb/` 命令行演示
- `cmd/warmup/` 真实预热 CLI（清单驱动、HTTP 渲染、断点续跑）
- `cmd/warmupbench/` 并发上下限核对工具，产出 `artifacts/warmup-report.md` 与 `warmup-results.json`

```
make test
go run ./cmd/goweb demo

# 预热核对：复现不限量 19% 超时，扫描并发曲线，核对 [C_lo=3, C_hi=12] 两端
make warmup-bench

# 预热 CLI 演练（dry-run，两次运行验证断点续做）
make warmup-dry
go run ./cmd/warmup --manifest examples/warmup-pages.json \
  --render-url http://127.0.0.1:8080/render --concurrency 5 \
  --traffic-url http://127.0.0.1:8080/metrics/online-inflight \
  --yield-watermark 8 --checkpoint build/warmup-checkpoint.json
```

核对结论（标定剖面 N=300、W=5、s=0.2s、λ=9/s、排队截止 1s、SLO 1%）：
事故版不限量线上超时 19.3%（107/554，多种子均值 17.8%，对齐事故实测一成九）；
**预热并发区间 [3, 12]、推荐 C=5**，两端核对预热耗时 23.2s / 20.1s（SLA 30s），
线上超时率均为 0；突增场景下让路可把 2.66% 超时拉回 0。详见 `artifacts/warmup-report.md`。
