# S4-003：包内权限与工作流种子分发

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-10
> 风险级别：R3（涉及安装事务、权限与工作流运行时配置）
> 关联需求：PKG-001、IAM-001、META-001
> 关联决策：ADR-026
> 关闭暂缓项：DEF-037

## 1. 背景与目标

S4-001 的清单只分发元数据 contract，S4 样板安装后仍需人工配置角色、授权和工作流（DEF-037）。本任务按 ADR-026 让行业/应用包随清单携带种子：

- `roles`：权限角色（key 为清单内别名，name 为全局角色名）；
- `grants`：角色在包内资源上的 allow/deny 授权；
- `workflows`：资源绑定的工作流定义（状态、迁移、权限提示）。

要求：与元数据同一事务安装；升级幂等刷新；停用保留；回滚恢复；失败整包回滚。

## 2. 验收标准

1. 清单 `seeds` 通过校验：角色 key 唯一、grant 的 role 必须声明、resource 必须是本包资源、工作流 resource/初始态/状态/迁移自洽；非法清单在安装前失败且错误可定位。
2. 安装在真库的事务内写入角色、授权、工作流；任一写入失败时不留下种子、元数据或 revision（整包回滚）。
3. 未配置种子安装器但声明种子时安装失败（fail closed）。
4. 同版本同清单重装为幂等 no-op；升级按身份刷新角色描述、授权效果与工作流状态/迁移，不产生重复行。
5. 停用/重新启用不删除种子；回滚到含种子的 revision 时恢复该 revision 的种子（角色描述、工作流状态回到旧版本）。
6. 安装审计记录种子数量；安装日志保持成功/失败完整。
7. 单元测试覆盖校验、安装、缺安装器、回滚；集成测试在真 PostgreSQL 上覆盖安装→升级→回滚→停用/启用全链路；`-race` 通过。
8. 文档：ADR-026、本执行文档、DEF-037 关闭、矩阵与 README 同步。

## 3. 任务分解

| # | 任务 | 产物 |
|---|---|---|
| 1 | 清单模型与校验：`seeds` 段、别名解析规则 | `internal/domain/metadata/manifest_seeds.go`、`manifest.go` |
| 2 | 元数据服务：`SeedSink` 接口、安装事务内同步、审计计数、快照记录 seeds、回滚恢复 | `internal/app/metadata/seeds.go`、`service.go`、`install.go` |
| 3 | 仓储扩展：角色按名查询/更新；工作流按资源+逻辑 ID 查询/替换 | `internal/domain/{permission,workflow}/repository.go`、`internal/adapter/postgres/{permission,workflow}` |
| 4 | 种子安装器：角色/授权/工作流 upsert | `internal/adapter/seeding/sink.go` |
| 5 | 装配：安装器注入元数据服务 | `cmd/metaweave/main.go` |
| 6 | 测试：校验/安装/回滚单元 + 真库集成 | `*_test.go` |
| 7 | 文档与治理 | ADR-026、S4-003、DEF-037、矩阵、README |

## 4. 风险与缓解

- **角色全局命名**：种子角色名不带包前缀会与其他包冲突；ADR 明确要求使用命名空间前缀，后续可演进为 `(package,key)` 身份。
- **工作流定义替换**：升级可能让旧实例当前状态失效；以 Expand-only 约束和状态码稳定约定缓解，迁移旧实例不在本切片。
- **回滚快照兼容**：旧 revision 无 `seeds` 时回滚不动种子，行为已在 ADR 记录。
- **事务边界**：种子写入复用 dbtx 环境事务，与 schema/revision 同一事务；仓储层不得自行开新事务（`UpdateDefinition` 内部 RunInTx 在环境事务中退化为直通）。

## 5. 验证命令

```bash
make fmt-check vet unit test build
go test -race ./internal/app/metadata ./internal/domain/metadata
go test -tags integration ./internal/adapter/postgres/integration -run 'PackageSeed'
```

## 6. 交付记录

**实现范围**：

- 清单 `seeds`：`ManifestSeeds{roles,grants,workflows}`，校验角色 key/名称唯一、grant 角色与资源解析、工作流状态机自洽；`Manifest.Validate` 末尾统一校验。
- 元数据服务：`SeedSink` 接口、`WithSeedSink` 选项；安装事务在 schema 应用后同步种子；审计含 `seedRoles/seedGrants/seedWorkflows`；快照写入 `seeds`；`RollbackPackage` 在事务内按快照回放种子。
- 仓储：`permission.Repository.GetRoleByName/UpdateRole`；`workflow.Repository.GetDefinitionByResourceLogical/UpdateDefinition`（替换 states/transitions）；授权复用既有 upsert。
- 种子安装器 `internal/adapter/seeding`：角色按全局名 upsert、授权 upsert、工作流按 `(resource,logicalId)` 创建或替换；`main.go` 注入。
- 无数据库迁移（复用现有唯一约束）。

**测试证据**：

- `go test ./...` 全绿；`go vet ./...`、`go build ./...` 通过。
- 单元：`TestManifestValidateSeeds`（合法/未知角色/未知资源/非法效果/final 迁移/重复 key）；`TestInstallPackageSeedsInstalled`（别名解析为真实资源 ID、种子调用）；`TestInstallPackageSeedsRequireSink`（fail closed）；`TestRollbackReappliesSeeds`（安装→升级→回滚后角色描述回到旧值）。
- 集成：`TestPackageSeedInstallation` 覆盖安装→角色/授权/工作流落库→升级刷新→回滚恢复→停用保留。
- `-race` 与真库集成命令见第 5 节。
