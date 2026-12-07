# 会话跨子域共享：cookie 作用域方案

## 1. 问题与根因

主站登录后，`form.` 等业务子域的表单页仍要求登录，重复登录占比 35%。

根因在浏览器的 cookie 作用域规则（RFC 6265 §5.1.3）：

- 服务端 `Set-Cookie` **不带 `Domain` 属性**时，cookie 是 **host-only**：浏览器只回传给签发主机本身。主站签的 cookie，子域拿不到 → 子域看不到会话 → 要求重新登录。
- 带上 `Domain=父域` 时，cookie 对父域及其**任意层级子域**生效，一次登录全树可见。

本仓库此前 `api.Login` 只返回会话 ID（`api/api.go`），没有任何 cookie 下发逻辑；接入 HTTP 时若按主机名默认签发，得到的就是 host-only cookie，问题必然复现。

## 2. 共享版与不共享版对比

| 维度 | 不共享版（host-only，现状） | 共享版（Domain=父域，本方案） |
|---|---|---|
| Set-Cookie 形态 | 无 `Domain` 属性 | `Domain=example.co`（裸父域，不带头点） |
| 浏览器回传范围 | 仅签发主机 | 父域 + 全部子域（含未登记子域，见 §6） |
| 跨子域登录次数 | 每个主机首访各登录一次 | 全程 1 次 |
| 重复登录 | 线上 35%；测试轨迹下 3 主机 = 3 次登录 | 0；测试轨迹下 1 次登录 |
| 被攻破子域的影响面 | token 只限该主机 | 父域树内任一子域都能读到该 cookie |
| 适用前提 | 各业务完全独立、无单点登录诉求 | 同一注册域下的一套业务，需要 SSO 体验 |

两版在代码里并排落地为 `cookiex.HostOnly` 与 `cookiex.Domain`，安全属性（`HttpOnly`、`Secure`、`SameSite`、`__Secure-` 前缀）完全一致，只切换作用域，默认值仍是 host-only，旧调用方零改动。

## 3. 可证明：cookie 作用域必须覆盖全部业务子域

证明链条（浏览器行为是确定性的，可由 `internal/cookiex` 的 RFC 6265 匹配模型测试复现）：

1. 会话凭证只通过 cookie 传递，表单页守卫以 cookie 里的 sid 查服务端会话（`internal/auth`）。
2. host-only cookie 不会被浏览器发送到任何其他主机（`TestHostOnlyCookieScopedToSingleHost` 断言：`form.example.co` 收不到 `www.example.co` 签的 cookie）。
3. 因此，只要存在一个业务子域不在 cookie 作用域内，该子域的请求就不带 sid，守卫必然返回 401，用户必然被要求重新登录。
4. 反方向：`Domain=example.co` 的 cookie 对每个业务子域都回传（`TestDomainCookieCoversEveryBusinessSubdomain` 逐主机断言），守卫即可命中同一份服务端会话。

结论：**要消除子域重复登录，cookie 作用域在数学上必须覆盖全部业务子域，没有第三种浏览器语义**。模拟测试 `TestRepeatLoginReproAndFix` 用同一条 20 次访问轨迹对照两版：不共享版 3 次登录、共享版 1 次，重复登录归零且访问量不变。

## 4. 会话要在哪些域名间共享

共享边界 = 同一个注册域（registrable domain）下的业务主机。示例清单（真实值在配置里，见 §5，代码不写死）：

| 主机 | 业务 | 是否共享会话 |
|---|---|---|
| `example.co` | 父域裸域 | 是 |
| `www.example.co` | 主站 | 是 |
| `form.example.co` | 表单 | 是 |
| `pay.example.co` | 支付 | 是 |

边界约束（代码已强制）：

- 一枚 cookie 的 `Domain` 只能是一个父域，**无法跨不同注册域共享**。若将来并入 `other.com` 的业务，不能扩大 cookie 作用域，只能上中心化 SSO（登录页统一在 `example.co`，其他域用回调换票）。
- 清单内每个子域都必须是父域的真子域，配置加载时校验，越界即拒绝（`domain.ScopeError`）。
- `Domain` 写裸父域、不写前导点（RFC 6265bis 已废弃前导点；现代浏览器语义相同）。

## 5. 配置化与热更：新业务上线不改代码

- 域名唯一事实来源是配置文件（示例 `configs/domains.example.json`），代码中没有任何硬编码域名。
- `api.Options` 增加 `CookieScope` 与 `Registry`；选 `Domain` 模式却不提供清单会直接报错，杜绝回退到硬编码。
- `domain.Registry` 用 `atomic.Pointer` 持有不可变快照，读路径无锁；`domain.Watcher` 轮询配置源（文件或配置中心，`Source` 接口可替换），变更整体替换。
- 新业务上线流程：配置里加一条子域 → 触发热更 → 新子域立即纳入，**不发版、不重启**。脏配置（父域不匹配、形态非法）被拒绝时旧快照保持不变，线上不中断（`TestHotReplaceKeepsOldSnapshotOnBadConfig`、`TestFileWatcherHotReload`）。

## 6. 暴露面核对

域 cookie 最大的风险是作用域大于业务清单：**浏览器会把 cookie 发给父域树下的每一个主机，包括清单里没有的遗留/测试/被遗忘子域**。`Registry.InScope` 与 `Allowed` 刻意区分这两个集合，暴露面 = `InScope − Allowed`。

逐点核对与缓解：

| 暴露点 | 说明 | 缓解措施（已实现/需运维配合） |
|---|---|---|
| 任意同树子域自动收 cookie | 子域 XSS 或被接管即可窃取父域 sid | `HttpOnly` 使 JS 读不到 cookie；`Secure` + `__Secure-` 强制 HTTPS；`SameSite=Lax` 挡跨站 CSRF 携带 |
| 未登记子域 | cookie 仍会被浏览器携带 | 服务端 `auth.Middleware` 用热更清单做主机准入，清单外主机即使带着 cookie 也返回 403（`TestRejectsHostOutsideHotList`）——这是浏览器作用域无法收窄时的服务端兜底 |
| 子域可反向覆盖父域 cookie | 子域也能签同名 `Domain=example.co` cookie | 用 `__Secure-` 前缀（要求 Secure 且不能在非安全来源签发，提高伪造门槛）；子域应用最小权限，遗留子域及时下线 |
| 注销不彻底 | 注销 cookie 作用域与签发不一致则浏览器不覆盖 | `cookiex.Clear` 强制与签发同 `Domain`、同 `Path`（`TestClearMatchesIssuanceScope`） |
| 会话表本身 | 当前 `session.Store` 是单机内存 | 多实例部署需换共享存储（Redis 等），否则 cookie 共享了、服务端会话仍不共享；本方案只解决浏览器侧作用域 |
| 跨注册域 | 域 cookie 无法覆盖 | 走 SSO 换票，不试图扩大 `Domain` |

## 7. 落地清单

- `internal/domain/`：热更子域清单、配置解析与校验、文件轮询热更器
- `internal/cookiex/`：两版作用域的 cookie 构造、注销、请求读取、RFC 6265 匹配模型与重复登录模拟
- `internal/auth/`：会话校验 + 滑动续期 + 清单主机准入的 HTTP 中间件
- `api/`：`Options.CookieScope/Registry/SameSite`，`LoginCookie/LogoutCookie`，默认 host-only 向后兼容
- `configs/domains.example.json`：配置样例

验证：`make test`（含 `go vet`）全绿。
