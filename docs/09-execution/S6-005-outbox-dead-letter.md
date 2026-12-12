# S6-005：Outbox 死信隔离与人工重放

> 类型：可靠性实施　版本：v0.1.0　状态：已完成　创建日期：2026-12-12
> 风险级别：R1（内部测试/预集成）
> 关联需求：INT-001
> 关联：[ADR-033](../02-architecture/adr/ADR-033-outbox-dead-letter.md)、[DEF-002](../00-governance/deferred-work-register.md)

## 1. 目标

关闭 DEF-002：超过重试上限的 outbox 事件不再挤占正常批次，也不会静默丢失；提供可发现、可重放的人工处置路径和指标。

## 2. 实现

- 迁移 `migrations/000016_s6_outbox_dead_letter.sql`：新增 `dead_lettered_at` 与部分索引。
- 域模型 `Event` 增加 `DeadLetteredAt`；仓储接口新增 `SweepDeadLettered`、`ListDeadLettered`、`ReplayDeadLettered`。
- PostgreSQL 仓储：
  - `SweepDeadLettered` 批量标记 `attempts >= max_attempts AND published_at IS NULL AND dead_lettered_at IS NULL`，并释放租约；
  - `ClaimUnpublished` 与 `ListUnpublished` 排除死信；
  - `ReplayDeadLettered` 归零尝试次数并清空死信/租约，仅在事件仍为死信时生效。
- 中继：每次 `PollOnce` 先清扫死信；新增 `WithRegistry`，指标 `metaweave_outbox_dead_lettered_total`，清扫时写 WARN 日志。
- 运维接口：`GET /api/v1/outbox/dead-letter`、`POST /api/v1/outbox/dead-letter/{id}/replay`；404 表示不是有效死信。
- 单元/集成测试与 mock 同步更新。

## 3. 语义

| 场景 | 行为 |
| --- | --- |
| 首次达到上限 | 下一次轮询标记死信并计入指标，本批不再领取 |
| 之后的轮询 | 不再出现在领取与待发布列表，不阻塞后续事件 |
| 人工重放 | 尝试次数归零、清空死信标记，事件 ID 与 payload 不变；需运维令牌并写 `outbox.replay` 审计 |
| 重复重放 | 事件已非死信，返回 404 |
| 已发布事件 | 不参与死信清扫，不可重放 |

## 4. 验证

```bash
go test ./internal/app/action/ ./internal/adapter/httpapi/v1/
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration -count=1 ./internal/adapter/postgres/integration/ -run 'TestOutboxDeadLetter'
go test ./... && go vet ./... && make check
```

2026-12-12 实测结果：

- `TestRelaySweepsPoisonEventAndDoesNotBlockBatch`：毒事件被隔离，健康事件正常投递，指标出现，死信列表可查，重放后回到待发布列表。
- `TestOutboxDeadLetterEndpoints`：列表 200、重放 204、无效死信 404（携带运维令牌）。
- `TestOperationsEndpointsRequireToken`：未配置或错误令牌时 `/retention/run` 403 且不执行。
- `TestOutboxDeadLetterSweepReplayAndMetrics`（真库）：毒事件标记死信且不在待发布列表；指标输出；重放后再次投递成功；重复清扫幂等。
- 全量单测、集成测试、`go vet`、`make check` 通过。

## 5. 边界

- 未记录最后一次失败原因；需消费者错误回传后再补。
- 无自动保留期/清理与告警阈值，需运维基于指标与表数据配置。
- 重放不检查消费者是否已处理，仍要求消费者按事件 ID 幂等。
- 外部 MQ/Webhook、签名与 SSRF 防护仍属 DEF-013。

## 6. 关闭证据

- 提交：`feat(s6): outbox dead letter isolation and replay`。
- 测试：`TestRelaySweepsPoisonEventAndDoesNotBlockBatch`、`TestReplayUnknownDeadLetterFails`、`TestOutboxDeadLetterEndpoints`、`TestOutboxDeadLetterSweepReplayAndMetrics`。
- 验收：全量单测、集成测试、`go vet`、`make check` 通过。
