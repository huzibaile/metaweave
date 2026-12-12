# S7-003 包结构弃用与删除

- 状态：已完成
- 日期：2026-12-13
- 关联：ADR-042、DEF-036、S4-001

## 目标

在不破坏存量业务数据和回滚能力的前提下，允许行业包显式弃用并删除已发布的
资源与字段。

## 清单契约

| 字段 | 语义 |
|---|---|
| `deprecatedResources` | 将上一发布快照中的资源标记为弃用；资源必须存在 |
| `deprecatedFields` | `resource.field`，将字段标记为弃用；字段必须存在 |
| `removedResources` | 删除资源；必须已在上一快照弃用，且物理表零文档、无动作 |
| `removedFields` | 删除字段；必须已在上一快照弃用，且无值时需显式清理 |
| `purgeRemovedData` | 为 true 时清空被删除字段在 JSONB 中的键 |

同一路径不能同时声明弃用与删除；删除项不得仍出现在 `resources` 中。

## 行为

- 升级在单个数据库事务内执行：数据检查/清理 → 删除资源与字段 → 更新包版本
  → 同步资源、字段、关系。
- 字段删除级联删除 `mw_table_column` 映射；资源删除级联删除
  `mw_resource_table`。物理表和 JSONB 数据保留，供回滚与审计。
- 文档表外键保持 RESTRICT；资源有文档或动作时返回 `ErrInstallConflict`。
- 删除写入 `package.resource.removed` / `package.field.removed` 审计，并新增
  发布修订。
- 回滚到删除前修订会重建缺失的资源、字段与关系并重映射 ID，同时重新应用目标
  修订的物理表/列映射；不恢复已清理的数据，也不删除回滚后新增的结构。

## 错误边界

| 场景 | 行为 |
|---|---|
| 删除未弃用的结构 | 409 `ErrInstallConflict` |
| 删除未声明或声明未知项 | 409，指出路径 |
| 资源仍有文档/动作 | 409，提示先清理 |
| 字段仍有值且未允许清理 | 409，提示 `purgeRemovedData` |
| 弃用后再声明该结构 | 409，弃用与删除互斥 |

## 测试证据

| 用例 | 位置 | 覆盖 |
|---|---|---|
| `TestManifestLifecycleValidation` | `internal/app/metadata/deprecation_test.go` | 路径语法、弃用/删除互斥、未知项 |
| `TestFieldRemovalRequiresDeprecationAndDeclaration` | 同上 | 弃用期、数据拒绝、purge、映射删除 |
| `TestFieldRemovalRequiresDeclaration` | 同上 | 删除必须声明 |
| `TestResourceRemovalBlockedByActions` | 同上 | 动作依赖拒绝、清空后删除 |
| `TestResourceRemovalRequiresNoDocumentsAndRestoresOnRollback` | 同上 | 资源删除、修订回滚恢复 |
| `TestPackageFieldRemovalAndRollback` | `internal/adapter/postgres/integration/deprecation_integration_test.go` | 真库 JSONB 清理、CASCADE、回滚恢复 |
| `TestPackageResourceRemovalAndRollback` | 同上 | 真库资源删除、物理表映射清理、回滚 |
| 既有安装/回滚集成套件 | 同上 | 扩展式升级无回归 |
| `TestMigrateIsRepeatableAndSerialized` | `internal/adapter/postgres/integration_test.go` | 迁移并发/重复执行；000020 的 `ADD COLUMN IF NOT EXISTS` 幂等 |

命令：

```bash
make test
METAWEAVE_TEST_DATABASE_URL='postgres://metaweave@localhost:5432/metaweave_test?sslmode=disable' make test-integration
```
