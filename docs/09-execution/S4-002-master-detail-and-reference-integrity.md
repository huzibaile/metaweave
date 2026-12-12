# S4-002：主子文档、引用完整性与聚合公式

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-10
> 风险级别：R3（涉及写入事务、引用完整性与公式求值）
> 关联需求：FRM-001、FRM-002、META-001
> 关联决策：ADR-025
> 关闭暂缓项：DEF-020

## 1. 背景与目标

S4-001 交付了包安装基座，但 S4 两个样板所需的主子表、汇总公式与引用完整性仍是缺口（DEF-020）。本任务按 ADR-025 以通用能力补齐：

- `master_detail` 关系的定义、快照与运行时物化；
- 主子文档单事务嵌套写入与"整体替换"更新语义；
- reference 字段的写入存在性校验与删除保护；
- 聚合公式函数（sum/count/min/max/avg）。

不实现：物理外键列、级联删除、跨包引用、组织数据范围、列表查询。

## 2. 验收标准

1. 清单可声明 `master_detail` 关系并通过安装；owner 字段缺失、非 reference、非 required 或指向错误资源时安装失败且错误可定位。
2. 创建主文档时携带明细数组，主子在同一事务内提交；任一行非法（未知字段、必填缺失、公式错误、引用不存在）则整体回滚，主表不残留。
3. 更新主文档可整体替换明细：带 id 行按版本更新、无 id 行插入、缺失行软删除；payload 不带关系键时明细不变；非草稿主文档拒绝修改明细。
4. 主文档汇总公式 `sum(items,"amount")` 等读到逐行公式计算后的明细值；明细行公式先算、汇总后算；引用未知关系名或明细字段在发布校验与运行时都被拒绝。
5. reference 字段写入不存在/已删除的目标返回 `ErrReferenceMissing`；软删除被引用的目标返回 `ErrReferenced`；停用包的目标返回拒绝。
6. 删除含未删除明细的主文档返回 `ErrHasChildren`；软删除明细后主文档可删除。
7. 主子写入的审计按主文档记录一次，包含明细增删改计数。
8. 单元测试覆盖嵌套创建/替换/回滚/引用/删除保护/聚合；集成测试在真 PostgreSQL 17 上覆盖完整主子流程；`-race` 通过。
9. 文档：ADR-025、本执行文档、DEF-020 状态更新、追踪矩阵与 README 同步。

## 3. 任务分解

| # | 任务 | 产物 |
|---|---|---|
| 1 | 迁移：relation.owner_field、table_column.reference_resource_id、mw_resource_table_relation | `migrations/000011_s4_master_detail.sql` |
| 2 | 元数据：ManifestRelation.ownerField、Relation.OwnerField、发布校验、快照含 relations | `internal/domain/metadata/*`、`internal/app/metadata/service.go` |
| 3 | 文档域：ColumnMapping.ReferenceResourceID、ResourceTable.Relations、TableRelation、SchemaRepository/RecordRepository 扩展 | `internal/domain/document/*` |
| 4 | 适配器：schema applier 物化关系与引用目标；仓储 ListByOwner/ListReferencesTo | `internal/app/document/schema_applier.go`、`internal/adapter/postgres/document/*` |
| 5 | 公式：聚合内置函数与依赖收集 | `internal/domain/formula/eval.go`、`plan.go` |
| 6 | 服务：嵌套写入、替换语义、引用校验、删除保护、children 视图 | `internal/app/document/service.go` |
| 7 | HTTP：错误映射（400/409）与路由不变 | `internal/adapter/httpapi/v1/document_handler.go` |
| 8 | 测试：单元 + 集成 + `-race` | `*_test.go` |
| 9 | 文档与治理 | ADR-025、S4-002、DEF-020、矩阵、README |

## 4. 风险与缓解

