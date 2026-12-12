# S4-004：采购申请样板包

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-10
> 风险级别：R2（只新增样例清单与测试，不改变内核语义）
> 关联需求：FRM-001、FRM-002、META-001、DOC-001
> 关联决策：ADR-024、ADR-025、ADR-026
> 样板清单：`samples/purchase-request/package.json`

## 1. 背景与目标

S4 的通用性门禁要求"行业包可在不改内核源码的情况下安装和停用，升级不覆盖客户扩展"。S4-001～S4-003 已交付包安装、主子文档/聚合公式、包内种子，但还缺少一个用公开能力组装的真实样板来证明门禁。本任务交付采购申请样板包：

- 一个仅由清单 JSON 组成的行业包（无 Go 代码、无内核分支）；
- 主表 + 明细、金额/税额公式、必填、提交审批、乐观锁与审计；
- 角色/授权/工作流种子随安装分发；
- 在真实 PostgreSQL 上跑通完整流程的可执行测试。

不实现：组织数据范围、列表查询、复杂跨字段规则语言、物理外键（分别登记 DEF-010、DEF-019、DEF-021、DEF-003）；列表查询已在 [S3-004](S3-004-document-list-query.md) 补交。

## 2. 验收标准

1. `samples/purchase-request/package.json` 通过清单校验并可在空库安装，安装过程不修改任何内核代码。
2. 安装后：主表/明细表、`master_detail` 关系、公式列、两个角色及授权、审批工作流全部存在；重复安装同版本为 no-op。
3. 创建主文档携带两行明细，明细逐行公式先算，主表 `sum` 汇总与税额、价税合计正确。
4. 文档乐观锁冲突返回 `ErrVersionConflict`。
5. 工作流按种子定义流转：申请人提交、审批人批准、越权拒绝；终态不可再迁移。
6. 审计记录覆盖文档创建与工作流迁移。
7. 文档记录样板边界（组织范围、列表、跨字段规则、明细整体替换、种子升级语义）。

## 3. 任务分解

| # | 任务 | 产物 |
|---|---|---|
| 1 | 编写样板清单（资源、字段、公式、关系、种子） | `samples/purchase-request/package.json` |
| 2 | 样板使用说明与边界 | `samples/purchase-request/README.md` |
| 3 | 工作流定义按资源查询（样板演示需要拿到种子工作流 ID） | `GET /workflows?resourceId=` |
| 4 | 字段默认值落到列映射（明细 `tax_rate=0.13` 需要） | 迁移 000012、文档服务默认值应用 |
| 5 | 公式算术接受十进制字符串（JSON 传输保持精度） | `internal/domain/formula/eval.go` |
| 6 | 可执行验证：安装→角色→主子→公式→并发→审批→审计 | 集成测试 `TestPurchaseRequestSamplePackage` |
| 7 | 文档与索引 | 本执行文档、README、追踪矩阵 |

## 4. 风险与缓解

- **公式输出精度**：计算结果是十进制值，写入 JSONB 时按有限小数编码为 JSON number，回读可能经过 float 表示；原始输入（数量/单价/税率）以字符串保存，公式每次写入重算。需要长期精确金额存储时单独立项（与 DEF-003 一起评估）。
- **种子升级兼容性**：工作流升级替换定义，旧实例 `currentState` 不迁移；样板文档明确要求状态码稳定（ADR-026）。
- **样板膨胀**：样板只依赖公开能力；出现采购/维修专用逻辑时应改为公式/动作扩展，而不是加内核分支。

## 5. 验证命令

```bash
make fmt-check vet unit build
go test -race ./internal/domain/formula ./internal/app/document ./internal/app/workflow
METAWEAVE_TEST_DATABASE_URL='postgres://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags integration ./internal/adapter/postgres/integration -run 'PurchaseRequestSample|PackageSeed|MasterDetail'
```

## 6. 交付记录

- 清单与说明：`samples/purchase-request/package.json`、`samples/purchase-request/README.md`。
- 平台补齐（样板暴露出的两个真实缺口）：
  - 字段默认值此前只存在于元数据快照，文档服务不应用；现由 `mw_table_column.default_value`（迁移 `000012_s4_column_defaults.sql`）随列映射落库，创建/嵌套写入时按类型解析应用（`internal/app/document/service.go`）。
  - 公式算术此前不接受字符串数值，JSON 传输的小数无法参与 `qty * unit_price`；`toDecimal` 现接受 `string`/`StringValue`，同时保持 `"a" + "b"` 的字符串拼接语义。
- 新增 `GET /workflows?resourceId=`（服务/仓储/HTTP），让样板可以在不查数据库的情况下拿到种子工作流定义。
- 集成测试 `TestPurchaseRequestSamplePackage`：真实 PostgreSQL 空库安装样板清单 → 种子角色指派 → 主子创建并断言 `35 / 4.55 / 39.55` → 乐观锁冲突 → 越权审批 403 → 批准 → 审计行数。
- 单元测试：`TestCreateAppliesFieldDefaults`、`TestEvalTreatsDecimalStringsAsNumbers`；`go vet`、全量单测与 `-race` 通过。
- 已知边界（样板 README 与本节同步）：组织数据范围 DEF-010、列表查询（已由 S3-004 交付列表/排序/分页）、复杂跨字段规则 DEF-021、明细分页 DEF-002、金额长期精度 DEF-003。
