# 幂等下单设计与运行手册

对应事故：表单双击 / 接口重试导致同一请求到达两次、订单建两条。
完整量化核对见 [`../artifacts/idempotency-report.md`](../artifacts/idempotency-report.md)。

## 幂等键规范

推荐键（`internal/idempotency.FullKey`）：

```
idem_key = SHA256( domain ‖ len-prefix(user_id) ‖ len-prefix(form_id) ‖ len-prefix(intent_token) )
```

- `user_id`：服务端会话解析（`Session.User`），不从请求体取。
- `form_id`：表单/业务标识带版本，下单为 `order.create.v1`（`internal/order.FormID`）。
- `intent_token`：下单意图令牌（`idempotency.NewToken`，128bit 随机）。
  - `GET /orders/new` 时签发并锚定在会话 `Data["order_token"]`；刷新表单复用；
  - 首次建单成功后清除，下次进表单签发新令牌（新结账意图）；
  - 也支持 `Idempotency-Key` 请求头传入客户端 UUID。
- 载荷指纹 `payload_fp = SHA256(CanonicalForm(业务字段))`：不进键，随记录保存；
  同键不同体返回 `ErrPayloadMismatch`（HTTP 409）。
- **时间戳、`X-Request-ID` 每请求唯一，禁止入键**。

字段编码用带长度前缀的 `EncodeKey`，避免 `"ab"+"c"` 与 `"a"+"bc"` 拼接歧义。

## 处理流程（`internal/order.Service.Create`）

1. 服务端表单校验（`internal/form`，一次收集全部错误；失败返回 422，不占键）。
2. 只取声明字段、Trim、规范化排序、计算载荷指纹。
3. 合成键 → `idempotency.Store.Begin` 原子占用：
   - `Won=true`：建订单 → `Complete(OrderID)`；失败 `Fail` 释放；
   - 已完成同体：回放首次订单，`replay=true`，HTTP 带 `X-Idempotent-Replay: 1`；
   - 在途同键：等待首个执行者完成后回放（并发双击合并为一次建单）；
   - 同键异体：409。
4. 记录 TTL 默认 24h；过期惰性失效，全量清理用 `PurgeExpired`。

## 运行

```bash
make test                                  # vet + 全部测试
go run ./cmd/goweb demo                    # 骨架原有演示
go run ./cmd/goweb serve :18080            # 下单幂等 HTTP 演示
go run ./cmd/idemsim                       # 10 万级消融核对 → artifacts/idempotency/
bash artifacts/idempotency/live-demo.sh    # 需先起 serve；curl 双击/并发实证
```

HTTP 路由：`GET /login?user=ann`（种会话）、`GET /orders/new`（表单+令牌+禁按钮脚本）、
`POST /orders`（表单或 JSON）、`GET /orders/confirm?id=...`。

## 生产替换

进程内 `idempotency.Store` 是可执行参考语义；多实例部署替换为数据库：

```sql
CREATE TABLE idem_records (
  scope_user TEXT NOT NULL, form_id TEXT NOT NULL, idem_token TEXT NOT NULL,
  payload_fp TEXT NOT NULL, status TEXT NOT NULL,
  order_id TEXT, response JSONB, expires_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (scope_user, form_id, idem_token)
);
```

`INSERT ... ON CONFLICT DO NOTHING` 抢占；冲突者读记录回放或对异体返回 409；
按 `expires_at` 定时清理。前端禁按钮（`api/order_http.go` 内联脚本）保留为降概率第一层，
但正确性以数据库唯一约束 + 后端状态机为准。
