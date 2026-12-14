# S7-002 元数据发布快照 DTO 化

- 状态：已完成
- 日期：2026-12-13
- 关联：ADR-041、DEF-005、META-001

## 目标

把元数据发布快照从散落的 `map[string]any` 断言收敛为显式类型，统一解析与
错误语义，保持既有快照 JSON 与数据库存储兼容。

## 交付内容

- `internal/domain/metadata/snapshot.go`：
  - `Snapshot`/`SnapshotPackage`/`SnapshotResource`/`SnapshotField`/
    `SnapshotRelation` DTO，JSON 键与旧快照一致。
  - `DecodeSnapshot`：缺失字段取零值、未知字段忽略、类型错误返回
    `decode snapshot`；`Encode` 输出 JSONB 映射。
  - `Resource`、`ResourceByID`、`FieldsFor` 与 `SnapshotField.Field()`。
- `internal/app/metadata/service.go`：`buildSnapshot` 用 DTO 构造并 `Encode`
  落库；`extractResourceUISchema` 改走 DTO；删除 `mapSlice`/`asString` 等
  断言辅助。
- `internal/app/document/schema_applier.go`：`extractFields` 与
  `extractMasterDetailRelations` 改走 DTO，删除 `fieldFromMap`。
- `internal/app/metadata/install.go`：升级 expand-only 校验与种子回放改走
  DTO；错误按 `ErrInstallConflict` 返回。
- 删除不再使用的 `relationToMap`、`stringField` 等快照断言辅助。

## 兼容与错误边界

| 场景 | 行为 |
|---|---|
| 历史快照缺少可选字段 | 取零值，无需迁移 |
| 快照含未知字段 | 忽略，支持滚动升级 |
| 字段类型错误 | 返回解析错误；UI 为 404/校验错误，升级为冲突错误 |
| 快照缺少资源 | `ErrNotFound`（UI）或明确 “not found in snapshot” |

## 测试证据

| 用例 | 位置 | 覆盖 |
|---|---|---|
| `TestSnapshotDecodeAcceptsJSONBShape` | `internal/domain/metadata/snapshot_test.go` | JSONB 形状、数值排序、策略字段 |
| `TestSnapshotDecodeRejectsTypeErrors` | 同上 | 类型错误稳定失败 |
| `TestSnapshotDecodeToleratesOldAndUnknownFields` | 同上 | 旧快照零值、未知字段忽略 |
| `TestSnapshotEncodeRoundTrip` | 同上 | 编码/解码往返、空 seeds 省略 |
| 既有发布/安装/物理表/种子测试 | `internal/app/metadata`、`internal/app/document` | 行为无回归 |
| `PostgreSQL` 集成套件 | `internal/adapter/postgres/integration` | 真库快照落库与重新加载 |

命令：

```bash
GOCACHE=/tmp/mw-gocache GOMODCACHE=/tmp/mwmods go test ./... -count=1
GOCACHE=/tmp/mw-gocache GOMODCACHE=/tmp/mwmods go vet ./...
METAWEAVE_TEST_DATABASE_URL='postgres://metaweave@localhost:55432/metaweave_test?sslmode=disable' \
  GOCACHE=/tmp/mw-gocache GOMODCACHE=/tmp/mwmods \
  go test -tags integration ./internal/adapter/postgres/integration/ -count=1
```

## 非目标

- 发布审批流与缓存切换（META-001 剩余项）。
- 快照版本号/迁移框架；当前以“只追加字段”为兼容策略。
