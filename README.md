# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级，
以及首屏骨架屏 / 空状态 / 按区块优先级的流式渲染。

- `api/` 对外入口，`Options` 是参数声明处；`api/skel.go` 是首屏骨架 HTTP 处理器
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/skeleton/` 首屏区块契约：优先级排序、同盒骨架尺寸与 CLS 核对、
  四态（加载/空/就绪/错误）组件、延迟区间模型 `DelayModel`、浏览器运行时 `static/firstscreen.js`
- `internal/skelsim/` 骨架显示延迟 d 的权衡核对器（解析模型 + 固定种子蒙特卡洛交叉验证），
  机器生成区间表 / JSON / CSV / SVG
- `cmd/goweb/` 命令行演示；`cmd/skelweb/` 首屏骨架演示服务器；`cmd/skelsim/` 核对器
- `scripts/skeleton-browser-check.mjs` 零依赖 CDP 真实浏览器核验

```
make test            # go vet + go test -count=1（有 node 时连带执行 firstscreen.js 的 6 个运行时用例）
make js-test         # 仅跑 node --test internal/skeleton/static/firstscreen.test.mjs
make skel-sim        # 生成 artifacts/skeleton-delay/ 下的核对产物
make skel-web        # 启动演示服务器 http://127.0.0.1:18090/
go run ./cmd/goweb demo
```

## 首屏骨架：延迟区间结论

反馈锚点：无骨架版“误判失败”占比 **29%（两成九）**。`skelsim` 用
`T = 60ms + Exp(240ms)`（均值 300ms，对齐 BFF 默认预算）与分段 hazard /
感知时长模型求解，得到骨架显示延迟的推荐取值区间：

- **区间 `d ∈ [100ms, 250ms]`**：下界 100ms 是感知“瞬时响应”阈值（更快的加载不闪骨架）；
  上界 250ms 是感知时长的可证明转折点 `d* = α/(2β) = 0.5/(2×0.001)`，
  由 `P'(d) = (2βd−α)·P(T>d)` 符号唯一确定——超过 250ms 感知时长开始恶化。
- **区间两端差值（上端 250 − 下端 100）**：误判率 `M` 由 16.86% 升到 23.63%，
  **ΔM = +6.77 个百分点**；感知时长 `P` 由 411.0ms 降到 395.4ms，**ΔP = −15.6ms**
  （上界即 P 最优点）。两指标方向相反；两端相对无骨架基线（29% / 447.6ms）均改善。
- 工程默认门延迟取区间内 **150ms**（模型规则推荐点 ≈137ms）。

完整推导、扫掠表、R 敏感性、蒙特卡洛核对与 7 个区块的尺寸/CLS 核对见
`artifacts/skeleton-delay/interval-table.md` 与 `docs/skeleton-first-screen.md`；
权衡图见 `artifacts/skeleton-delay/delay-curve.svg`（及光栅版 `.png`）。

## 尺寸与渲染顺序

- 每个区块声明 `Geom{Real, Skel}` 盒尺寸，骨架根按 `Skel.Height` 预留同盒空间；
  `CheckGeom` 量化高度差与 CLS 代理分 `|ΔH|/视口高`，超过 8px 容差或 0.1 即报错。
  内置 7 个首页区块全部高度差 0、跳动分 0。
- 区块带 `Priority`（nav 100 > hero 90 > stats 80 > feed 70 > recommend 40 >
  activity 30 > footer 10），`Spec.Ordered()` 稳定排序；HTTP 处理器先刷文档头，
  再按优先级顺序逐区块产出并 `Flush`，每个区块有独立预算，超时只降级为自己的骨架，
  不等整页数据。慢区块随后由 `firstscreen.js` 经 `/blocks/{name}` 片段原地替换。

## 浏览器核验

`make skel-web` 后，用缓存的 chrome-headless-shell 开 CDP（缺 libnspr/libnss3
时可 `apt-get download libnspr4 libnss3` 解包并设 `LD_LIBRARY_PATH`），再 `make browser-check`。
最近一次结果：**16/16 检查通过、0 console error / 0 页面异常**，
证据见 `artifacts/skeleton-delay/browser-check.json` 与 `page-*.png`；
curl 时序见 `artifacts/skeleton-delay/live-curl.txt`（首页 TTFB ≈ 1–2ms，总流式 ≈ 302ms）。
