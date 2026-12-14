# S3-002：工作流与文档状态机

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-09
> 风险级别：R3（涉及状态并发、幂等与权限，需故障与并发测试）
> 关联需求：WF-001、FRM-002、AUD-001
> 关联决策：ADR-022

## 1. 背景与目标

S3-001 已交付受控动作与事务性 Outbox。WF-001 要求把**文档生命周期**与**业务流程状态**分离：文档仍是普通业务记录，流程状态由独立的工作流实例承载。S3-002 交付最小可用的工作流基座：定义注册、实例启动、受控迁移、历史与审计。

## 2. 用户与使用场景

开发者应能：

1. 为资源注册工作流定义（状态、初始状态、迁移、每条迁移所需权限）。
2. 为某文档启动流程实例，实例从初始状态开始。
3. 以 `(动作, 当前状态)` 执行迁移；无权限、状态不匹配、版本过期均被拒绝。
4. 携带 `Idempotency-Key` 重复提交同一迁移，只产生一次状态变化与一条历史。
5. 查询实例当前状态与完整迁移历史。
6. 审计记录与状态迁移在同一事务内提交。

## 3. 范围

- 领域模型：`Definition`、`State`、`Transition`、`Instance`、`History`，注册时校验。
- 持久化：`mw_workflow`、`mw_workflow_state`、`mw_workflow_transition`、`mw_workflow_instance`、`mw_workflow_history`。
- 应用服务：注册、启动（对同一文档幂等）、迁移（鉴权 + 乐观锁 + 幂等 + 审计）。
- HTTP API：`POST /workflows`、`POST /workflows/{id}/instances`、`GET /workflows/instances/{id}`、`GET /workflows/instances/{id}/history`、`POST /workflows/instances/{id}/transitions`。
- 单元测试与真实 PostgreSQL 集成测试。

## 4. 非目标

- 包发布快照包含流程定义（ADR-022 已裁决延后）。
- 任务分配、候选人路由、审批委托、超时升级、并行会签。
- 流程图形化设计器与前端。
- 文档生命周期状态机（草稿/生效/归档），S3 后续增量。

## 5. 设计要点

- 迁移唯一键 `(workflow_id, action, from_state)`；同一动作在不同起始状态可指向不同目标。
- 实例 `(workflow_id, document_id)` 唯一；启动接口对已存在实例返回既有实例，保证重试安全。
- 状态更新 `WHERE id=$1 AND version=$2`，0 行即并发冲突。
- 幂等键仅在有值时参与历史唯一约束（部分索引）。
- 权限沿用 `PermissionDecider.Decide(principal, resourceID, permission)`，权限为空表示仅要求已认证主体。
- 审计事件 `workflow.transition` 记录 from/to/action，事务内写入；审计写入失败使整个事务回滚（fail-closed）。
- 幂等键重放先于终态/动作校验解析：即使实例已继续前进，同一键仍返回原始历史与当前实例，不重复变更状态。

## 6. 验收标准

- 注册校验：空状态、重复状态码、未知初始状态、未知迁移端点、终态出边、重复 `(action, from)` 均被拒绝。
- 迁移：非法动作/状态返回冲突；无权限返回 403；版本过期返回 409；终态拒绝迁移。
- 幂等：同一 `Idempotency-Key` 重放不改变状态、不新增历史。
- 集成测试在真实 PostgreSQL 上通过；`go vet ./...` 与全量单元测试通过。

## 7. 测试证据

在真实 PostgreSQL 19（本地集群，隔离库自动创建/删除）上执行：

```bash
go vet ./...
go test ./...                                   # 全部 PASS
go test -race ./internal/app/... ./internal/domain/... ./internal/adapter/httpapi/...
go test -tags=integration -count=1 ./internal/adapter/postgres/ ./internal/adapter/postgres/integration/
```

覆盖用例：

- 单元：`internal/app/workflow/service_test.go`
  - 非法定义（未知初始状态、未知迁移端点、重复 `(action, from)`、终态出边）返回 `ErrInvalidInput`；
  - 注册写审计 `workflow.register`；同一逻辑流程重复注册返回 `ErrDefinitionExists`；
  - 启动对同一文档幂等（同一实例 ID，仅创建一次）；
  - `submit` 迁移：状态/版本/历史正确，审计 `workflow.transition` 写入；
  - 非法动作、终态后迁移返回 `ErrInvalidTransition`；
  - 无权限返回 `ErrForbidden` 且状态不变；
  - 幂等重放返回原始历史、版本不变、历史仅 1 条；
  - 乐观锁失败返回 `ErrConcurrentUpdate`；History 对不存在实例返回 `ErrInstanceNotFound`。
- HTTP：`internal/adapter/httpapi/v1/workflow_handler_test.go`
  - 注册 201；迁移 200 且透传 `Idempotency-Key`/`X-Actor-ID`；
  - 错误映射：非法迁移/版本冲突 409、无权限 403、不存在 404、请求体错误 400。
- 集成：`internal/adapter/postgres/integration/integration_test.go::TestWorkflowLifecycle`
  - 真实 SQL 适配器：注册 → 启动（含重复启动）→ submit → 幂等重放 → approve → 终态拒绝；
  - 历史顺序 `submit, approve`；无授权主体迁移被拒且版本不变（1）；
  - `mw_audit` 中 `workflow.register` 1 条、`workflow.transition` 2 条，证明审计与迁移同事务提交。

结果：全量单元测试、集成测试、`go vet`、race 子集均通过。
