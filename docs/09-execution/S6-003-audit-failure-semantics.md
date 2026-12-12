# S6-003：统一审计失败语义

> 类型：安全与可靠性实施　版本：v0.1.0　状态：已完成　创建日期：2026-12-12
> 风险级别：R1（内部测试/预集成）
> 关联需求：AUD-001、AUTH-001
> 关联：[ADR-019](../02-architecture/adr/ADR-019-s1-metadata-permission-kernel.md)、[ADR-023](../02-architecture/adr/ADR-023-s3-document-lifecycle-and-batch.md)、[ADR-031](../02-architecture/adr/ADR-031-audit-failure-semantics.md)、[DEF-008](../00-governance/deferred-work-register.md)

## 1. 目标

关闭 DEF-008：统一代码、测试与文档对“审计写入失败”的语义，消除“契约要求回滚、代码继续提交”的冲突，并给出可监控、可验证的失败边界。

## 2. 决策

[ADR-031](../02-architecture/adr/ADR-031-audit-failure-semantics.md) 取代 ADR-019 中“管理操作审计失败不阻断”的旧条款：

- **fail-closed**：状态变更与该状态变更的审计必须同事务；审计写入失败则整个事务回滚并返回错误。
- **best-effort**：仅两类例外——拒绝类审计（动作拒绝、AI 未授权/需确认/超配额）与事务回滚后的补偿记录（动作超时/失败）；记录失败只告警，不改变已返回的业务结果。
- **监控**：每次审计写入失败都记录 `slog` 错误并累加 `metaweave_audit_write_failures_total{resource_kind}`，供告警与补偿。

## 3. 实现

- `internal/app/audit/service.go`：`NewService` 新增 `WithMetrics(*metrics.Registry)`；`Write` 在仓储失败时记录结构化日志、累加指标并返回错误，由调用方按 ADR-031 决定是否回滚。
- 文档生命周期：`writeAudit` 返回错误，创建、更新、提交、撤销、归档、取消归档和删除（含批量路径）在事务内返回审计错误。
- 工作流：定义注册、实例启动与状态流转的审计错误向上返回；流转锁、版本和守卫保持不变。
- 动作：注册动作包入事务；执行成功路径把执行记录、文档/流转效果、outbox 与审计放在同一事务；拒绝、超时和执行失败后的补偿审计保持 best-effort 并带注释。
- 权限：主体、角色、角色分配、授权四类变更包入事务并向上返回审计错误。
- 元数据：包/资源/字段注册、发布、清单安装/升级/回滚/停用与审计同事务；仅“安装失败记录”保持 best-effort。
  包停用/启用的审计写入已移入事务内并返回错误（`install.go` 的
  `setPackageDisabled`），审计失败时变更回滚。
- AI：动作注册包入事务；调用成功、denied/degraded/failed 结束状态通过 `commitInvocation` 与审计同事务；拒绝类审计仍为 best-effort。为支持跨仓储事务，AI PostgreSQL 仓储新增 `RunInTx`。
- 配置：`main` 提前创建 `metrics.Registry` 并注入审计服务，HTTP `/metrics` 可观测失败计数。

## 4. 语义边界

| 场景 | 语义 | 失败表现 |
| --- | --- | --- |
| 文档创建/更新/提交/撤销/归档/删除 | fail-closed | 请求返回 500，文档与物理表均不变化 |
| 工作流注册/启动/流转 | fail-closed | 请求返回错误，实例状态与历史不变化 |
| 动作注册、执行成功 | fail-closed | 执行记录、效果、outbox 与审计全部回滚 |
| 动作拒绝、超时、执行失败 | best-effort | 业务错误照常返回，仅补审计失败告警 |
| 权限主体/角色/分配/授权 | fail-closed | 变更回滚 |
| 元数据注册/发布/安装/升级/回滚/停用 | fail-closed | 变更回滚；安装失败记录例外 |
| AI 动作注册、调用记录 | fail-closed | 调用记录与审计同时回滚 |

## 5. 验证

```bash
go test ./...
go test -tags=integration -count=1 ./internal/adapter/postgres/...
go vet ./...
make check
```

2026-12-12 实测结果：

- 单元测试：`TestAuditFailureAbortsLifecycle`、`TestAuditFailureAbortsTransition`、`TestWriteReportsMetricsOnFailure` 通过，覆盖生命周期、工作流与指标。
- 新增集成测试 `TestAuditFailureFailClosedAndMeasured`（PostgreSQL 触发器强制 `mw_audit` 插入失败）通过：文档创建/提交回滚且行数不变；动作执行无执行记录与 outbox；工作流流转回滚到 `draft`；`/metrics` 输出含 `metaweave_audit_write_failures_total`。
- 全量：`go test ./...`、`go test -tags=integration ./internal/adapter/postgres/...`、`go vet ./...`、`make check` 全部通过。

## 6. 边界

- 仅覆盖“审计写入失败”；审计内容正确性、保留/归档、WORM 存储、异常告警规则（AUD-001 其余验收）仍未实现。
- 指标为进程内计数，未接 OpenAI 之外的告警通道；多实例需在 Prometheus 汇总。
- 拒绝类与补偿审计仍是 best-effort，极端情况下会丢失；以日志与指标留痕，生产上线前应纳入告警阈值。
- 未引入事务外“补偿队列”；fail-closed 场景由调用方重试，重试幂等语义不变。

## 7. 关闭证据

- 提交：`feat(s6): AI gateway, multi-instance outbox lease and fail-closed audit`（含 S6-001/S6-002/S6-003）。
- 测试：`TestAuditFailureAbortsLifecycle`、`TestAuditFailureAbortsTransition`、`TestWriteReportsMetricsOnFailure`、`TestAuditFailureFailClosedAndMeasured`。
- 验收：`go test ./...`、集成测试、`go vet ./...`、`make check` 全部通过。
