# S3-003：文档生命周期与批量边界

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-09
> 风险级别：R3（涉及状态前置条件、并发与软删除，需并发与恢复测试）
> 关联需求：DOC-001、WF-001、AUD-001
> 关联决策：ADR-023

## 1. 背景与目标

S2 只物理删除业务记录，删除前置条件与恢复策略缺失；S3-002 已把流程状态与文档生命周期分离。S3-003 补齐文档自身的生命周期：草稿/提交/撤销、归档/取消归档、软删除，以及有界批量操作，使 DOC-001 的“状态、乐观锁、事务、审计”在文档运行时闭环。

## 2. 用户与使用场景

开发者/业务用户应能：

1. 创建草稿并编辑；提交后文档冻结，任何更新被拒绝。
2. 撤销已提交文档；撤销不可逆。
3. 归档已提交/已撤销文档使其只读；取消归档后恢复原状态规则。
4. 软删除草稿或已撤销文档；已提交文档必须先撤销；已归档文档必须先取消归档。
5. 读取已删除文档返回 `record not found`，物理数据保留以支持审计与后续恢复。
6. 以最多 50 条的批量请求执行同一生命周期动作，并获得逐条成功/失败结果。

## 3. 范围

- 领域：`Record` 增加 `DocStatus/ArchivedAt/DeletedAt`；状态常量与 `ErrInvalidState/ErrArchived`。
- 持久化：动态业务表增加生命周期列；迁移 `000008` 幂等补齐存量表；迁移/归档/删除 SQL 使用 `(id, version, 前置状态)` 守卫。
- 应用服务：`Submit/Cancel/Archive/Unarchive/Delete`（软删除）与 `Batch`；每步事务内写审计（fail-closed）。
- HTTP API：`POST /data/{ns}/{resource}/{id}/submit`、`/cancel`、`/archive`、`/unarchive`、`POST /data/{ns}/{resource}/batch`；`DELETE` 改为软删除。
- 动作执行边界：同步 Action 受服务端截止时间约束（`METAWEAVE_ACTION_TIMEOUT`，默认 `10s`，允许 `1s`–`1m`）；超时回滚数据与 Outbox，写 `timeout` 审计并返回 504；请求取消由 Context 传播。
- 单元测试、HTTP 测试与真实 PostgreSQL 集成测试。

## 4. 非目标

- 文档列表/批量查询、分页与检索（已由 [S3-004](S3-004-document-list-query.md) 交付列表、排序、分页与字段过滤）。
- 草稿自动保存、协作编辑、字段级权限。
- 软删除数据的物理清理、保留期与恢复 API。
- 跨资源/跨表的批量事务语义；任务分配与超时升级（WF-001 后续增量）。

## 5. 设计要点

- 状态机：`draft -submit-> submitted -cancel-> cancelled`；`submitted|cancelled -archive-> archived`（列标记）；取消归档恢复原状态；`draft|cancelled -delete-> deleted`。
- 归档是独立标记而非第三状态：归档不改变 `docstatus`，取消归档后文档回到归档前的状态规则。
- 更新守卫：仅草稿、未归档、未删除可编辑；服务层预检查 + 仓库 SQL 守卫双重保障。
- 版本：Update 与全部生命周期操作接受预期 `version`；服务层比对 + SQL `WHERE version=...`，冲突返回 409。
- 软删除：`deleted_at` 置位且版本递增；读取过滤 `deleted_at IS NULL`；删除不可重复（再次删除返回 `record not found`）。
- 批量：`Batch` 串行逐条调用同一动作，单条使用独立事务；返回 `{id, ok, error?}`；空批量或超过 50 条整体拒绝；未知动作返回 400。
- 审计：`document.submit/cancel/archive/unarchive/delete` 写 `mw_audit`（`resource_kind=mw_document`，before/after 记录状态或归档标记），与数据变更同事务。
- 执行边界：`action.Execute` 用 `context.WithTimeout` 包装整个执行；超时沿事务边界回滚，不落成功执行记录、不投递 Outbox 事件；失败审计以 `context.WithoutCancel` 独立写入；HTTP 映射 `504 action_timeout`。客户端断开（Context 取消）同样回滚。

## 6. 验收标准

- 草稿可编辑；提交/撤销/归档/删除的前置条件不满足时返回 409；已归档文档不可编辑、不可删除。
- 提交后更新被拒绝；撤销后更新被拒绝；软删除后读取返回 404，且再次删除返回 404。
- 版本过期返回 409 且不产生部分写入；归档是幂等拒绝（重复归档返回 409）。
- 批量部分成功：单条失败不影响其他条；结果逐条报告。
- 审计事件与生命周期动作一一对应，审计失败使变更回滚。
- 阻塞的动作执行超过截止时间时返回 `ErrActionTimeout`，不产生 Outbox 事件，`mw_audit` 记录 `timeout`；可注入的 `WithTimeout` 选项让单元测试不依赖真实时钟。
- `go vet ./...`、全量单元测试、HTTP 测试与真实 PostgreSQL 集成测试通过。

## 7. 测试证据

真实 PostgreSQL 19（本地集群，隔离库自动创建/删除）执行：

```bash
go vet ./... && go build ./... && go test ./...
METAWEAVE_TEST_DATABASE_URL='postgres://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags integration ./internal/adapter/postgres/integration/ -run TestDocumentLifecycle -v
```

覆盖用例：

- 单元（`internal/app/document/service_test.go`）：提交后不可变、撤销终态、归档冻结/取消归档、删除前置条件、批量逐条结果、审计事件顺序、审计失败回滚。
- HTTP（`internal/adapter/httpapi/v1/document_handler_test.go`）：提交端点透传 actor/version；`invalid_state/archived/version_conflict` 映射 409；批量端点逐条结果；超限映射 400。
- 集成（`internal/adapter/postgres/integration/integration_test.go::TestDocumentLifecycle`）：提交→归档→取消归档→撤销→软删除的完整链、数据库列与版本核对、批量部分成功、`mw_audit` 计数。
- 执行边界（`internal/app/action/service_test.go::TestExecuteTimesOutBlockedAction`、`internal/platform/config/config_test.go`）：阻塞执行触发 `ErrActionTimeout`、无 Outbox 事件、写 `timeout` 审计；`METAWEAVE_ACTION_TIMEOUT` 默认值与非法区间被校验。

## 8. 证据与遗留

- 迁移版本推进到 8；`TestDocumentCRUD` 与 `TestDocumentFormulaLifecycle` 在软删除后语义保持不变。
- 遗留：文档列表/检索、软删除保留期与物理清理、组织级批量权限校验；任务级分配/取消/超时升级语义仍属 WF-001 后续增量，当前取消/超时边界覆盖同步 Action 执行。
