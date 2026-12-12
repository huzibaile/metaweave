# S1-003：元数据发布校验范围清单

> 类型：治理澄清　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（内部测试/预集成）
> 关联需求：META-001、DEF-032
> 关联：[ADR-019](../02-architecture/adr/ADR-019-s1-metadata-permission-kernel.md)、[ADR-025](../02-architecture/adr/ADR-025-s4-master-detail-and-reference-integrity.md)

## 1. 目标

把“发布时校验全部规则”从未定义清单变为显式清单：每条规则标记已实现或正式放弃，并让测试与清单一一对应（DEF-032）。

## 2. 已实现规则

| # | 规则 | 失败语义 | 测试 |
| --- | --- | --- | --- |
| V1 | 同一资源内字段 `logicalId` 唯一 | `ErrValidation: duplicate field logicalId` | `TestPublishRejectsDuplicateFieldLogicalIDs` |
| V2 | 公式引用的字段/关系名必须存在 | `ErrValidation: references unknown field` | `TestValidateForPublishRejectsUnknownFormulaRef` |
| V3 | 公式依赖必须无环 | `ErrValidation`（`formula.Plan`） | `TestValidateForPublishRejectsCycle`、`TestValidateForPublishAcceptsAcyclicFormulas` |
| V4 | 公式字段不得声明 `unique`/`indexed` | `ErrValidation: cannot be unique or indexed` | `TestValidateForPublishRejectsFormulaIndexes` |
| V5 | 关系名不得与源资源字段名冲突 | `ErrValidation: collides` | `TestValidateForPublishRejectsRelationFieldCollision` |
| V6 | 关系名在包内唯一 | `ErrValidation: duplicate relation` | `TestValidateRelations`（关系校验组） |
| V7 | 关系 kind 受支持 | `ErrValidation: unsupported kind` | 同上 |
| V8 | 关系源/目标必须是包内资源；非 self 关系源目标不同 | `ErrValidation` | 同上 |
| V9 | 引用字段目标必须在包内 | `ErrValidation: outside this package` | 同上 |
| V10 | master_detail 的 owner 字段必须存在、为必填 reference 且指向源资源 | `ErrValidation` | 同上 |
| V11 | 同一 owner 字段只能被一个关系绑定；非 master_detail 不得声明 owner | `ErrValidation` | 同上 |

实现位置：`internal/app/metadata/service.go` 的 `validateForPublish`/`validateRelationsForPublish`；V4、V5 为本次补齐。

## 3. 正式放弃或延期规则

| 规则 | 处置 | 理由 |
| --- | --- | --- |
| 字段 `name`（展示名）包内唯一 | 放弃 | 展示名允许重复，不参与寻址；强制唯一会妨碍多语言/同义命名。 |
| 默认值类型与字段类型一致性 | 延后 | 运行时 `parseFieldDefault` 已做类型校验；发布期重复校验收益低，待 DTO 化（DEF-005）时统一。 |
| 样例数据随包校验 | 放弃 | 样例不是运行时契约，且会显著增加包体积与校验成本。 |
| 公式表达式静态类型检查 | 延后 | 当前为动态求值；类型错误在首次写入时返回 `ErrInvalidFieldValue`，需先冻结类型系统。 |
| 跨包引用存在性 | 放弃 | 包按命名空间独立演进；跨包引用由安装期依赖图与运行期解析负责（ADR-024）。 |
| UI 布局、i18n 完整性 | 放弃 | 属于前端制品校验，见 DEF-034。 |
| JSONB 索引执行计划验证 | 放弃 | 由 DBA/运维在数据量增长后评估，见 DEF-003/S4-006。 |
| 包命名空间/资源逻辑 ID 全局唯一 | 已由数据库唯一约束承担 | 重复注册在写库时失败，无需发布期重复扫描。 |

## 4. 验证

```bash
go test ./internal/app/metadata/ -run 'TestPublish|TestValidateForPublish|TestValidateRelations'
go test ./... && go vet ./... && make check
```

2026-12-13 实测：新增 V4/V5 测试与既有发布测试全绿；全量单测、`go vet`、`make check` 通过。

## 5. 关闭证据

- 提交：`feat(metadata): freeze publish validation scope`。
- 清单与测试一一对应（V1–V11）；放弃/延期规则均给出理由与去向。
