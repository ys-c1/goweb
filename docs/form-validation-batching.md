# 表单校验：全收集、分片返回与批大小可用区间

对应反馈：表单提交后只标红第一个错，用户改完再提交又被标红第二个，来回三次。
根因是校验返回结构的“每轮容量”太小：遇错即返时每轮只交付 1 条错误，
`E` 个错误就要 `E` 次提交。本文把提交次数与错误数摊开成表，证明全收集必须
改校验层返回结构，并给出分片批大小 `B` 的可用区间推导与本仓库的落地实现。

所有数字均由本仓库代码实测（`go run ./cmd/goweb demo` 与 `go test ./...`），
不是估算。

## 1. 提交次数 × 错误数：三种交付策略

设一次校验在同一份表单数据上共收集到 `E` 条错误，每轮提交的响应最多交付
`B` 条（批大小）。用户每轮修掉本片被标红的字段后重新提交，稳定顺序下
下一片按同一顺序浮出，则报错提交轮数为

```
R(E, B) = ceil(E / B)
```

注意这里数的是“带错误的提交轮”；最后一次全部通过的成功提交另计 1 次。

### 1.1 任务现场：E = 3（三个字段各一条错）

| 策略 | 批大小 B | 单次交付 | 报错提交轮数 R | demo 实测（每片 JSON 字节） |
|---|---:|---:|---:|---|
| 遇错即返（旧行为，等价 B=1） | 1 | 1 条 | **E = 3** | 三轮：168 B / 164 B / 177 B |
| 分片折中（默认自动 K=2） | 2 | 2 条 + 1 条 | **ceil(3/2) = 2** | 第一轮 248 B（2 条），第二轮 177 B（1 条） |
| 一次全收集全返 | 3 | 3 条 | **1（恒为一）** | 单片 341 B |

结论与反馈完全吻合：

- **遇错即返：提交次数等于错误数**——`R(E,1)=E`，所以 3 个错来回三次；
- **全收集：恒为一**——`R(E,E)=1`，一次提交把 3 条错全部标红；
- **分片：** `R(E,B)=ceil(E/B)`，是两者之间的折中，`E=3,K=2` 时取 `B=2`
  即可把三轮压成两轮。

### 1.2 放大样本：E = 6（`cmd/goweb demo` 的 6 字段表单）

| B | R = ceil(6/B) | 首片真实 JSON 体积 | 端到端修复循环实测 |
|---:|---:|---:|---|
| 1（遇错即返） | 6 | 168 B | 6 个报错轮，逐字段修复 |
| 2 | 3 | 270 B | — |
| **3（区间推荐）** | **2** | **350 B** | 2 个报错轮：3 条（350 B）+ 3 条（370 B） |
| 4 | 2 | 442 B | 同样 2 轮，但首片大 92 B |
| 5 | 2 | 541 B | 同样 2 轮，但首片大 191 B |
| 6（一次全返） | 1 | 636 B | 1 轮，响应体随错误数线性变大 |

这张表同时说明了两件事：

1. 全返把提交次数压到 1，但响应体从 168 B（1 条）涨到 636 B（6 条），
   近似 `S(B) ≈ H + B·c`，实测单条 `Error` JSON 为 83 B
   （`{"field":"email","label":"邮箱","rule":"email","message":"邮箱格式不正确"}`），
   含中文消息的实际边际成本约 80–102 B/条，外加约 90 B 的 `Batch` 信封；
2. 同样满足“不超过 K=2 次提交”的批大小有 `B=3,4,5,6` 四档；
   **最小的可行批 `B_lo=3` 体最小（350 B）、反馈最聚焦**，所以推荐取区间下界。

可执行的表与模型在 `internal/form`：`Rounds`、`RoundCurve`，
测试 `TestRoundsModel`、`TestSubmissionCountTable` 把上面的关系逐档断言。

## 2. 为什么只改前端文案救不了：必须改校验层返回结构

这是一个**返回结构的信息容量**问题，不是文案问题。

1. 前端（以及任何消费校验结果的 BFF/接口）只能渲染响应里实际携带的错误。
   旧入口 `form.Validate(...)` 的返回类型是 `map[string]string`：
   键是字段名，**每个字段至多承载一条消息**；循环里同一字段的多条逗号规则
   逐条套用、命中第一条就 `break`，其余规则错误在服务端被直接丢弃。
   demo 里单字段表单 `email="bad"` 的输出只有
   `map[email:邮箱格式不正确]` 就是这个结构的直接表现。
2. 修复循环的轮数由“每轮响应能携带几条错误”决定：容量为 `B` 时
   `R=ceil(E/B)`。旧结构的容量上界被类型锁死：严格遇错即返 `B=1` →
   `R=E`；本仓库现状的 map 形状允许跨字段各一条（`B≤字段数`），
   但同一字段的多条规则仍然坍缩成一条，且无法携带分片序号、总量、
   `has_more` 等元数据。
