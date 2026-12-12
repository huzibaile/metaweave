# S3-007：字段默认值契约的验证与冻结

> 类型：契约补齐　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（内部测试/预集成）
> 关联需求：DOC-001、DEF-001
> 关联：[ADR-020](../02-architecture/adr/ADR-020-s2-crud-and-formula-engine.md)、[S4-002](S4-002-master-detail-and-reference-integrity.md)

## 1. 背景

`defaultValue` 已进入元数据、发布快照、UI Schema 与列映射，但 DEF-001 一直处于“待决策”，缺少对省略、`null`、显式值、更新、必填和公式顺序的冻结与测试。本项把既有行为明确为契约，并补齐验证；不改变运行时语义。

## 2. 冻结语义

| 场景 | 行为 |
| --- | --- |
| 创建时字段省略 | 使用已发布 `defaultValue`（非空时） |
| 创建/更新时显式 `null` | 视为缺失，使用默认值 |
| 显式值（含零值、空字符串） | 原样保留，默认值不覆盖 |
| 更新时字段省略 | 保留记录现有值（不是默认值） |
| 必填 + 有默认值且缺失 | 先填默认值，再通过必填校验 |
| 必填 + 无默认值且缺失 | `ErrRequiredField` |
| 公式字段 | 永不套用默认值；按依赖顺序重算并覆盖客户端值 |
| 默认值类型转换 | integer→int64；decimal→去空格字符串（保留精度）；boolean→bool；其余→string；非法默认值返回 `ErrInvalidFieldValue` |

默认值来源是发布快照的 `ColumnMapping.DefaultValue`，因此修改默认值需要重新发布包；UI Schema 的 `defaultValue` 与创建时实际填充使用同一快照。

## 3. 验证

```bash
go test ./internal/app/document/ -run TestFieldDefaultSemantics
go test ./internal/app/metadata/ -run TestFieldToMapExposesDefaultValue
go test ./... && go vet ./... && make check
```

2026-12-13 实测：

- `TestFieldDefaultSemantics`：显式值优先、`null` 回退、必填默认值、公式优先于默认值、更新省略保留、更新 `null` 重置。
- `TestCreateAppliesFieldDefaults`（既有）：string/integer/decimal/boolean 默认值与非法默认值拒绝。
- `TestFieldToMapExposesDefaultValue`：UI Schema 暴露 `defaultValue`。
- 既有 `SchemaApplier` 测试覆盖发布快照到列映射的默认值传递。

## 4. 关闭证据

- 测试：上列 4 组用例（含既有）。
- 文档：本执行文档更新 DEF-001 为已关闭。
- 验收：全量单测、`go vet`、`make check` 通过。