- **引用检查的并发窗口**：写入校验与目标查询在同一事务内完成，无法完全消除“检查后目标被并发删除”的窗口；物理外键评估留待 DEF-003。
- **明细整体替换的规模**：单次请求明细行数受现有请求体上限约束；批量边界登记 DEF-002。
- **聚合公式性能**：明细行数受单文档边界限制，先求值后聚合；大明细优化（触发器/物化）留待性能证据。
- **升级兼容**：旧版本快照不含 relations，applier 对缺失关系按空处理；旧表已由 S4-001 创建，迁移只加列/加表，幂等。

## 5. 验证命令

```bash
make fmt-check vet unit test build
go test -race ./internal/domain/formula ./internal/app/document
go test -tags integration ./internal/adapter/postgres/integration -run 'Document|MasterDetail'
```

## 6. 交付记录

**实现范围**（同任务分解，文件全部落盘）：

- 迁移 `migrations/000011_s4_master_detail.sql`：`mw_relation.owner_field`、`mw_table_column.reference_resource_id`、`mw_resource_table_relation`。
- 元数据：`Relation.OwnerField`、`RelationKind`（含兼容 `self`）、快照 `relations`、发布校验（owner 字段、同源唯一、引用目标同包）。
- 文档运行时：`SchemaRepository.CreateTableRelation/ListReferencesTo`、`RecordRepository.ListByOwner/ExistsReference`、`SchemaApplier` 物化关系与引用目标列。
- 文档服务：嵌套写入（事务内建主+插明细）、整体替换（更新/插入/软删除）、先明细后主公式的求值、children 视图、引用写入校验、删除保护（`ErrHasChildren`/`ErrReferenced`）。
- 公式：`sum/count/min/max/avg` 聚合函数与 `CollectionContext`；发布校验允许关系名进入公式作用域。
- HTTP：`ErrHasChildren`/`ErrReferenced` → 409，`ErrReferenceMissing`/`ErrInvalidChildren`/`ErrInvalidReference` → 400。

**测试证据**：

- `go vet ./...`、`go build ./...`、`go test ./...` 全绿。
- `go test -race ./internal/app/... ./internal/domain/...` 通过。
- 本地真实 PostgreSQL 19（`METAWEAVE_TEST_DATABASE_URL='postgres://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable'`）：
  - `go test -tags integration ./internal/adapter/postgres/integration -count=1` 全绿；
  - 新增 `TestMasterDetailAndReferenceIntegrity` 覆盖：关系物化、主子创建（明细逐行公式 2*10+3*5 → 汇总 35）、整体替换、`ErrHasChildren`、清空明细后删除。
- 单元：`internal/app/document/service_test.go` 新增 5 个主子/引用用例；`internal/domain/formula/eval_test.go` 新增聚合与错误用例。

**遗留**：

- 跨包 reference、物理外键、级联删除、组织数据范围与关系编辑 UI 仍按 ADR-025 非目标暂缓（DEF-020 关闭判据已按"受控完整性"口径满足）。
- 删除主文档依赖明细先被删除；"级联删除/占用提示"留待产品确认。
- 文档列表已由 [S3-004](S3-004-document-list-query.md) 交付；按关系查询与聚合仍属 DEF-019。

## 补充（2026-12-11）：明细独立写入后的聚合刷新

主文档写入路径会重算聚合公式；明细行经明细资源接口独立新增、修改、删除时不经过主文档写入，聚合值会滞后。按 ADR-027 补齐：

- 迁移 `000013` 为 `mw_resource_table_relation.child_table_name` 建索引；
- `SchemaRepository.ListParentTables` 按明细表反查主表；
- `document.Create/Update/Delete` 在明细写入的同一事务内重算所有父表聚合，仅当聚合值变化时递增父版本；
- 派生值重算不写审计，理由见 ADR-027；
- 单元 `TestChildWriteRefreshesParentAggregates`、集成 `TestChildWritesRefreshParentAggregates` 覆盖新增/修改/删除三条路径。
