# 首屏骨架屏、延迟区间与优先级渲染

对应反馈：首屏数据未回来时整页全空，用户以为加载失败而反复刷新；没有骨架屏，
也没有空状态提示。有骨架/无骨架两版对照中，**无骨架版误判失败占比 29%（两成九）**。
但骨架一出现用户就开始计时，数据稍慢反而显得更慢——两个效应方向相反。
本文给出骨架显示延迟 `d` 的可证明上界、推荐取值区间、两端差值核对，
以及尺寸防跳动与按区块优先级渲染的实现。

## 1. 延迟区间：模型与证明

### 1.1 到达时间分布

关键首屏区块（决定“页面是否有内容”的那块）的真实到达时间取移位指数：

```
T = L + E,  L = 60ms,  E ~ Exp(θ),  θ = 240ms
E[T] = L + θ = 300ms        # 与 api.Options.BudgetMS 默认 300 对齐
P(T > t) = exp(-(t-L)/θ)   (t ≥ L)
```

参数是显式假设，全部集中在 `skeleton.DefaultDelayParams()`，可改参重算。

### 1.2 误判失败率 M(d)（锚定 29%）

把“用户判定加载失败并刷新”建模为竞争风险：

- 空白期（骨架出现前）放弃 hazard 为 `λ_b`（/ms）；
- 骨架出现后，结构与进度信号安抚了不确定性，hazard 降为 `λ_s = λ_b / R`，默认 `R = 4`；
- 骨架在延迟 `d` 出现，且仅当 `T > d` 时才真正出现（`T ≤ d` 时内容先到，骨架永不显示）。

给定 `T = t` 的条件误判概率：

```
t ≤ d :  m(t,d) = 1 − exp(−λ_b t)
t > d :  m(t,d) = 1 − exp(−λ_b d − λ_s (t−d))
M(d) = E_T[m(T,d)]
```

无骨架版对应 `d → ∞`：

```
M(∞) = 1 − E[e^{−λ_b T}] = 1 − e^{−λ_b L}/(1 + λ_b θ) = 0.29
```

`λ_b` 由题目锚点 **二分反解**（`skeleton.DelayModel.CalibrateLambda`）：

```
λ_b ≈ 0.001271 /ms   （空白期平均放弃时刻 ≈ 787ms）
λ_s = λ_b / 4 ≈ 0.000318 /ms
```

### 1.3 感知时长 P(d) 与可证明上界

主观感知时长（毫秒等价）由三段构成：

```
p(t,d) = t
       + α·(t − d)^+              # 骨架在场期间“开始计时”的主观拉长，α = 0.5
       + β·min(d,t)^2             # 空白死等的凸性挫败，β = 0.001 /ms
P(d) = E_T[p(T,d)]
```

- 第二项刻画反馈说的“骨架一出现用户就开始计时，数据稍慢反而显得更慢”；
- 第三项刻画长时间全空的挫败（二次凸增长，短等待可忽略：`β·60² ≈ 3.6ms`）。

对 `d ≥ L` 求期望并求导（用到 `E[(T−d)^+] = θ·P(T>d)` 与
`d/dd E[min(d,T)²] = 2d·P(T>d)`）：

```
P′(d) = (2β d − α) · P(T > d)
```

尾概率 `P(T>d) > 0`（指数尾），所以导数符号**只由 `2βd − α` 决定**，存在唯一转折点：

```
d* = α / (2β) = 0.5 / (2 × 0.001) = 250ms
```

- `d < d*`：`P′ < 0`，延迟越晚（骨架越短地覆盖计时段）感知越短；
- `d = d*`：`P` 取全局最小；
- `d > d*`：`P′ > 0`，**超过 250ms 感知时长开始单调恶化**——这就是题目要求的上界。

`d = 0`（立即出骨架）时 `P(0) = (1+α)E[T] = 450.0ms`，甚至略高于无骨架基线
`P(∞) = E[T + βT²] = 447.6ms`：过早骨架的计时惩罚会反向，印证“不是越早越好”。

### 1.4 取值区间与两端差值

下界取感知“瞬时响应”阈值 `τ0 = 100ms`（<100ms 的响应被知觉为即时，不应出现骨架，
否则闪骨架并提前启动计时）；该阈值下约 15.4% 的快加载（`T ≤ 100`）直接跳过骨架。

**推荐区间：`d ∈ [100ms, 250ms]`**

| 端点 | d | 误判率 M(d) |  vs 无骨架 29% | 感知 P(d) | vs 无骨架 447.6ms |
|---|---:|---:|---:|---:|---:|
| 下端（防闪 floor） | 100ms | **16.86%** | −12.14pp | **411.0ms** | −8.17% |
| 上端（转折上界 d*） | 250ms | **23.63%** | −5.37pp | **395.4ms** | −11.66% |
| 无骨架基线 | ∞ | 29.00% | — | 447.6ms | — |

**两端差值（上端 − 下端）**：

```
ΔM = M(250) − M(100) = +6.77 个百分点
ΔP = P(250) − P(100) = −15.6ms  (−3.80%)
```

