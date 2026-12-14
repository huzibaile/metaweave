# ADR-041 元数据发布快照 DTO 化

- 状态：已接受
- 日期：2026-12-13
- 关联：META-001、DEF-005、S7-002、ADR-019、ADR-024

## 背景

元数据发布快照以 `map[string]any` 存入 PostgreSQL JSONB，并在发布、安装、
文档物理表应用、UI Schema 提取、升级校验和种子回放之间传递。各消费点重复做
类型断言：字段拼错得到零值、类型错误被静默忽略，问题延迟到运行时或集成测试
才暴露。S4–S7 又持续向快照追加字段（默认值、公式、字段策略），需要显式契约。

## 决策

1. **显式 DTO**：在 `internal/domain/metadata/snapshot.go` 定义
   `Snapshot`、`SnapshotPackage`、`SnapshotResource`、`SnapshotField`、
   `SnapshotRelation`，JSON 键与既有快照完全一致（含 `seeds`）。
2. **统一边界**：发布与安装用 DTO 构造快照并经 `Encode()` 落库；所有消费点
   先 `DecodeSnapshot(raw)` 再读取，禁止直接索引 `map[string]any`。
3. **解析语义**：
   - 缺失的可选字段取零值，兼容历史快照，不做版本迁移。
   - JSON 未知字段忽略，支持滚动升级期间的新旧代码并存。
   - 类型不匹配返回 `decode snapshot` 错误，不再静默降级；调用方按各自语义
     转换为 `ErrNotFound`/`ErrValidation`/`ErrInstallConflict`。
4. **存储不变**：数据库列仍为 JSONB，仓储接口仍以 `map[string]any` 读写；
   DTO 只在应用层边界生效，避免驱动序列化差异和迁移。
5. **派生能力**：`Resource/ResourceByID/FieldsFor` 提供查找，`SnapshotField.Field()`
   转换为领域字段，消除 `fieldFromMap` 的重复断言。

## 后果

- 正面：快照字段变更只有一个契约位置；字段拼写/类型错误在加载时暴露；UI、
  物理表、升级校验和种子回放共享解析行为。
- 代价：每次消费点解析一次 JSON（数据量小，可接受）；快照字段必须同时更新
  DTO 与构造点。
- 兼容：既有快照 JSON 键不变；历史快照缺字段取零值；未知字段忽略。若未来
  需要删除/重命名键，必须先保留旧字段或引入版本迁移。

## 备选方案

- **保持 map + 校验函数**：仍会散落断言，且无法提供编译期字段名检查，放弃。
- **数据库列改为结构化类型**：需要驱动自定义编解码和迁移，收益与风险不匹配，
  放弃。