3. 要做到一次返回全部 `E` 条（`B=E`），或至少一次返回一个 `B` 条分片，
   **必须让校验层产出列表型结构并取消提前退出**——也就是改
   `internal/form` 的返回类型与收集循环。前端改措辞、改高亮样式、
   加重试提示，都不会增加响应的错误容量 `B`，提交轮数不变。

落地方式（向后兼容）：

- 新增 `form.Error{Field, Label, Rule, Message}` 与
  `form.ValidateAll(fields, in) []Error`：按“字段声明顺序 × 规则逗号顺序”
  跑完全部规则，**同字段多条规则失败也全部收集**（测试
  `TestValidateAllCollectsMultipleRulesPerField` 用 `age="abc"` 同时触发
  `int` 与 `len:1:2` 两条错误）；
- 保留 `form.Validate` 的旧签名与“每字段首条”语义，它现在是
  `ValidateAll` 的投影，既有测试 `TestFormCollectsAll` 与旧调用方不受影响；
- `api.App.Submit` 保持旧契约；新增 `api.App.SubmitBatched` 暴露
  结构化报告 `form.Report`（全量 `Errors`、本片 `Batch`、区间 `Plan`、
  实测 `BodyBytes`）。

## 3. 批大小的可用区间：下界由提交目标定，上界由响应体预算定

### 3.1 推导

**下界（提交次数目标）。** 设可接受的报错提交轮数上界为 `K`：

```
R(E,B) = ceil(E/B) ≤ K
⇔ E/B ≤ K
⇔ B ≥ ceil(E/K) =: B_lo
```

批太小就会突破提交次数目标——这是区间的下界。

**上界（响应体预算）。** 设单次错误响应体预算为 `W` 字节，响应信封固定
开销 `H`，单条错误的保守字节成本为 `c`，则

```
S(B) ≈ H + B·c ≤ W
⇔ B ≤ floor((W - H) / c) =: B_hi
```

批太大就会撑破响应体预算（全返的线性膨胀正是 `B=E` 时的极端情况）。

再与物理范围 `1 ≤ B ≤ E` 取交，**分片返回的可用区间为**

```
B ∈ [ B_lo, B_hi ] ∩ [1, E]
    = [ ceil(E/K),  min(E, floor((W-H)/c)) ]
```

区间非空当且仅当 `B_lo ≤ B_hi`。为空说明两组约束在当前参数下不可兼得，
只有三条出路：放宽提交目标（增大 `K`）、提高响应体预算（增大 `W`）、
或压缩单条错误体积（稳定字段码 + 短消息、不重复携带标签，降低 `c`）。

### 3.2 本仓库的实测落点

代码里有两份互为印证的实现：

- `form.IntervalBounds(E, K, W, H, c)`：上述解析公式（单测
  `TestIntervalBoundsFormula`，如 `E=10,K=3,W=1000,H=40,c=120`
  得 `[4,8]`）；
- `form.PlanBatch(PlanConfig{...})`：下界用公式，上界不做脆弱的中文长度
  估算，而是用真实 `[]Error` 逐档序列化 `Batch` 信封、按体积单调
  扫描出预算内最大 `B_hi`，并给出 `Preferred`、推荐档轮数与实测字节。

以 `E=6, K=2` 和上面的实测字节梯为例：

| 响应预算 W | 实测 B_hi | 可用区间 | 推荐 B（=B_lo） | 推荐片体积 | 轮数 |
|---:|---:|---|---:|---:|---:|
| 1024 B（`DefaultOptions`） | 6 | **[3, 6]** | 3 | 350 B | 2 |
| 500 B | 4（B=4→442，B=5→541 超） | [3, 4] | 3 | 350 B | 2 |
| 400 B | 3（B=3→350，B=4→442 超） | **[3, 3]** | 3 | 350 B | 2 |
| 167 B（小于单片 168 B） | 0 | **[3, 0] 空区间** | 0（退化为 B_hi） | — | 不可行，返回处置建议 |

空区间时 `Plan.Reason` 会明确写出差距，例如 demo 实测输出：

```
批大小区间为空：提交次数目标 K=2 要求 B≥3，而响应体预算 W=167 仅容纳 B≤0。
请放宽提交轮数目标（增大 K）、提高响应体预算（增大 W），
或压缩单条错误体积（稳定字段码 + 短消息、去除重复标签）
```

### 3.3 配置与运行时语义

`api.Options` 是参数唯一入口，新增三个旋钮（`api/api.go`）：

