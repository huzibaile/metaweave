# S6-002：Outbox 多实例租约与消费者幂等

> 类型：可靠性实施　版本：v0.1.0　状态：已完成　创建日期：2026-12-12
> 风险级别：R1（测试环境）
> 关联需求：INT-001、AUD-001
> 关联：[ADR-021](../02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md)、[ADR-030](../02-architecture/adr/ADR-030-outbox-multi-instance-lease.md)、[DEF-014](../00-governance/deferred-work-register.md)

## 1. 目标

关闭 DEF-014：服务多副本部署时，outbox 中继不再重复领取同一事件；租约过期可恢复；毒事件有明确上限；消费者幂等键稳定。

## 2. 实现

- 迁移 `migrations/000015_s6_outbox_lease.sql`：
  - `mw_outbox` 新增 `lease_expires_at TIMESTAMPTZ`、`leased_by TEXT`；
  - 部分索引 `idx_mw_outbox_lease(lease_expires_at) WHERE published_at IS NULL`。
- 仓储新增 `ClaimUnpublished(ctx, limit, worker, lease, maxAttempts)`：
  - CTE `SELECT ... FOR UPDATE SKIP LOCKED` 选批，`UPDATE` 写入 `now() + lease` 与 worker；
  - 只领取 `published_at IS NULL AND attempts < maxAttempts` 且租约为空/过期的事件；
  - 返回事件 ID、类型、聚合、payload、`occurred_at`、`published_at`、`attempts`。
- `MarkPublished` / `MarkAttempt` 同时清空租约；失败重试不再等待租约自然过期。
- 中继 worker 为 `relay-<随机 ID>`；`cmd/metaweave` 按
  `batch × OutboxWebhookTimeout + 1m` 推导租约并注入，默认批次 100、
  Webhook 超时 10s 时租约约 17m，确保慢批不会被提前抢占。
- 只读接口 `ListUnpublished` 保留给管理端查询，不参与抢占。

## 3. 语义

- **至少一次**：租约降低并发重复，不消除重复；事件 ID 稳定，消费者必须按 ID 幂等。
- **租约时长**：必须覆盖一次批量投递耗时；启动时按 `batch × 单条超时 + 1m`
  计算，否则慢批会被其他实例重复领取。
- **写回限定**：`MarkPublished`/`MarkAttempt` 只允许当前租约持有者写回，
  过期 worker 无法清掉新租约；死信清扫也会跳过租约未过期的事件。
- **时间基准**：数据库 `now()`，不依赖应用实例时钟。
- **毒事件**：`attempts >= max_attempts` 后不再被领取，保留在表中待人工处置；不自动删除。

## 4. 验证

```bash
go test ./internal/app/action/
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration -count=1 ./internal/adapter/postgres/integration/ -run 'TestOutboxLease'
```

2026-12-12 实测结果：

- `TestRelayPollOncePublishesAndRecordsFailure`：成功事件标记发布、失败事件只递增尝试。
- `TestRelaySkipsExhaustedEvents`：达到上限的事件不再投递。
- `TestRelayOptions`：租约、worker、上限可覆盖。
- `TestOutboxLeaseClaimPreventsConcurrentDuplicates`（真库）：中继 A 抢占并阻塞在处理中，中继 B 并发轮询领取 0 条；释放后 3 条事件各投递一次且全部发布。
- `TestOutboxLeaseExpiryAndAttempts`（真库）：租约内不可重复领取；过期后可被其他实例重新领取；失败释放租约后仅该事件可重试且次数为 1；发布后不再可领取。

## 5. 边界

- 未引入外部 MQ/Webhook（DEF-013），未实现公平调度、优先级、延迟投递和死信队列（DEF-002）。
- 毒事件达到上限后仍停留在 outbox，需要运维查询 `published_at IS NULL AND attempts >= 10` 处置；尚无自动告警。
- 中继仍是进程内组件；多实例安全依赖数据库租约，不依赖选主。
