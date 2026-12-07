# SSR 缓存按构建号/路由版本失效与设备档位裁剪

> 对应反馈：按钮还写着上一版文案，缓存没有跟着构建号换；有构建号与无构建号
> 两版摊开后旧文案占比 35%。要求圈定必须随构建号失效的键集合、核对失效后
> 首屏耗时增加、预热与失效一起做、键里再加路由版本、SSR 按设备档位裁剪。

## 1. 旧键为什么必然串旧文案

旧实现 `ssr.CacheKey(path, Snapshot)`（`internal/ssr/ssr.go`）：

```
CacheKey = sha1( path ‖ 0x00 ‖ Encode(sortedSnapshot) )[:16]
```

键里只有**路径**与**状态摘要**。一次发布换的是构建号（按钮文案、模板、资源、
数据版本都随构建变），路由表也可能换版；只要 `path` 与首屏状态串不变，
新构建请求算出的键与旧构建完全相同：

- 缓存未显式失效时，旧构建渲染的 HTML（旧按钮文案）在 TTL/驻留期内被持续命中；
- 键中没有设备维度，手机/平板/桌面共用一个键，后渲染的档位覆盖先渲染的档位，
  产生跨档错发（实验中旧单键跨档错发 44.0%，264/600）。

`internal/cacheaudit` 用同一固定种子回放 20,000 个发布窗口请求并校准到题给
35% 锚点：旧键方案旧文案命中 **7001/20000 = 35.00%**；任何把构建号纳入键的
方案都为 **0.00%**。

## 2. 新键形状与维度

`ssr.Key(KeySpec)`（`internal/ssr/version.go`）：

```
ssr:v2:b<Build.Number>:r<Build.RouteVersion>:d<Tier>:p<sha256(path)[:12]>:h<sha256(canonical)[:16]>
```

canonical 材料用带长度前缀的确定性编码（`ssr.CanonicalHash`），依次包含
schema、build、route、device、path、`Encode(裁剪后快照)`，消除拼接歧义。

| 维度 | 来源 | 不入键的后果 |
|---|---|---|
| `build` 构建号 | 发布系统注入（`api.Options.BuildNumber`） | 新旧构建共用键，旧文案残留（35% 事故） |
| `route` 路由版本 | `route.Router.Version`（发布时设置，指纹 `Fingerprint()` 随路由表结构变化） | 路由独立热更（同构建号、路由 8→9→10 条）时旧导航被回放；探针 100/100 残留 |
| `d` 设备档位 | `DeviceFromUA` 或显式传入，归一到 mobile/tablet/desktop | 三档共用状态与 HTML，跨档污染（44% 错发） |
| `p` 路径摘要 | 路径本身 | 不同页面串键 |
| `h` 裁剪后状态摘要 | `Profile.Trim(Snapshot)` 后序列化 | 同档不同状态串键；裁剪结果不入键则裁剪无意义 |

键的明文前缀使运维可以直接圈定键集合：

- 某构建的全部键：`ssr:v2:b<buildNumber>:*`（`ssr.BuildKeyPrefix`）；
- 某路由版本的键：键段 `:r<routeVersion>:`（进程内 `Cache` 另维护 route 反查索引）；
- 某档位：`:d<tier>:` 段。

## 3. 必须随发布失效的键集合

对当前首屏缓存命名空间，必须随一次发布失效的键集合为：

```
K_release(from Build) =
    { Key(spec) | spec ∈ 本次发布覆盖的 (path, tier, 可缓存状态类)  }
                       且 Key 材料中的 build == from.Number
                       或 route == from.RouteVersion
```

在演示目录（8 条继承路由 × 3 档位 = 24 个旧键；新版 9 条路由 × 3 档 = 27 个新键）
上，`Rollout.Deploy` 实际返回并删除 **24** 个旧键（见
`artifacts/cache-version/key-set.txt` 的 `DEL` 清单），随后预热 **27** 个新键
（`WARM` 清单），部署后核对 27/27 新键命中、24/24 旧键确认消失。

实现上 `ssr.Cache` 维护 `buildIndex` 与 `routeIndex` 两张反查表：

