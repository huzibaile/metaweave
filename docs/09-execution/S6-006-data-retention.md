# S6-006：审计、执行记录、Outbox 与软删除文档保留期清理

> 类型：运维/数据治理　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R2（涉及历史数据删除，默认关闭）
> 关联需求：OPS-001、DEF-012、DEF-015
> 关联：[ADR-035](../02-architecture/adr/ADR-035-data-retention-and-purge.md)、[ADR-033](ADR-033-outbox-dead-letter.md)、[部署与运维](../05-operations/deployment-release-and-operations.md)

## 1. 目标

为持续增长的审计、执行记录、Outbox 与软删除文档提供可配置、有界、可观测且默认关闭的清理能力，并明确幂等、未投递事件与活动文档的安全边界。

## 2. 实现

- 域模型：`internal/domain/retention/model.go`（`Policy`、`Report`）。
- 服务：`internal/app/retention/service.go`
  - 四类保留期独立开关；启用后按 `now - days` 计算截止时间；
  - 每类分批删除，最多 `MaxBatches` 批，单批 `BatchSize`；
  - 策略未启用返回 `ErrDisabled`；仓储失败立即停止并返回已完成计数；
  - 指标 `metaweave_retention_deleted_total{dataset}` 与结构化日志。
- PostgreSQL：`internal/adapter/postgres/retention/store.go`
  - 审计按 `timestamp`、执行记录按 `created_at`、Outbox 仅按 `published_at` 有界删除；
  - 文档按 `deleted_at` 有界删除：从 `mw_resource_table` 发现物理表并校验 `deleted_at` 列，单轮最多 200 张表；
  - `DELETE ... WHERE id IN (SELECT ... ORDER BY ... LIMIT n)` 保证每批有界。
- 迁移：`migrations/000017_s6_retention_indexes.sql` 补充三张表的时间索引。
- HTTP：`POST /api/v1/retention/run`；未配置任何保留期返回 409 `retention_disabled`。
  必须提供 `Authorization: Bearer <METAWEAVE_OPERATIONS_TOKEN>`（或
  `X-Operations-Token`）；未配置令牌时接口返回 403 `operations_disabled`，
  配置错误令牌返回 403 `operations_forbidden`。请求与结果各写一条审计
  （`retention.run.requested` / `retention.run.completed`），审计不可用时
  拒绝执行。
- 配置：`METAWEAVE_RETENTION_*`（默认全部禁用、批量 1000×10）。

## 3. 语义边界

| 数据集 | 删除条件 | 永不删除 |
| --- | --- | --- |
| 审计 | `timestamp < cutoff` | 无（法定留存需设 0 或暂停任务） |
| 执行记录 | `created_at < cutoff AND status IN ('succeeded','failed')` | 保留期内、非终态记录（幂等窗口） |
| Outbox | `published_at IS NOT NULL AND published_at < cutoff` | 未投递、死信、带租约事件 |
| 文档 | `deleted_at IS NOT NULL AND deleted_at < cutoff` | 活动文档、归档文档、未到期软删除行 |

- 执行记录去重窗口 = 保留期；超过窗口后同一幂等键可再次执行，须由业务确认。
- 清理按时间窗口，不支持定向删除，避免越权。
- 文档物理表来自元数据注册表；表被删除时跳过，不影响整轮；主子表各自独立清理。

## 4. 验证

```bash
go test ./internal/app/retention/ ./internal/adapter/httpapi/v1/ ./internal/platform/config/
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration -count=1 ./internal/adapter/postgres/integration/ -run TestRetention
go test ./... && go vet ./... && make check
```

2026-12-13 实测：

- `TestRunDisabledPurgesNothing`、`TestRunPurgesEachConfiguredDatasetInBatches`、`TestRunStopsAtMaxBatches`、`TestRunReportsStoreFailure`：禁用/分批/上限/故障。
- `TestRunRetentionEndpoint`、`TestRunRetentionDisabled`、`TestRunRetentionStoreFailure`：HTTP 200/409/500。
- `TestLoadRetentionConfiguration`：默认禁用、覆盖、非法值拒绝。
- `TestRetentionStoreDeletesOnlyExpiredTerminalData`（真库）：仅删除过期审计与已投递事件；未投递事件、保留期内记录和非目标数据保留。
- `TestRunPurgesSoftDeletedDocuments`：文档保留期截止时间、分批与计数。
- `TestRetentionStoreDeletesOnlyExpiredSoftDeletedDocuments`（真库）：仅删除过期软删除文档，保留活动文档与近期软删除行。
- 运维令牌：`TestOperationsEndpointsRequireToken`（未配置/错误令牌均 403 且不执行清理）。
- 全量单测、集成测试、`go vet`、`make check` 通过。

## 5. 运行手册

1. 确认审计/合规与软删除回收要求，设定天数或保持 0；文档保留期应不短于用户可恢复窗口。
2. 配置 `METAWEAVE_RETENTION_*` 并重启进程（或滚动发布）。
3. 通过密钥管理注入 `METAWEAVE_OPERATIONS_TOKEN`（至少 16 字节），由外部调度携带该令牌每日调用 `POST /api/v1/retention/run`，观察响应与 `metaweave_retention_deleted_total`；令牌缺失时接口默认关闭。
4. 首次启用、调整天数或调查期间先备份；恢复验证通过后再继续。
5. 需要紧急停止时把对应天数改回 0（或暂停调度任务）并重启。

## 6. 关闭证据

- 提交：`feat(ops): bounded retention purge for audit, executions and outbox`、`feat(retention): purge soft-deleted documents`。
- 测试：上列 9 个测试。
- 验收：全量单测、集成测试、`go vet`、`make check` 通过；默认关闭已验证。
