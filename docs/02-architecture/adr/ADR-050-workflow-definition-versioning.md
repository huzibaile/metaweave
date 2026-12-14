# ADR-050：工作流定义不可变版本与包内同步

- 状态：已接受
- 日期：2026-12-14
- 决策者：架构负责人、开发负责人
- 关联：[ADR-022](ADR-022-s3-workflow-and-state-machine.md)、[S3-012](../09-execution/S3-012-workflow-definition-versioning.md)、DEF-016

## 背景

S3-002 的工作流定义存放在 `mw_workflow`，包安装升级时原地替换状态与迁移。实例只引用定义 ID，因此升级可能改变运行中实例的语义；同一逻辑流程也无法保留历史版本，跨环境回滚没有可比较的版本标识。

## 决策

1. **定义不可变、按版本追加**：`mw_workflow` 增加 `version` 与 `active`。一个 `(resource_id, logical_id)` 同时只有一个 `active` 版本；内容变化时停用旧行并插入新行，旧行的状态、迁移和 ID 保留。
2. **实例绑定启动时版本**：`mw_workflow_instance` 增加 `workflow_version`，创建实例时写入定义的 `version`。实例始终按启动时的定义 ID 解释，不使用“当前最新版本”重放历史。
3. **包内同步幂等**：工作流仍随包 manifest 的 `seeds.workflows` 交付。安装/升级时先比较名称、初始状态、状态集和迁移集；内容相同不产生新版本，内容变化才追加版本。包重复安装不会制造空版本。
4. **跨环境可重复**：包 JSON 是流程定义的发布快照；目标环境安装同一包得到相同逻辑定义。回滚通过重新安装旧包生成一个与旧内容相同的新版本实现，不修改历史版本。
5. **查询语义**：按资源列出的接口只返回 `active` 版本；按 ID 读取（实例驱动）可读取任意历史版本。

## 后果

- 运行中实例不会被包升级改变语义；升级后新实例使用新版本。
- 回滚不删除数据，历史版本长期保留；需要后续归档策略。
- 包安装器不再调用 `UpdateDefinition`，该可变更新路径已移除。
- 当前迁移为 `000026_workflow_definition_versions.sql`；回滚迁移会丢失版本列与历史版本区分，仅用于开发环境。

## 验证

- `TestStartBindsDefinitionVersion`：实例持久化 `workflowVersion=1`。
- `TestDefinitionContentEqualIgnoresIdentityAndTimestamps`：仅标识/版本/时间变化不产生新版本，迁移变化产生新版本。
- 全量 `make check` 通过。
