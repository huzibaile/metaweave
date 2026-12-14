# ADR-037：文档删除与恢复时的流程实例处置

> 状态：已采纳　日期：2026-12-13　关联：DEF-018、WF-001、ADR-022

## 背景

工作流实例通过 `document_id` 关联业务文档。文档软删除后，实例仍可继续迁移，导致“已删除文档仍在审批”的不一致；文档恢复后也没有明确的重开语义。需要冻结删除/恢复与流程实例之间的联动规则。

## 决策

### 1. 软删除即处置

文档软删除成功时，同一事务内把该文档的所有未处置实例标记为已处置：

- `disposed_at = now`，`dispose_reason = 'document deleted'`；
- 实例版本 +1；
- 追加一条历史：`action=dispose`，`from_state=to_state=当前状态`，幂等键为空（允许同一实例多条处置记录）。

处置与文档变更同事务：任一步失败，文档删除回滚，避免“文档已删、流程仍活”。

### 2. 处置期间禁止迁移

`Transition` 在幂等重放检查之后、状态机校验之前拒绝已处置实例，返回 `ErrInstanceDisposed`，HTTP 映射为 409 `instance_disposed`。幂等重放仍返回历史结果，因为它是已提交事实的读取而不是新迁移。

### 3. 恢复即重开

文档恢复成功时，同一事务内清除 `disposed_at`/`dispose_reason`，实例版本 +1，并追加 `action=restore` 的历史。恢复后实例可继续迁移。

### 4. 幂等

重复处置/恢复跳过已处于目标标记的实例，不重复写历史；并发修改通过实例版本乐观锁失败并回滚整个文档操作。

### 5. 存储

迁移 `000018_workflow_instance_disposal.sql`：

- `mw_workflow_instance` 增加 `disposed_at TIMESTAMPTZ`、`dispose_reason TEXT NOT NULL DEFAULT ''`；
- 部分索引 `idx_mw_workflow_instance_disposed_document(document_id) WHERE disposed_at IS NOT NULL`。

实例 API 响应新增可选 `disposedAt`、`disposeReason` 字段，向后兼容。

## 后果

- 删除/恢复成为跨聚合的原子操作；文档服务只依赖 `LifecycleListener` 接口，工作流服务是当前实现。
- 物理清理（DEF-012）不在本决策范围；未来硬删文档时必须显式删除实例与历史，或改为外键级联。
- 未引入独立任务分配/超时语义（DEF-017 仍开放）。

## 验证

`go test ./internal/app/workflow/ -run TestDisposeDocument`、真库 `TestWorkflowInstanceDisposedWithDocument`，覆盖处置、拒绝迁移、恢复、历史与幂等。
