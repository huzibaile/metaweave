# S2-002：文档生命周期与批处理收敛

> 类型：可维护性重构　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（内部测试/预集成）
> 关联需求：DOC-001、DEF-004、DEF-007
> 关联：[ADR-020](../02-architecture/adr/ADR-020-s2-crud-and-formula-engine.md)

## 1. 目标

在不改变状态机、乐观锁、事务边界、逐条结果和错误契约的前提下：

1. 将提交、撤销、归档、取消归档、软删除、恢复的公共写流程收敛为唯一实现（DEF-004）。
2. 将 `Batch` 的 switch 分派改为动作注册表（DEF-007）。

## 2. 生命周期唯一流程

`internal/app/document/service.go` 新增：

```go
func (s *Service) mutateLifecycle(
    ctx context.Context, resourceID, targetID, actor, event string,
    before, after map[string]any, mutate func(context.Context) error,
) error
```

职责固定为：

1. `runInTx` 开启事务；
2. 执行具体状态变更（`SetDocStatus`/`SetArchived`/`SoftDelete`/`Restore`，删除还包含 `refreshParentAggregates`）；
3. 尽力写审计（审计失败不中断业务）；
4. 统一经 `mapRecordError` 分类错误。

`transition`、`setArchived`、`Restore`、`Delete` 均改为调用该助手，各自只保留加载、状态守卫与版本校验。`mapRecordError` 新增唯一约束冲突到 `ErrDuplicateValue` 的映射，避免恢复时被包装成内部错误。

## 3. 批处理动作表

```go
func (s *Service) batchActions() map[string]func(
    context.Context, *domain.ResourceTable, string, int64, string,
) error
```

注册 `submit`、`cancel`、`archive`、`unarchive`、`delete` 五个动作；未知动作在进入逐条循环前拒绝，行为与原“首条即返回未知动作”一致。批量上限 50、逐条独立事务、结果顺序与单条错误文本不变。`TestBatchActionRegistryCoversLifecycle` 锁定注册表完整性。

## 4. 行为保持清单

| 维度 | 是否变化 |
| --- | --- |
| 状态守卫与错误优先级 | 不变 |
| 乐观锁版本校验 | 不变 |
| 状态变更 + 审计同事务 | 不变 |
| 审计失败不阻断业务 | 不变 |
| 批处理 50 条上限、逐条隔离、结果顺序 | 不变 |
| 未知批处理动作 | 仍返回 `ErrInvalidBatchAction`，且不执行任何条目 |
| 删除的子行/引用守卫与父聚合刷新 | 不变 |

## 5. 验证

```bash
go test ./... && go vet ./... && make check
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration -count=1 ./internal/adapter/postgres/integration/
```

2026-12-13 实测：全量单测、真库集成、`go vet`、`make check` 通过；生命周期与批处理测试未改断言。

## 6. 关闭证据

- 提交：`refactor(document): converge lifecycle mutation and batch dispatch`。
- 代码：`mutateLifecycle` 为唯一生命周期写流程；`batchActions` 为唯一动作分派表。
- 测试：`TestBatchReportsPerItemResults`、`TestBatchActionRegistryCoversLifecycle`、生命周期/审计/集成测试全绿。