区间内两指标方向相反：把延迟从 100 推到 250，误判率上升 6.77pp
（骨架安抚来得晚），感知时长却下降 15.6ms（上端恰为 P 最优点）。
生产默认取区间内 **150ms**（`skeleton.DefaultDelayMS`；按
“`P(d) ≤ P_min·(1+2%)` 的最小 d”规则求得模型推荐点 ≈137ms，工程取整 150）。

> 模型参数是可替换的显式假设；`go run ./cmd/skelsim` 会用同一套 Go 公式重算全部数字，
> 并用固定种子（20261208）N=100000 的移位指数抽样做交叉验证
> （实测最大偏差 `|ΔM|=0.00041`、`|ΔP|=1.64ms`）。R∈{2,4,8} 敏感性下
> “区间内 M 随 d 上升”的方向不变（ΔM = +4.22/+6.77/+8.19pp）。

## 2. 骨架尺寸与真实内容同盒（防二次跳动）

`skeleton.Geom{Real, Skel Box, Bars}` 是每个区块的尺寸契约：

- 渲染骨架时根容器按 `Geom.Skel.Height` 固定预留盒高（section 上还有
  `min-height`），真实内容使用同一套 CSS 尺寸类（导航 64、主视觉 260、
  统计卡 128、列表行 72×5+间距=408、推荐卡 208、活动空态 160、页脚 88）；
- `CheckGeom` 核对：高度差 > 8px 容差、CLS 代理分
  `ShiftScore = |ΔH|/视口高(800) (+|ΔW|/视口宽)` 超过 0.1（Web Vitals 良好上界）、
  占位条越界，均返回问题；`Spec.ValidateGeometry` 一次聚合全部错误；
- 内置 7 个区块核对结果全部 `高度差=0、跳动分=0`；
  测试还用“骨架 80px / 真实 200px”的反例断言检查器能抓到 0.15 的跳动分。

真实浏览器两帧截图（`artifacts/skeleton-delay/page-ssr-skeleton.png` 与
`page-ssr-final.png`）中，feed/recommend 替换前后后续区块的纵向位置一致。

## 3. 按区块优先级渲染，不等整页数据

- `Block.Priority` 分层：`nav=100 > hero=90 > stats=80 > feed=70 >
  recommend=40 > activity=30 > footer=10`；`Spec.Ordered()` 稳定排序，
  同层保持声明顺序；`Tiers()` 给出分批。
- `api.SkelHandler` 的 `GET /` 是**流式优先级渲染**：先写文档头（样式+运行时）
  并 `Flush`（实测 TTFB ≈ 1–2ms），随后所有区块并发取数、各带独立预算；
  写出端有“顺序门”——严格按优先级下标落字节，每个区块 settle（成功/出错/超时）
  后立即 `RenderSection` + `Flush`。预算内返回的高优先级区块直出真实内容
  （演示中 nav/hero/stats/activity/footer 在 300ms 预算内就绪），
  超时的 feed(480ms)/recommend(700ms) 只降级为自己的同盒骨架。
- 慢区块随后由 `internal/skeleton/static/firstscreen.js` 经
  `GET /blocks/{name}` 拉片段原地替换；片段失败返回 200 + 区块级错误兜底
  （`role="alert"` + `data-error-kind` + 重试按钮，事件委托绑定）。
- 四态分明：`StateLoading`（骨架）/ `StateReady`（内容）/
  `StateEmpty`（`EmptyStateHTML`：图标+标题+说明+主动作）/
  `StateError`（`ErrorStateHTML`：类型文案+重试；not_found 不给重试）。
- `/?mode=csr` 提供纯客户端门控模式：首屏只输出同盒预留容器与
  `<template data-skel-template>`，JS 的 `shouldShowSkeleton({delayMS,elapsedMS,ready})`
  与 Go `Gate.Show` 同口径——未到 d 不显示、数据先到则骨架永不出现。

## 4. 复现与验证

```bash
make test        # go vet + go test -count=1（含 Node 执行 firstscreen.test.mjs）
make js-test     # 6 个运行时决策用例
make skel-sim    # 重新生成 artifacts/skeleton-delay/ 全部机器产物
make skel-web    # 启动 :18090 演示
```

真实浏览器（CDP，零依赖脚本 `scripts/skeleton-browser-check.mjs`）最近一次：
**16/16 检查通过、0 console error / 0 页面异常**，覆盖 SSR 早帧 8 个骨架、
晚帧 0 骨架且 5 行列表/3 张推荐卡/空状态就位、优先级顺序、片段请求、
CSR 门控注入与替换；证据在 `artifacts/skeleton-delay/browser-check.json`、
`page-*.png`、`live-curl.txt`。

> 本机缓存的 chrome-headless-shell 缺 `libnspr4/libnss3/libnssutil3`，
> 用 `apt-get download libnspr4 libnss3 && dpkg-deb -x` 解包到
> `/tmp/chromelibs/root` 并 `LD_LIBRARY_PATH=...` 后即可运行。
