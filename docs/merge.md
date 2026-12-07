# 合并时间字段规范与首屏缓存分区

对应事故：页面在打开后约三秒才拿到首屏状态，合并按到达顺序取值，服务端快照后到，
把本机刚打的字盖回旧值，输入框被清空。

量化核对见 [`../artifacts/merge-report.md`](../artifacts/merge-report.md) 与
[`../artifacts/merge/ablation-table.md`](../artifacts/merge/ablation-table.md)。

## 结论先行

- 合并必须按**客户端操作时间戳**排序，不能按到达顺序或“最后写入”。
- 合并必须能识别**操作是否已落库**，已落库的不再重复合并。
- 合并必须能**丢弃过期操作**：超过新鲜度窗口的排队操作不得覆盖当前输入。
- 首屏缓存必须**按路由分区**，不同路由各自一份，缓存键里带路由身份。

## 合并必须带的时间字段

`internal/merge.Op` 与 `internal/merge.Snapshot` 的字段：

| 字段 | 所在 | 必含性 | 语义 | 缺失后果 |
| --- | --- | --- | --- | --- |
| `ClientTS` | Op | **必含** | 客户端操作发生时间（毫秒）；合并排序的唯一依据 | 无法把操作摆进时间轴，只能退回到达顺序；回退占比 25.00% |
| `ClientSeq` | Op | **必含** | 同一客户端同一毫秒内的递增序号；打破 `ClientTS` 并列 | 同刻两次输入退回到达顺序，页面可能停在前一个字；回退 5.00% |
| `SnapshotTS` | Snapshot | **必含** | 首屏状态生成时间（毫秒）；快照是否晚于当前输入由它判定 | 快照被当作最新，三秒前的值可覆盖新输入；回退 30.00% |
| `PersistedAt` | Op | **必含** | 已落库时间；`>0` 即已落库，合并时直接跳过 | 已落库操作被离线队列重放后再次合并；200 条重复合并、回退 5.00% |
| `BaseRev` | Op | 建议 | 操作所基于的状态修订号，用于冲突检测与回溯 | 冲突可检测但不可回到操作前的修订 |
| `ServerRecvTS` | Op | 诊断 | 服务端首次接收时间 | **禁止用于排序**；只用于排查网络乱序 |

另有三个合并参数（配置，不是数据字段）：`Now`（合并时刻）、
`StaleAfter`（新鲜度窗口，默认 3000ms）、`MaxSkew`（客户端时钟超前上限，默认 2000ms）。

首屏缓存分区键需要的身份字段：`Route`（路由标识，如 `/orders`）与 `Path`；
`internal/routecache.Key` 生成 `route|ssr.CacheKey(path, state)`，空路由直接拒绝写入。

## 合并判定顺序（`merge.MergeState` 有戳路径）

1. 缺 `ClientTS` → `rejected_missing`（不猜）。
2. `PersistedAt > 0` → `skipped_persisted`（已落库，不再合并）。
3. `Now - ClientTS >= StaleAfter` → `dropped_stale`（过期操作丢弃）。
4. `ClientTS - Now > MaxSkew` → `rejected_skew`（客户端时钟超前过多）。
5. 与当前值比较 `(ClientTS, ClientSeq)`：更旧 → `rejected_older`；不旧则应用。
6. 快照最后入：若 `SnapshotTS <= 当前值的时间戳`，保留客户端操作，否则取快照。

无戳路径（`Policy.UseClientTS=false`，即旧行为）按 `Snapshot.Arrival` 摆位：
操作到达 → 快照到达 → 其余操作，后写覆盖先写。落库识别与过期判定仍生效，
所以“旧合并”只比“缺 ClientTS”多出重复合并的部分。

## 逐字段消融（4000 条会话，`go run ./cmd/mergesim`）

| 策略 | 回退条数 | 回退占比 | 说明 |
| --- | --- | --- | --- |
| `full`（字段齐备） | 0 / 4000 | 0.00% | 基线 |
| `no_client_ts` | 1000 / 4000 | **25.00%** | 事故锚点：无戳版回退两成五 |
| `no_client_seq` | 200 / 4000 | 5.00% | 全部落在同一毫秒的输入会话 |
| `no_snapshot_ts` | 1200 / 4000 | 30.00% | 快照被当作最新，覆盖所有冲突 |
| `no_persisted_at` | 200 / 4000 | 5.00% | 200 条已落库操作被重复合并 |
| `no_staleness` | 200 / 4000 | 5.00% | 过期排队操作覆盖当前输入 |
| `legacy_no_ts`（到达顺序） | 1200 / 4000 | 30.00% | 无戳且不识别落库 |

按会话类型拆分（每类条数）：race 400、out_of_order 400、stale 200、
persisted 200、same_ms 200、quiet 2600。安静会话在任何策略下都不回退，
说明回退都来自时间字段缺失，而不是合并本身。

## 首屏缓存路由隔离（`internal/routecache`）

4 条路由（`/home`、`/orders`、`/settings`、`/profile`）× 10 次回读：

- 带路由前缀的键：跨路由错误命中 **0 / 40（0.00%）**。
- 缺少路由前缀的键：串用其他路由缓存 **30 / 40（75.00%）**，只剩最后写入的一条能命中。

缓存键必须在路由命名空间内生成；`Put/Get` 对空路由直接返回不命中。

## 复现

```bash
make test
go run ./cmd/mergesim     # 打印对照表并写 artifacts/merge/{metrics.json,ablation-table.md}
```
