# 订单号含斜杠：路由切段错配的定位与修复

> 对应反馈：订单号里带 `/`，路由按斜杠切段，编号被切成两段，详情页永远匹配不上。
> 基线：`373dec4 feat: 新增模块 路由与守卫 route`。
> 可复现实验：`go run ./cmd/goweb order-audit`（产物在 `artifacts/order-audit/`）。

## 1. 故障链路

修复前 `internal/route/route.go` 的匹配把路径当纯文本处理：

```go
ps := strings.Split(strings.Trim(pattern, "/"), "/") // 模式切段
xs := strings.Split(strings.Trim(path, "/"), "/")    // 路径切段
if len(ps) != len(xs) { return nil, false }          // 段数不等直接不命中
```

订单详情路由为 `/orders/:orderId`（模式 2 段）。订单号形如 `SO/2026/0001`
（含两个 `/`），旧链接直接字符串拼接为 `/orders/SO/2026/0001`，
按 `/` 切出 **4 段**：`orders`、`SO`、`2026`、`0001`，段数 2 ≠ 4，
`Resolve` 遍历路由表全部落空，详情页永远 404/回退。

审计语料（`internal/order/orders.go` 的 `DemoOrders`，固定 100 单、
每 10 单中前 3 单含斜杠）统计结果：

| 分组 | 数量 | 占比 | 旧算法命中 | 旧算法错配 | 错配率 |
|------|-----:|-----:|----------:|----------:|-------:|
| 订单号含 `/`（15 个单斜杠 + 15 个双斜杠） | 30 | 30% | 0 | 30 | 100% |
| 订单号不含 `/` | 70 | 70% | 70 | 0 | 0% |
| 合计 | 100 | 100% | 70 | 30 | 30% |

出错的 30 个编号逐条列在 `artifacts/order-audit/broken-orders.csv`
与 `artifacts/order-audit/REPORT.md` 第 2 节。

## 2. 必然性证明

设模式 `/orders/:orderId` 段数为 `P = 2`，订单号含 `k` 个 `/`（`k ≥ 0`）。

- 未编码路径 `/orders/<订单号>` 中，静态段 `orders` 贡献 1 段；
- 订单号被 `/` 切成 `k+1` 段；
- 实际段数 `X = 1 + (k+1) = k+2`。

旧匹配的第一道硬条件是 `P == X`，即 `2 == k+2`，**当且仅当 `k = 0`**。
所以只要参数值含路径分隔符，不编码就必然错配，与编号的其他字符、
路由注册顺序、守卫都无关。30/30 的实测是该命题的经验验证；
70/70 无分隔符编号全部命中，排除了切段逻辑的其他缺陷。

附带后果：即便将来引入通配路由让段数碰巧对齐，参数也只会绑定
切出的第一个碎片（`SO/2026/0001` → `SO`），按截断编号查详情同样失败。

## 3. 必须编码的参数字段集合

是否需要编码取决于**字段取值域是否可能出现路径分隔符**，而不是字段名。
代码用一份路径字段目录 `order.DetailPathFields` 声明链路上所有进入
路径的参数（键与模式 `:name` 对应），`order.SeparatorFields` 扫描
语料取值，凡出现过 `/` 的字段进入必须编码集合：

```
S = { orderId }，|S| = 1
```

即“必须编码的参数字段集合”的大小 **等于**“可能含路径分隔符的字段数”。
该判定是数据驱动的：新增退款单号、运单号等路径字段时，登记进目录并
经 `route.BuildPath` 构造链接，就会被同一机制纳入强制编码；
测试 `TestRequiredEncodeFieldSet` 用含两个脏字段的自定义目录验证了
集合基数恒等于脏字段数。

## 4. 修复：按段编码 / 按段解码，不能整串处理

### 4.1 构造侧：逐段 `PathEscape`

新增 `internal/route/encode.go`：

- `EncodeSegment(s) = url.PathEscape(s)`：专门用于**单个路径段**。
  实测 `SO/2026/0001` → `SO%2F2026%2F0001`，空格 → `%20`（不是
  `QueryEscape` 的 `+`），`%` → `%25`，中文按 UTF-8 百分号编码。
- `BuildPath(pattern, params)`：把模式切段，静态段原样保留（模式是
  可信声明，不能转义，否则结构斜杠也会被编码），每个 `:name` 参数段
  取对应值单独 `EncodeSegment` 后拼回。结果：

```
/orders/:orderId + {orderId: "SO/2026/0001"}
  → /orders/SO%2F2026%2F0001        （段数仍是 2）
```

### 4.2 解析侧：先切段对齐，再逐段 `PathUnescape`

`route.match` 改为：先 `SplitSegments(path)` 与模式对齐段数；
参数段先拿到**原始转义段**，对齐通过后才 `DecodeSegment`
（`url.PathUnescape`）还原原值。非法转义段（如 `%zz`）视为不匹配。

