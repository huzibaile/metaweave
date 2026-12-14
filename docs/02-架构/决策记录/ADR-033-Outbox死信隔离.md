# ADR-033：Outbox 死信隔离与人工重放

> 状态：已采纳　日期：2026-12-12　关联：DEF-002、ADR-021、ADR-030、S6-005

## 背景

Outbox 中继默认最多尝试 10 次。超过上限的事件此前只是不再被领取，但仍满足 `published_at IS NULL`，会持续出现在 `ListUnpublished` 中，挤占运维视图和管理端批次；事件失败原因、处置入口和重放语义均不明确。

## 决策

### 1. 死信状态

`mw_outbox` 新增 `dead_lettered_at TIMESTAMPTZ`：

- 未发布且 `attempts >= max_attempts` 的事件在中继每次轮询开始时被标记为死信，并释放租约；
- 死信不参与 `ClaimUnpublished`，不出现在 `ListUnpublished`，因此不会阻塞后续事件；
- 死信仍保留原 `payload`、`attempts` 和 `dead_lettered_at`，用于排查与重放，不自动删除。

### 2. 重放

`POST /api/v1/outbox/dead-letter/{id}/replay`：

- 仅允许 `dead_lettered_at IS NOT NULL AND published_at IS NULL` 的事件；
- 重放把 `attempts` 归零、清空死信与租约标记，事件重新进入正常队列；
- 重放不修改 payload 与事件 ID，消费者幂等键保持稳定；
- 不存在或已发布的事件返回 404，重复重放未标记事件同样 404。

### 3. 可观测

- `GET /api/v1/outbox/dead-letter` 列出最多 100 条死信，按死信时间倒序；
- 指标 `metaweave_outbox_dead_lettered_total` 累计新标记数量；
- 每次轮询标记死信时写 WARN 日志，包含本次新增数量。

### 4. 边界

- 不做自动告警阈值、死信保留期与自动清理；由部署侧基于指标与表数据配置。
- 不记录最后一次失败原因（需要消费者错误回传，另行登记）。
- 重放不校验消费者是否已处理过该事件；语义仍是至少一次，消费者必须幂等。
