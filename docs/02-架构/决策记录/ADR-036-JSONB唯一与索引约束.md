# ADR-036：JSONB 物理模型下的唯一与索引约束

> 状态：已采纳　日期：2026-12-13　关联：DEF-003、DB-001、ADR-020、ADR-025

## 背景

业务数据以系统列 + `data JSONB` 存储，字段的 `Unique`、`Indexed` 标志只存在于元数据，既不生成数据库约束也不生成索引。并发写入下应用层无法保证唯一，查询也无法利用索引；ADR-020 中“关系列/UNIQUE 列”的叙述与实现不一致。

## 决策

### 1. 继续使用 JSONB，不改为混合物理列

保持一张表、`data JSONB` 的物理模型；唯一性与索引通过**表达式索引**落地，避免为每个字段生成物理列及其迁移复杂度。

### 2. 索引生成规则

在发布应用建表时（`SchemaApplier.createPhysicalTable`）为每个非公式字段生成：

- `Unique=true`：`CREATE UNIQUE INDEX ... ON "table" ((expr)) WHERE deleted_at IS NULL AND data ? 'field' AND (data->>'field') IS NOT NULL`
- 否则 `Indexed=true`：`CREATE INDEX ... ON "table" ((expr)) WHERE deleted_at IS NULL`

表达式按字段类型选择，使比较遵循语义而不是文本字面量：

| 字段类型 | 表达式 |
| --- | --- |
| integer | `(data->>'{field}')::bigint` |
| decimal | `(data->>'{field}')::numeric` |
| boolean | `(data->>'{field}')::boolean` |
| 其他 | `data->>'{field}'` |

- 索引名由字段逻辑 ID 的 SHA-1 前 8 字节生成（`uq_mw_<hex>`/`ix_mw_<hex>`），规避 63 字节标识符限制；`IF NOT EXISTS` 保证重复应用幂等。
- 软删除记录不参与唯一性：删除后值可被新记录复用；恢复时若与现存记录冲突，数据库拒绝并由 API 返回 409 `duplicate_value`。
- 缺失字段或 `NULL` 不参与唯一性，允许多条记录不填可选唯一字段。

### 3. 失败语义

- 唯一冲突由数据库在写入时强制，仓储把 PostgreSQL `23505` 映射为 `ErrDuplicateValue`，HTTP 返回 `409 duplicate_value`；覆盖创建、更新、恢复和子文档写入。
- 发布时若存量数据已违反新增唯一字段，`CREATE UNIQUE INDEX` 失败，发布整体失败并返回错误；需要先清理数据或移除唯一标记后重试。
- 索引只影响新发布版本：既有已发布资源在下次发布时补齐索引；不会在启动时自动扫描并修改历史表。

### 4. 非目标

- 不做跨字段组合唯一、条件唯一或部分索引的自定义表达式。
- 不保证大小写不敏感或归一化后的唯一（需要业务层规范化或另行设计）。
- 不替代引用完整性（ADR-025）或字段级权限。

## 后果

- 唯一与索引能力进入发布契约，并发写入由数据库保证。
- 存量资源需要重新发布才能获得索引；含重复数据的发布将显式失败。
- 查询优化器和容量评估可依赖这些索引；后续如需生成列模型，另行 ADR。
