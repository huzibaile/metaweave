# S1-002：元数据仓储扫描去重

> 类型：可维护性重构　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（内部测试/预集成）
> 关联需求：META-001、DEF-006
> 关联：[ADR-019](../02-architecture/adr/ADR-019-s1-metadata-permission-kernel.md)

## 1. 目标

消除 `scanPackages`、`scanResources`、`scanFields` 中重复的 `rows.Next`/`Scan`/`rows.Err` 收尾逻辑，同时保持查询顺序、空结果（nil 切片）和错误文本不变。

## 2. 实现

- `internal/adapter/postgres/metadata/repository.go` 新增泛型助手 `collectRows[T]`：
  - 统一迭代、扫描、`rows.Err()` 检查；
  - 扫描失败返回 `scan <entity>: %w`，迭代失败返回 `iterate <plural>: %w`，与原文本一致；
  - 空结果保持 `nil` 切片。
- 三个扫描函数只保留各自的 `rows.Scan` 字段绑定与可空引用列处理。

## 3. 行为保持

| 维度 | 是否变化 |
| --- | --- |
| 查询 SQL、列顺序、排序 | 不变 |
| 空结果 | 仍为 `nil` 切片 |
| 扫描错误文本 | 不变（`scan package/resource/field`） |
| 迭代错误文本 | 不变（`iterate packages/resources/fields`） |
| 行资源释放 | 仍由调用方 `defer rows.Close()` 负责 |

## 4. 验证

```bash
go test ./internal/adapter/postgres/metadata/ ./internal/app/metadata/
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration -count=1 ./internal/adapter/postgres/integration/
go test ./... && go vet ./... && make check
```

2026-12-13 实测：全量单测、真库集成、`go vet`、`make check` 通过；未新增行为变化。

## 5. 关闭证据

- 提交：`refactor(metadata): deduplicate repository row scanning`。
- 测试：既有元数据单元测试与 PostgreSQL 集成测试全绿。
- 评审确认：三个扫描函数的重复迭代/收尾逻辑已收敛到唯一实现。