### 4.3 为什么不能“整串替换 / 先整串解码”

这是本任务最容易踩的二次坑。百分号编码把值内斜杠变成 `%2F`，
但 HTTP 框架在解析请求时可能已经把它解码回去：

```go
u, _ := url.Parse("http://example.com/orders/SO%2F2026%2F0001")
u.Path         // "/orders/SO/2026/0001"  ← %2F 已被解码成字面斜杠
u.EscapedPath() // "/orders/SO%2F2026%2F0001" ← 保留编码
```

如果解析端对整条路径先 `PathUnescape`（或直接使用 `r.URL.Path`）
再切段，`%2F` 会还原成 `/`，**编码后的斜杠又被当成新的分隔符**，
故障原样复现。因此：

1. 编码粒度是段：只编码参数值，绝不编码结构斜杠，也不对拼好的整路径
   做 `ReplaceAll("/", ...)` 之类的整串替换；
2. 解码顺序是“先切段、后逐段解码”，禁止“先整串解码、后切段”；
3. HTTP 适配层 `internal/order/http.go` 取 `req.URL.EscapedPath()`
   喂给路由器，而不是 `req.URL.Path`。

反例被测试 `TestWholeStringUnescapeTrap` 固化：同一 wire 路径
`/orders/SO%2F2026%2F0001`，整串解码后 `Resolve` 必失败，
直接逐段解析必成功并还原 `SO/2026/0001`。

## 5. 缓存键算法随路径长度切换

按段编码后路径必然变长：语料中 45 个内嵌斜杠每个由 1 字节变 3 字节
（净增 2），编码路径总膨胀 90 字节，最长规范路径 24 字节；
极端样本（24 个斜杠）原始路径 59 字节 → 编码路径 107 字节。

订单详情缓存（`internal/order/cache.go`）的键算法随之更换：

- **旧算法**：直接以路径字符串为键。键长随编号内分隔符数量无界增长，
  且含 `%` 等转义字符，可能触及下游缓存键长/字符集限制，同一订单的
  不同写法还可能产生多个键。
- **新算法**：`CacheKey(canonicalEncodedPath) = "order:detail:" +
  hex(sha256(canonicalEncodedPath))`，键长恒定 77 字节
  （前缀 13 + 摘要 hex 64），字符集收敛为 `[0-9a-f:]`。

实测 100 个规范路径 → 100 个唯一键、碰撞 0；24 斜杠极端样本的键
仍是 77 字节，证明键长与路径长度脱钩。缓存 `Get/Set/Delete` 带
互斥锁；HTTP 服务对同一编码链接首次 `X-Cache: MISS`、二次 `HIT`
（`TestHTTPDetailEndToEndWithEncodedSlash` 端到端验证）。

## 6. 改动清单与验证

| 文件 | 改动 |
|------|------|
| `internal/route/encode.go` | 新增：`EncodeSegment/DecodeSegment/SplitSegments/ParamKeys/BuildPath` |
| `internal/route/route.go` | `match` 改为编码路径上先切段对齐、参数段逐段解码；更新包契约注释 |
| `internal/route/encode_test.go` | 新增：段编码、按段构造、斜杠往返、整串解码陷阱、非法转义等 |
| `internal/order/orders.go` | 新增：100 单固定语料（30 含斜杠）、路径字段目录、必须编码集合判定 |
| `internal/order/audit.go` | 新增：基线算法冻结复现 `LegacyMatch`、逐单对照审计、统计汇总、CSV 行模型 |
| `internal/order/report.go` | 新增：终端报告与 `REPORT.md`/CSV/JSON 产物生成 |
| `internal/order/cache.go` | 新增：SHA-256 定长缓存键与并发安全缓存 |
| `internal/order/http.go` | 新增：`EscapedPath` 端到端详情服务（路由 + 缓存 + 加载） |
| `internal/order/order_test.go` | 新增：三成占比、必然错配、100/100 往返、字段集合基数、键唯一性、HTTP 200/HIT/404、产物完整性 |
| `cmd/goweb/order_audit.go`、`cmd/goweb/main.go` | 新增 `order-audit` 子命令；原 demo 收为 `demo` 子命令 |
| `artifacts/order-audit/` | 生成的出错编号表、全量对照、stats、完整结果与 REPORT |

复现：

```bash
make test                      # go vet + go test ./...，全部断言通过
go run ./cmd/goweb order-audit # 打印对照报告并重写 artifacts/order-audit/
go run ./cmd/goweb order-audit --json
go run ./cmd/goweb demo        # 原有骨架演示保持可用
```

端到端断言（httptest）：

- `GET /orders/SO%2F2026%2F0001` → 200，响应 JSON 的 `order_no == "SO/2026/0001"`，首次 `X-Cache: MISS`；
- 同一 URL 第二次 → `X-Cache: HIT`；
- 裸斜杠 `GET /orders/SO/2026/0001` → 404（旧故障形态被如实保留为反例）。