| 字段 | 默认 | 含义 |
|---|---|---|
| `ErrorBatchSize` | `0` | 稳定批大小 `B`；`>0` 显式指定（`1` 即旧遇错即返，`≥E` 即全返）；`0` 为自动，每次按当前全量错误规划并取 `Preferred=B_lo` |
| `ErrorMaxRounds` | `2` | 提交次数目标 `K`，决定 `B_lo=ceil(E/K)` |
| `ErrorBudgetBytes` | `1024` | 错误分片响应体预算 `W`，决定实测 `B_hi` |

**推荐用法**：在表单/形态确定后用 `form.PlanBatch` 按典型 `E` 算出区间，
把 `plan.Preferred` 一次性配进 `Options.ErrorBatchSize`，此后每轮使用同一
稳定批 `B`，修复循环的轮数严格等于 `ceil(E/B) ≤ K`——demo 中
`E=6,B=3` 的端到端循环实测恰好 2 个报错轮（测试
`TestPlannedStableBatchHitsRoundTarget` 还断言 `B=1` 恰好 6 轮）。

`ErrorBatchSize=0` 的自动模式按每次提交时的剩余错误数自适应取下界；
对任务现场的 `E=3,K=2` 它首轮选 `B=2`，端到端实测也是 2 个报错轮
（`TestSubmitBatchedAutoPlanCutsThreeRounds`）。

## 4. 用法

```go
// 校验层：一次收集全部结构化错误（同字段多规则也不丢）
all := form.ValidateAll(page.Forms, in) // []form.Error

// 划区间：E=6、目标至多 2 次提交、响应体预算 1024B
plan := form.PlanBatch(form.PlanConfig{
    TotalErrors:   len(all), // 6
    MaxRounds:     2,        // K
    BudgetBytes:   1024,     // W
    Errors:        all,      // 用于实测 B_hi
})
// plan.MinBatch=3 plan.MaxBatch=6 plan.Preferred=3 plan.Feasible=true

// 应用入口：把推荐批配成稳定 B（或 ErrorBatchSize: 0 走自动）
opt := api.DefaultOptions()
opt.ErrorBatchSize = plan.Preferred // 3
app, _ := api.New(opt, layout, partials)
report, fieldErrs, html, err := app.SubmitBatched(page, in, slots)
// report.Batch.Errors —— 本片要标红的错误（含 field/label/rule/message）
// report.Errors       —— 本次校验全量错误
// report.Plan         —— 区间与可行性
// report.BodyBytes    —— 本片 JSON 真实字节数（核对预算）
// fieldErrs           —— 本片 字段名->消息，可直接喂给既有渲染
```

分片 JSON 形态：

```json
{
  "index": 0, "batch_size": 3, "offset": 0, "count": 3,
  "total": 6, "has_more": true,
  "errors": [
    {"field": "email", "label": "邮箱", "rule": "email", "message": "邮箱格式不正确"}
  ]
}
```

## 5. 验证

- `make test`（`go vet ./...` + `go test ./...`）全部通过；
- 新增 `internal/form/form_test.go`（7 个测试）覆盖：全量有序收集、
  同字段多规则、旧 map 契约投影、分片拼接/边界/空片 JSON、轮数模型表、
  提交次数三策略摊开、解析区间公式、真实字节规划与空区间；
- 新增 `api/batch_test.go`（8 个测试）覆盖：三错误现场自动分片 3 轮→2 轮、
  `B=1` 复现 3 轮、全返 1 轮、`K=1` 自动全返、显式批大小、负批参数拒绝、
  旧 `Submit` 契约不变、`E=6,B=3` 稳定批恰好 2 轮 vs `B=1` 恰好 6 轮；
- `go test -race` 对 `internal/form` 与 `api` 通过；覆盖率
  `internal/form` 88.5%、`api` 92.7%；
- `go run ./cmd/goweb demo` 末尾打印完整曲线、区间、紧预算反例与
  四组端到端修复循环，数字即本文表格来源。

## 6. 改动文件

| 文件 | 改动 |
|---|---|
| `internal/form/form.go` | 新增 `Error`；`ValidateAll` 全量收集；`Validate` 改为其上的首条投影；规则执行拆为 `check` 返回规则名 |
| `internal/form/batch.go` | 新增 `Batch/Report`、`Shard/FirstBatch`、`Rounds/RoundCurve`、`IntervalBounds/PlanBatch` 区间规划与真实字节计量 |
| `internal/form/form_test.go` | 新增：模型、分片、区间、端到端数据的单元测试 |
| `api/api.go` | `Options` 新增 `ErrorBatchSize/ErrorMaxRounds/ErrorBudgetBytes` 与默认/校验/归一化；新增 `SubmitBatched`；导出 `Form*` 别名 |
| `api/batch_test.go` | 新增：经 `App` 的修复循环级测试 |
| `cmd/goweb/main.go` | demo 增加分片曲线、区间规划、紧预算反例与修复循环演示 |
| `README.md` | 补充分片能力与本文索引 |
| `docs/form-validation-batching.md` | 本文 |
