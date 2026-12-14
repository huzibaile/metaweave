# S4-001：包清单与安装机制

> 类型：工程实施任务　版本：v0.1.0　状态：已交付（待真库集成验证）　创建日期：2026-12-10
> 风险级别：R3（涉及元数据发布原子性、版本解析与运行时可见性切换）
> 关联需求：PKG-001、META-001、OPS-001、AUD-001
> 关联决策：ADR-024

## 1. 背景与目标

S1–S3 的元数据内核只能通过逐条 API 手工注册对象，没有可交付、可版本化、可依赖解析的包制品。本任务按 ADR-024 实现包清单与安装机制，使行业包/应用包可以单文件安装、升级、停用、回滚，并全程留痕。S4 的两个业务样板（采购申请、设备维修工单）将以包清单形式交付，作为通用性门禁的验证载体。

本任务只交付安装基座，不实现样板内容。

## 2. 用户与使用场景

平台运营/实施工程师应能：

1. 将一个 JSON 清单 `POST /api/v1/packages/install` 完成安装，得到新版本与锁定依赖清单。
2. 重复提交同一清单得到相同结果，不产生重复对象或新版本。
3. 依赖缺失、版本不满足、字段类型变更、删除字段等冲突在安装前失败，错误可定位到包、对象与版本，且留痕可查。
4. 用更高版本清单升级已安装的包（仅增量演进）。
5. 停用某个行业包使其资源在运行时不可解析，之后可重新启用，数据不受影响。
6. 将包回滚到任一历史已发布版本。
7. 查询某包的全部安装/升级/回滚/停用记录。

## 3. 范围

- `internal/platform/semver`：语义化版本与合取范围解析（手写，无新依赖）。
- 清单领域模型与校验：`internal/domain/metadata/manifest.go`（资源/字段/关系声明、依赖、兼容性块）。
- 安装应用服务：`internal/app/metadata/install.go`，复用暂存表 + `PublishPackage` 事务骨架。
- 迁移 `000009_s4_package_installation.sql`：`mw_package.disabled_at`、新表 `mw_package_install`。
- HTTP 端点：install / deactivate / reactivate / rollback / installations 列表。
- 清单 JSON Schema 文档：`docs/03-engineering/package-manifest-schema.md`。
- 单元测试（semver、清单校验、冲突规则、停用可见性）与真实 PostgreSQL 集成测试（安装→升级→停用→回滚全链路、失败留痕）。

## 4. 非目标

- 采购申请、设备维修工单样板内容（S4-004/S4-005）。
- 包签名、SBOM、许可校验、在线/离线仓库（S5 供应链，登记 DEF 项）。
- 数据迁移文件、Go 扩展制品、多文件目录包。
- 字段删除与类型变更（Contract 机制，登记 DEF 项）。
- 客户扩展覆盖合并规则与 UI 扩展点（S4 后续任务）。
- 权限策略、工作流定义随包分发（样板任务评估后另行登记）。

## 5. 设计与约束

- 决策细节以 ADR-024 为准；关键约束复述：
  - 依赖必须先安装、已发布、未停用；范围必须有上限；预发布版本不被稳定范围匹配。
  - 升级仅 Expand：字段/资源集合只增不减，`required` 只能放宽，类型与 kind 不可变。
  - `customer_extension` 命名空间必须 `x_` 前缀；`kernel` 不可经清单安装。
  - 安装/升级/回滚在同一事务内完成暂存 upsert、版本、发布指针与物理结构；失败整体回滚。
  - 停用立即影响运行时解析（fail-closed），不删除任何数据。
  - 冲突失败在单独事务补记 `mw_package_install` failed 记录。
- 所有标识符沿用 `ValidateIdentifier` 白名单；清单大小经 HTTP 层 `MaxBytesReader` 限制。
- 审计事件：`package.install`、`package.upgrade`、`package.rollback`、`package.deactivate`、`package.reactivate`，资源种类 `mw_package`。

## 6. 输入、处理与输出

### API

- `POST /api/v1/packages/install` — 请求体为清单 JSON；返回 `{package, version, revisionId, lockedDependencies, idempotent}`。
- `POST /api/v1/packages/{namespace}/deactivate` / `reactivate` — 空请求体。
- `POST /api/v1/packages/{namespace}/rollback` — `{"version":"x.y.z"}`。
- `GET /api/v1/packages/{namespace}/installations` — 按时间倒序。

### 错误契约

- 400 `invalid_input`：清单结构/版本/范围非法。
- 404 `not_found`：命名空间或回滚目标版本不存在。
- 409 `conflict`：依赖不可满足、降级、同版不同摘要、Expand 违规、重复逻辑 ID、`x_` 前缀违规。响应体携带 `conflicts` 数组（包、对象、原因）。
- 410 `disabled`（运行时解析路径）：包已停用。

## 7. 验收标准

1. 空环境安装清单成功，重复安装同版同摘要幂等返回，同版不同摘要 409。
2. 依赖缺失/版本不满足/自依赖分别 409/409/400，且 `mw_package_install` 留有 failed 记录。
3. 升级新增字段成功；删除字段、改类型、`required` 收紧均 409 且暂存与发布指针不变。
4. 停用后该包资源的文档 CRUD 与 UI Schema 返回停用/未发布错误；重新启用后恢复；数据行不受影响。
5. 回滚到历史版本后，UI Schema 与文档解析使用旧版本定义；再次回滚到最新版恢复。
6. 安装记录端点按时间倒序返回全部操作（含失败）。
7. `go vet ./...`、`go test ./...`、`go test -race ./...` 与集成测试全部通过。

## 8. 关联文档更新

- 追踪矩阵 PKG-001 行更新为"部分实现"。
- 暂缓工作登记册新增：包签名/SBOM/仓库（DEF-035）、Contract 结构删除机制（DEF-036）、包内权限/工作流种子分发（DEF-037）、多文件目录制品（DEF-038）。
- README 文档索引同步（并补齐 S3-002/S3-003/ADR-022/ADR-023 缺失条目）。

## 9. 交付记录（2026-12-10）

- 代码：`internal/platform/semver`（语义化版本与范围解析）、`internal/domain/metadata/manifest.go`（清单模型与校验）、`internal/app/metadata/install.go`（安装/升级/停用/启用/回滚/日志服务）、`internal/adapter/httpapi/v1/install_handler.go`（5 个安装端点）、迁移 `000009`（disabled_at + mw_package_install）与 `000010`（revision manifest_digest）。
- 语义要点：同版同摘要幂等 no-op、同版不同摘要 409；扩展式升级仅允许新增与放宽；停用 fail-closed 阻断运行时 schema 解析；所有拒绝路径记入安装日志。
- 测试：`go build/vet/test ./...` 与 `-race` 全部通过；新增单元用例覆盖依赖、升级五规则、幂等、停用/启用、回滚与失败日志；HTTP 层 mock 测试覆盖端点与错误映射。
- **待验证**：`TestPackageInstallLifecycle`（`internal/adapter/postgres/integration/install_integration_test.go`）已随 `-tags integration` 编译通过，但本机无 PostgreSQL 运行时（Docker/brew 均不可用），真库执行待 N100 测试机上线后补跑；届时状态转为"已交付"。
