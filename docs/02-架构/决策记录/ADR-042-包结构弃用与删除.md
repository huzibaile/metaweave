# ADR-042 包契约结构的弃用与删除

- 状态：已接受
- 日期：2026-12-13
- 关联：DEF-036、S7-003、ADR-024、ADR-035

## 背景

S4-001 的升级校验只允许扩展式变更：新增资源、字段或关系，放宽约束。已发布
的资源与字段无法删除，长期演进会在每个行业包中积累废弃结构。删除涉及存量
业务数据、下游依赖、物理表映射和回滚语义，不能在升级流程中隐式执行。

## 决策

1. **显式声明**：清单新增 `deprecatedResources`、`deprecatedFields`、
   `removedResources`、`removedFields`、`purgeRemovedData`。删除项必须同时
   出现在删除声明与上一发布快照中，且上一版本必须已标记 `deprecated`；
   `deprecatedResources`/`deprecatedFields` 只能标记存在项，不能与删除项重复。
2. **弃用期**：一次发布只能标记弃用，删除最早在下一个版本执行；这保证消费方
   至少有一个已发布版本可读取旧结构与旧数据。
3. **数据校验**：资源删除要求物理表零文档且无注册动作（`mw_action` 为
   RESTRICT）；字段删除统计 JSONB 中非空值，有值时默认拒绝升级。仅当清单
   显式声明 `purgeRemovedData: true` 时清空这些键。字段删除同步删除
   `mw_table_column` 映射（外键改为 CASCADE），物理表与 JSONB 列保留。
4. **资源级联**：`mw_resource_table.resource_id` 改为 CASCADE，删除资源时清理
   物理表映射；`mw_document.resource_id` 保持 RESTRICT，由零文档校验保证
   不会级联删除业务数据。
5. **审计与回滚**：删除在同一安装事务内写 `package.field.removed` /
   `package.resource.removed` 审计，并新增修订快照。回滚按目标修订恢复缺失的
   资源、字段和关系，并重新映射快照 ID；只做增量恢复，不回删新结构，也不恢复
   已清理的 JSONB 数据，并重新应用目标修订的物理表与列映射。字段策略、动作
   等未纳入快照的配置需显式重放。

## 后果

- 正面：包演进可以收敛废弃结构，且删除必须经过声明、弃用期和数据校验；
  回滚可恢复结构定义，审计保留变更证据。
- 代价：删除是多步流程（弃用→声明→升级），不能一次完成；已 purge 的数据
  不可回滚；有动作的资源需先删除动作。
- 安全：盘古删除规则仍由 manifest 校验、`RemovalInspector` 和数据库外键三层
  共同约束，不提供绕过数据校验的“强制删除”开关。

## 备选方案

- **升级时隐式删除缺失项**：无法区分笔误与删除，且会静默丢数据，放弃。
- **物理表列 DROP**：破坏历史数据、备份恢复与回滚，放弃；采用 JSONB 键清理
  与映射删除。
- **软删除资源并保留映射**：查询路径需全部过滤，且外键与唯一约束复杂化，
  当前收益不足。

## 证据

- 实现：`internal/app/metadata/install.go`、`internal/app/metadata/manifest.go`、
  `internal/adapter/postgres/metadata/repository.go`、`migrations/000020_s7_package_deprecation.sql`。
- 测试：`internal/app/metadata/deprecation_test.go`、
  `internal/adapter/postgres/integration/deprecation_integration_test.go`。
