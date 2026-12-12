# S5-011：Outbox Webhook 真实投递

> 类型：集成通道　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（内部测试/预集成）
> 关联需求：INT-001、DEF-013
> 关联：[ADR-038](../02-architecture/adr/ADR-038-outbox-webhook-delivery.md)、[ADR-021](../02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md)

## 1. 目标

为事务性 Outbox 提供真实外部投递通道，明确至少一次、签名、超时、重试、死信与失败隔离，消除“只写日志”的占位实现（DEF-013）。

## 2. 实现

- 新增 `internal/adapter/outbox/webhook`：`Handler` 实现 `action.EventHandler`，POST 稳定信封，HMAC-SHA256 签名（`v1=hex`），可配置超时。
- 配置：`METAWEAVE_OUTBOX_WEBHOOK_URL`、`METAWEAVE_OUTBOX_WEBHOOK_SECRET`（启用时必填 ≥16 字节）、`METAWEAVE_OUTBOX_WEBHOOK_TIMEOUT`（1s–1m，默认 10s）。
- 装配：`cmd/metaweave/main.go` 在配置 URL 时注入 Handler；否则保留日志 Handler。
- 重试/死信复用中继：数据库租约、`maxAttempts`、`dead_lettered_at` 与 `metaweave_outbox_dead_lettered_total`。
- 外部调用发生在中继后台协程，不进入业务事务。

## 3. 契约

| 项 | 值 |
| --- | --- |
| 方法/编码 | `POST`，`application/json` |
| 成功判定 | HTTP 2xx |
| 签名 | `HMAC-SHA256(secret, timestamp + "." + body)`，头 `X-Metaweave-Signature: v1=<hex>` |
| 时间戳 | `X-Metaweave-Timestamp`（Unix 秒） |
| 幂等提示 | `X-Metaweave-Event-ID`、`X-Metaweave-Event` |
| 语义 | 至少一次；消费方按事件 ID 去重 |

## 4. 验证

```bash
go test ./internal/adapter/outbox/webhook/ ./internal/platform/config/
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration -count=1 ./internal/adapter/postgres/integration/ -run TestOutboxWebhookEndToEnd
go test ./... && go vet ./... && make check
```

2026-12-13 实测：签名/载荷/非 2xx/超时单测、配置校验、真库端到端（2 条事件全部投递并标记已发布）通过。

## 5. 运维与边界

- 启用/停用、secret 轮换与死信重放见 ADR-038 第 5 节。
- 单播 URL；MQ 扇出、消费侧密钥托管与载荷脱敏分别由后续 MQ 适配器、运维密钥系统和 DEF-030 跟踪。
- 关闭证据：提交 `feat(outbox): deliver events to signed webhooks`；register DEF-013 关闭。
