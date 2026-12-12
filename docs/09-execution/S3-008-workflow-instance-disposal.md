# S3-008：文档删除/恢复联动流程实例

> 类型：生命周期一致性　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（内部测试/预集成）
> 关联需求：WF-001、DEF-018
> 关联：[ADR-037](../02-architecture/adr/ADR-037-workflow-instance-disposal.md)

## 1. 目标

让文档软删除与恢复成为跨聚合的原子操作：删除后流程实例不可迁移，恢复后重新开放，且历史可追溯。

## 2. 实现

- 迁移 `000018_workflow_instance_disposal.sql`：实例增加处置时间、原因与部分索引。
- 领域：`Instance.DisposedAt/DisposeReason`，新增 `ErrInstanceDisposed`；仓储新增 `ListInstancesByDocument`、`SetInstanceDisposed`（版本乐观锁）。
- 应用：`workflow.Service.DisposeDocument/RestoreDocument` 在同一事务内更新实例并追加 `dispose/restore` 历史；`Transition` 对已处置实例返回 `ErrInstanceDisposed`（幂等重放仍返回历史）。
- 文档服务：新增 `LifecycleListener`，删除/恢复事务内调用监听器；`main` 注入工作流服务。
- HTTP：`ErrInstanceDisposed` → 409 `instance_disposed`；实例响应透出 `disposedAt`/`disposeReason`。

## 3. 行为矩阵

| 场景 | 文档 | 流程实例 | 迁移 |
| --- | --- | --- | --- |
| 删除草稿/已取消文档 | `deleted_at` 置位 | `disposed_at` 置位 + dispose 历史 | 拒绝（409） |
| 恢复文档 | `deleted_at` 清空 | `disposed_at` 清空 + restore 历史 | 允许 |
| 重复删除/恢复 | 状态守卫拒绝 | 已处置实例跳过 | 不变 |
| 并发迁移/处置 | 任一方版本冲突则整体回滚 | 乐观锁失败 | 不变 |

## 4. 验证

```bash
go test ./internal/app/workflow/ ./internal/app/document/ ./internal/adapter/httpapi/v1/
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration -count=1 ./internal/adapter/postgres/integration/ -run TestWorkflowInstanceDisposedWithDocument
go test ./... && go vet ./... && make check
```

2026-12-13 实测：单测、真库集成（迁移 18）、`go vet`、`make check` 全绿。

## 5. 关闭证据

- 提交：`feat(workflow): dispose instances atomically with document lifecycle`。
- 测试：`TestDisposeDocumentBlocksAndRestoreReopens`、`TestWorkflowInstanceDisposedWithDocument`。
- 边界：物理清理与任务分配/超时仍由 DEF-012、DEF-017 跟踪。
