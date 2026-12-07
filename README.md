# goweb

全栈方向骨架：布局与插槽渲染、表单校验、服务端会话、BFF 并发聚合与降级、
以及 **SSR 首屏状态的版本化序列化与按客户端能力位下发**。

- `api/` 对外入口，`Options` 是参数声明处；`App.RenderFor` 按客户端能力位下发首屏状态
- `internal/tmpl/` 最小模板引擎（条件块、变量、片段、插槽）
- `internal/form/` 规则校验，一次收集全部错误
- `internal/session/` 带 TTL 的会话表
- `internal/bff/` 预算内并发聚合并允许部分失败
- `internal/route/` 前端路由匹配、参数解析与守卫链
- `internal/ssr/` 首屏状态：版本信封、兼容字段清单、能力位协商、两版查验
- `cmd/goweb/` 命令行演示
- `cmd/stateaudit/` 两版查验命令，产出 `artifacts/state-version/`

```
make test
make audit                    # go run ./cmd/stateaudit
go run ./cmd/goweb demo
```

## 首屏状态的结构升级（白屏事故）

事故现象：首屏状态结构升级为嵌套 JSON 后，**序列化没有带版本号**，客户端也不做兼容处理。
老客户端仍按 `k=v&k=v` 扁平解析，遇到 `{` 开头的载荷直接报错，页面白屏。
把“带版本 / 不带版本”两版摊开核对：**白屏 38/200 = 19.0%**（与线上“一成九”一致）。

契约（`internal/ssr`）：

1. **状态必须带版本号**，两种形态都要能自证：
   - v1 扁平：`__v=1&k=v...`（`EncodeFlatVersioned`，`__v` 排在最前；老端不认得就按普通键忽略，不会白屏）；
   - v2 信封：`{"v":2,"schema":"goweb.state/v2",...}`（`EncodeEnvelope`，`v` 在最外层且必填）。
   没有版本号的载荷一律不可信：`VersionOf` 返回 `ErrMissingVersion`，`DecodeEnvelope` 拒收
   `v=0`，`DecodeFlatVersioned` 拒收无 `__v` 的扁平串。编码端也不允许拿旧结构盖当前版本的章。
2. **保留上一版的字段**：`CompatibilityFieldSet()` 是兼容红线，8 个 v1 叶子键名、类型、语义
   不得变更；v2 信封必须附带 `legacy` 兼容视图（`Flatten`），`verifyFieldSet` 逐字段核对
   legacy 与嵌套 `data` 两份视图都存在且值一致。
3. **按客户端版本/能力位分别下发，不搞一刀切**（`Negotiate` / `Serve`）：
   - `flat_v1` → v1 扁平串；
   - `json_envelope` + (`nested_data` 或 `legacy_view`) → v2 信封（只发能读懂的那一种视图，不重复携带）；
   - 什么都不声明 → 保守按 `flat_v1` 处理；连扁平都不行 → `ShapeNone`，不下发状态、保留纯 SSR DOM。
4. **降级识别能力位，不按版本号猜**：`FromHeader("v=…;bits=…")` 只把 `bits` 当判定依据，
   版本号仅用于日志。缺 `bits` 声明时按“只认扁平”的保守能力位处理，
   自报新版本号也拿不到 v2——版本号说明“像哪一版”，能力位才说明“读得懂什么”。

### 必须兼容保留的字段集合（8 个）

| 字段 | 起始 | 必填 | 缺失策略 | 含义 |
|---|---|---:|---|---|
| `route.path` | v1 | ✓ | 按当前请求路径补齐 | 决定渲染哪一页 |
| `route.params` | v1 | | 空对象，值保持扁平字符串 | 动态路由参数 |
| `session.authenticated` | v1 | ✓ | 按 `false` | 登录态，决定页头结构 |
| `session.user` | v1 | | 空串 | 用户名，首屏页头直接展示 |
| `ui.theme` | v1 | ✓ | 按 `light` | 写入 `<html data-theme>` |
| `ui.cta.variant` | v1 | ✓ | 按 `gray`（安全降级） | 主按钮变体，历史闪烁源 |
| `form.signup.values` | v1 | | 空对象 | 注册表单回填值 |
| `form.signup.errors` | v1 | | 空对象 | 注册表单错误文案 |

v2 新增 `ui.locale`、`ui.density`、`meta.build`，只下发给声明了信封能力的端，不回写给老端。

### 两版查验结果（`make audit`，200 样本、固定分布）

| 方案 | 白屏次数 | 占比 |
|---|---:|---:|
| 事故：新结构 + 不带版本号，一刀切 | 38/200 | **19.0%** |
| 仅加版本号、不保留老字段，仍一刀切 | 38/200 | **19.0%** |
| 带版本 + 保留老字段 + 按能力位下发 | 0/200 | **0.0%** |

只看版本号不够：老端读不了 JSON，版本号救不了不会解析的解析器；必须同时保留 v1 扁平形态并按能力位分发。

降级判定对照（100 个“自报 >= 2.x”、其中 40% 实际只认扁平的客户端）：
**按版本号猜白屏 40%（40/100），按能力位判定白屏 0%（0/100）**。

体积差值（同一份状态）：

| 口径 | 事故载荷（无版本·新结构） | v1 扁平（带 `__v`） | v2 信封（data 单携 / data+legacy 双携） | 信封−事故 |
|---|---:|---:|---:|---:|
| 原始 | 283 B | 258 B | 324 B / 624 B | +41 B / +341 B |
| 压缩+base64 | 266 B | 248 B | 299 B / 388 B | +33 B / +122 B |

保留上一版字段的代价是信封多带一份 `legacy` 视图（+341 B / +120.5%，压缩后 +122 B）。
按能力位选择视图后这笔代价只在“只认 legacy、不认嵌套 data”的混合端上发生；
声明了 `nested_data` 的新端实际只收 `data`（324 B，+41 B / +14.5%），
老端收 v1 扁平（258 B，比事故载荷还小 25 B），零白屏。
逐客户端明细见 [`artifacts/state-version/REPORT.md`](artifacts/state-version/REPORT.md)。
