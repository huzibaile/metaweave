# S3-005：软删除恢复与回收站处置

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-12
> 风险级别：R2（生命周期状态回退、审计与乐观锁）
> 关联需求：DOC-001
> 关联决策：ADR-023、ADR-026
> 关联暂缓项：DEF-011（关闭）、DEF-012（保留期与物理清理仍待决策）

## 1. 背景与目标

ADR-023 把删除实现为软删除，并声明记录“可恢复”，但没有恢复入口、权限口径和已删除记录查询的受控方式。S3-004 已提供 `deleted=only|include` 的列表查询；S3-005 补齐恢复端点，形成“删除 → 回收站查看 → 恢复”的闭环，并明确状态、乐观锁与审计语义。

## 2. 用户与使用场景

1. 用户在回收站（`deleted=only`）看到误删的记录后，可直接恢复。
2. 控制台在已删除行上显示“恢复”按钮，携带该行版本号调用恢复。
3. 恢复后的记录重新出现在默认列表与详情接口中。
4. 对未删除记录重复恢复、版本过期或缺少操作者身份时，得到明确的 4xx 而不是静默成功。

## 3. 范围

- 领域：`RecordRepository.GetIncludingDeleted`、`Restore`。
- 应用服务：`Service.Restore`，负责身份校验、状态校验、版本校验、事务内恢复与审计。
- 持久化：`UPDATE ... SET deleted_at=NULL, version=version+1 ... WHERE id=$1 AND version=$2 AND deleted_at IS NOT NULL`。
- HTTP API：`POST /data/{namespace}/{resource}/{id}/restore`，请求体 `{"version": n}`（0 表示按当前版本恢复）。
- 控制台、单元测试、HTTP 测试与真实 PostgreSQL 集成测试。

## 4. 非目标

- 回收站保留期与到期物理清理（DEF-012）。
- 级联恢复父子文档、流程实例或引用关系（恢复只恢复单条记录；删除前已保证没有存活子记录/引用）。
- 真正的认证与授权（DEF-009）：当前仍以 `X-Actor-ID` 作为可审计主体。

## 5. 设计要点

1. **只允许恢复已删除记录**：未删除记录返回 409 `invalid_state`；不存在返回 404。
2. **身份必填**：`X-Actor-ID` 为空或全空白时返回 400 `invalid_input`（错误 `ErrActorRequired`），保证恢复可审计。
3. **乐观锁**：`version` 非 0 时必须等于当前版本；与删除一样，删除会递增版本，因此调用方应从 `deleted=only` 列表行读取版本。0 表示按当前版本恢复。
4. **状态不变**：软删除只允许草稿或已取消文档，恢复后回到删除前的状态，不会自动提交或归档。
5. **审计**：同一事务写 `document.restore`，`before` 记录 `docStatus` 与 `deletedAt`，`after` 记录 `docStatus`（`deletedAt` 为空即恢复）。
6. **恢复后重新读取**：服务在事务提交后重新 `Get`，返回数据库真实版本号，避免本地拼装出错。

## 6. 测试与验收

- 单元：`TestRestoreSoftDeletedDocument`（恢复后可见、版本递增、审计）、`TestRestoreRejectsLiveDocument`、`TestRestoreRejectsVersionConflict`、`TestRestoreRequiresActor`。
- HTTP：`TestRestoreDocumentEndpoint`、`TestRestoreDocumentRequiresActor`。
- 集成：`TestDocumentRestore`（删除隐藏 → 回收站列表 → 恢复可见 → 回收站清空 → 重复恢复 409 → 版本冲突 409 → 空身份 400）。
- 本地 `gofmt`、`go vet`、单元测试、`-race`、集成测试全绿。

## 7. 部署与验收

- 合并 `0d9b13d`；N100 通过 `update-from-git.sh`（native）部署，`/readyz` 正常。
- 线上实测（回环 + 真实库）：创建→删除 204→回收站列表取版本 2→恢复 200→详情 200→重复恢复 409→缺少 `X-Actor-ID` 400→默认列表重新出现该记录。

## 8. 风险与后续

- `version` 依赖调用方先从回收站列表读取；后续可提供“删除返回新版本”或按当前版本恢复（`version=0`）作为默认体验。
- 父子文档批量恢复、引用校验与审计重放属于 DEF-012/DEF-018 的后续口径。
- 恢复不改变 `created_at`，但会刷新 `updated_at/updated_by`。