- `InvalidateBuild(buildNumber) []string`：精确枚举并删除该构建全部键；
- `InvalidateRoute(routeVersion) []string`：按路由版本删除；
- `InvalidateRelease(from)`：两者并集去重排序——构建号是主失效维度，
  路由版本是独立换版时的兜底（键里已含 route，正常发布二者同时变化）。

生产映射：进程内 map 只是可执行参考；换成 Redis 时，键形状不变，
失效 = `SCAN MATCH ssr:v2:b<oldBuild>:*` 批量 `DEL`（或更稳的
`UNLINK`/分批），多实例共享同一 Redis；CDN 边缘缓存按同一路径键加版本前缀或
调用缓存刷新 API。也可以用“世代指针”方案：新构建写新前缀，旧前缀靠 TTL
自然回收，发布切换只改指针。

会话表（`internal/session`）是按用户的有状态数据、与构建文案无关，
**不在**本失效集合内；表单校验、BFF 结果不做跨构建 HTML 缓存，也不在集合内。

## 4. 失效与预热必须是同一个发布动作

`ssr.Rollout.Deploy(next, targets)` 的顺序（`internal/ssr/rollout.go`）：

1. **预热新版本键**：对每个 `(KeySpec, render)` 目标调用与正式读路径相同的
   `Cache.GetOrRender` 语义（渲染收到按档位裁剪后的快照），写入新键；
   此时版本指针仍是旧版，新旧键命名空间不相交，线上用户继续命中旧热键；
2. **原子切换版本指针** `Rollout.current = next`：此后请求算出的新键全部已热；
3. **失效旧键集合** `Cache.InvalidateRelease(from)`：删除旧命名空间，杜绝回退命中。

为什么不能“先失效再预热”：对照实测（本机 WSL2）单首屏冷渲染 p50 ≈ 45.9ms
（含 6/18/32/45ms 四路 BFF 并发聚合 + 模板渲染），热命中（含版本键计算）
p50 ≈ 5µs。60 个突发首屏若只失效不预热，累计冷渲染约 **2757ms**；
同批请求在预热后热命中累计约 **0.41ms**，增加量约 **2756.7ms**。
27 个预热目标串行（每个含真实取数）耗时约 1242ms——这段成本在切流前支付，
用户侧首屏不出现冷窗口。个别预热失败不阻断切换（失败键在正式读路径上
按需冷渲染并回填，语义等同普通 miss），失败清单随 `DeployResult.Warm.Failed`
返回以便补偿。

## 5. SSR 按设备档位裁剪

`internal/ssr/device.go`：

- `DeviceFromUA(ua)` 粗分 mobile/tablet/desktop；也可由 Client Hints/设备服务
  给出后直接构造 `Device{Tier}`；UA 原文不进键，只绑定归一化档位，避免同档
  不同 UA 制造等价键。
- 三档策略 `Profile`：
  - mobile：列表类键（`.items/.nodes/.edges/.rows/.cards` 且值为 JSON 数组）
    截断到 5 条；整体丢弃 `graph.*`（知识图谱）、`map.*`（地图瓦片）、
    `audit.*`（审计事件流）前缀与 `recommend.wall`；
  - tablet：列表截断到 12；丢弃 `map.*` 与 `audit.events`，保留图谱摘要；
  - desktop：全量（上限 1000 条）。
- `Profile.Trim` 返回新 map，不修改入参；非数组值原样保留。
- 键摘要的是**裁剪后**状态，且键中显式带档位；因此同一全量状态在三档下得到
  三个不同键、三份不同 HTML（实验：mobile feed=5 且无 graph/map 区块，
  tablet feed=12 无 map，desktop feed=20/graph=30/map=16；三键互不相同）。

## 6. 复现与测试

```bash
make test                       # vet + 全部单测（含 ssr/cacheaudit/api/route 新测试，-race 已过）
make audit                      # 重新生成 artifacts/cache-version/* 与摘要数字
go test -bench=. -benchmem ./internal/ssr/   # 键/命中/裁剪基准
```

关键测试固化了：维度变化键必变、旧 `CacheKey` 行为不变、TTL 过期、
按构建/路由精确失效集合、`Deploy` 的预热/切指针/失效顺序与失败计数、
三档裁剪规则、35% 锚点固定种子可复现、端到端产物与计数。
