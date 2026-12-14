# S3-012：工作流定义版本化与包内同步

- 状态：已完成
- 日期：2026-12-14
- 关联：[ADR-050](../02-architecture/adr/ADR-050-workflow-definition-versioning.md)、DEF-016、WF-001

## 交付

1. 迁移 `000026_workflow_definition_versions.sql`：
   - `mw_workflow.version`、`mw_workflow.active`；
   - 唯一索引 `(resource_id, logical_id, version)` 与部分唯一索引 `(resource_id, logical_id) WHERE active`；
   - `mw_workflow_instance.workflow_version` 并按定义回填。
2. 仓储：
   - `CreateDefinitionVersion` 在同一事务内停用旧版本并插入新版本；
   - `GetDefinitionByResourceLogical`、`ListDefinitionsByResource` 只读取 active；
   - 移除 `UpdateDefinition`，定义只追加不原地修改。
3. 包种子：
   - `seeding.Sink.UpsertWorkflow` 内容相同直接跳过，内容变化创建 `version+1`；
   - 比较仅覆盖名称、初始状态、状态与迁移，忽略 ID、版本和时间。
4. 实例：
   - 启动时写入 `workflowVersion`；
   - 实例继续以启动时的定义 ID 查找状态机。
5. 接口：定义 JSON 自动返回 `version`，实例 JSON 返回 `workflowVersion`。

## 跨环境与回滚

- 发布：包 manifest 的 `seeds.workflows` 即定义快照；同一包安装到不同环境得到相同逻辑内容。
- 重复安装：内容一致时零新版本，适配幂等部署。
- 升级：追加新版本，旧实例不变。
- 回滚：重新安装旧包会追加一个内容与旧版本相同的新版本；不删除或改写历史行。

## 测试与验证

```sh
go test ./internal/app/workflow ./internal/adapter/seeding
make check
```

- `TestStartBindsDefinitionVersion` 验证实例版本绑定。
- `TestDefinitionContentEqualIgnoresIdentityAndTimestamps` 验证幂等比较。
- 本机 PostgreSQL 未启动，集成级升级测试未执行；迁移与仓储 SQL 已通过编译，需在具备测试库的环境补跑一次安装→改定义→升级→旧实例读取的集成用例。

## 边界

- 历史版本暂不提供管理 API 与归档策略。
- 包安装只比较流程内容；`resourceId` 映射仍由安装器按包内资源标识解析。
