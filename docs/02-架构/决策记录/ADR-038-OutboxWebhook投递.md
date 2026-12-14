# ADR-038：Outbox 外部 Webhook 投递契约

> 状态：已采纳　日期：2026-12-13　关联：DEF-013、ADR-021、ADR-035

## 背景

Outbox 中继此前默认只把事件写入进程日志，没有真实外部消费者，也没有签名、超时和外部失败隔离。需要在“外部调用不占用核心事务、至少一次、可观测、可重试”的前提下提供至少一个真实投递通道。

## 决策

### 1. 通道：HTTP Webhook

- 通过 `METAWEAVE_OUTBOX_WEBHOOK_URL` 启用；启用时 `METAWEAVE_OUTBOX_WEBHOOK_SECRET` 必填（≥16 字节）。
- 事件由中继后台协程 `POST` 到该 URL，**不在业务请求事务内**发起外部调用。
- MQ 适配器不在本决策内；`action.EventHandler` 接口保留，后续可并列增加 Kafka/NATS 实现。

### 2. 载荷

`Content-Type: application/json`，稳定信封：

```json
{
  "id": "outbox id",
  "eventType": "document.created",
  "aggregateType": "document",
  "aggregateId": "doc-id",
  "payload": {},
  "occurredAt": "2026-12-13T00:00:00Z"
}
```

### 3. 签名与认证

| Header | 含义 |
| --- | --- |
| `X-Metaweave-Timestamp` | Unix 秒，参与签名 |
| `X-Metaweave-Signature` | `v1=hex(HMAC-SHA256(secret, timestamp + "." + body))` |
| `X-Metaweave-Event` | 事件类型，供路由 |
| `X-Metaweave-Event-ID` | 事件 ID，供消费方幂等去重 |

消费方必须：校验签名、拒绝超出重放窗口（建议 5 分钟）的时间戳、按 `Event-ID` 去重。密钥只从环境注入，不写日志、不入库。

### 4. 超时、重试与失败隔离

- 单次投递超时 `METAWEAVE_OUTBOX_WEBHOOK_TIMEOUT`，默认 10s，范围 1s–1m。
- 非 2xx、网络错误、序列化错误都返回错误；中继记录尝试次数，超过最大次数进入死信，不再自动重试。
- 中继通过数据库租约多实例协调，投递语义为**至少一次**；消费方必须幂等。
- 指标沿用 `metaweave_outbox_dead_lettered_total` 与中继既有计数；日志包含事件 ID、状态码与响应片段（≤4KiB）。

### 5. 运维

- 启用：配置 URL 与 secret，重启进程；日志出现 `outbox webhook delivery enabled`。
- 停用：清空 URL 后重启，事件仍进入日志处理器，不丢失。
- 轮换 secret：先让消费方接受新旧双密钥，再切换环境变量并重启；旧密钥在新密钥生效后撤销。
- 排障：按事件 ID 查 `mw_outbox.attempts/dead_lettered_at`，死信需人工重放（把 `published_at/dead_lettered_at` 清空并重置 attempts）。

## 后果

- 外部系统故障不会回滚业务事务，也不会无限阻塞中继；死信提供人工恢复入口。
- Webhook 是单播 URL；多消费者扇出需在消费侧或后续 MQ 适配器实现。
- 载荷包含动作结果，敏感字段脱敏仍由 DEF-030 跟踪。

## 验证

- 单元：`internal/adapter/outbox/webhook/handler_test.go`（签名、载荷、非 2xx、超时）。
- 配置：`TestLoadWebhookConfiguration`、`TestLoadRejectsInvalidWebhookConfiguration`。
- 真库端到端：`TestOutboxWebhookEndToEnd`（Outbox→中继→HTTP→已发布）。
