# S4-006：JSONB 字段唯一与索引约束

> 类型：数据完整性　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（内部测试/预集成）
> 关联需求：DB-001、DEF-003
> 关联：[ADR-036](../02-architecture/adr/ADR-036-jsonb-unique-and-index-constraints.md)、[ADR-020](../02-architecture/adr/ADR-020-s2-crud-and-formula-engine.md)、[ADR-025](../02-architecture/adr/ADR-025-master-detail-and-reference-integrity.md)

## 1. 目标

让字段的 `Unique`/`Indexed` 元数据在 JSONB 物理表上真正落地，使并发写入的唯一性由数据库保证，并让查询可命中索引。

## 2. 实现

- `internal/app/document/schema_applier.go`
  - 建表后为每个非公式字段生成表达式索引；
  - 唯一索引带 `deleted_at IS NULL AND data ? 'field' AND (data->>'field') IS NOT NULL` 谓词；
  - 类型感知表达式：integer→bigint、decimal→numeric、boolean→boolean，其余文本；
  - 索引名 `uq_mw_<hash>`/`ix_mw_<hash>`，`IF NOT EXISTS` 幂等。
- `internal/domain/document/repository.go`：新增 `ErrDuplicateValue`。
- `internal/adapter/postgres/document/record_repository.go`：`23505` 映射为 `ErrDuplicateValue`（创建、更新、恢复）。
- `internal/app/document/service.go`：新增 `ErrDuplicateValue` 并统一包装写入错误（主/子文档创建、更新、恢复）。
- `internal/adapter/httpapi/v1/document_handler.go`：`409 duplicate_value`。

## 3. 语义

| 场景 | 行为 |
| --- | --- |
| 唯一字段重复创建/更新 | 数据库拒绝，HTTP 409 `duplicate_value` |
| 唯一字段缺失/`NULL` | 不参与唯一性，可多条 |
| 软删除记录 | 不参与唯一性，值可复用 |
| 恢复已删除记录且值已占用 | 409 `duplicate_value`，记录保持删除 |
| 新发布引入唯一字段但存量重复 | 发布失败，需先清理或取消唯一 |
| 已有资源未重新发布 | 旧表暂无索引；下次发布补齐 |

## 4. 验证

```bash
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration -count=1 ./internal/adapter/postgres/integration/ -run TestDocumentUnique
go test ./... && go vet ./... && make check
```

2026-12-13 实测：

- `TestDocumentUniqueAndIndexedFields`（真库）：字符串/整数唯一冲突返回 `ErrDuplicateValue`；软删除后可复用；恢复冲突返回重复错误；`pg_indexes` 验证 2 个唯一索引与 1 个普通索引。
- 全量单测、集成测试、`go vet`、`make check` 通过。

## 5. 已知边界

- 组合唯一、条件唯一与大小写归一化不支持。
- 存量表不在启动时自动加索引；需重新发布。
- 索引表达式假定字段值已通过字段类型校验。

## 6. 关闭证据

- 提交：`feat(document): enforce unique and indexed fields with JSONB expression indexes`。
- 测试：`TestDocumentUniqueAndIndexedFields`。
- 文档：ADR-036、本执行文档、DEF-003 关闭、RTM DB-001 更新。
