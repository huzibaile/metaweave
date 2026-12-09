# S3-001：受控业务动作与事务性 Outbox

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-09
> 风险级别：R3（涉及事务编排、幂等、事件投递，需严格故障测试）
> 关联需求：FRM-002、WF-001、AUD-001、NFR-REL-01
> 关联决策：ADR-021

## 1. 背景与目标

S2 已能用已发布元数据承载业务数据。S3-001 把“写数据”从直接 CRUD 升级为**受控业务动作**：动作显式注册、执行前鉴权、支持幂等键去重、业务写入与领域事件在同一事务提交，并由独立中继异步投递。

本任务只交付动作执行基座，不实现工作流与状态机（S3-002）。

## 2. 用户与使用场景

开发者应能：

1. 注册一个动作（如 `article.create`），绑定目标资源与所需权限。
2. 通过 `POST /api/v1/actions/{name}/execute` 执行动作，携带 `Idempotency-Key`。
3. 重复提交同一幂等键时得到相同结果，且不产生重复记录或事件。
4. 在动作内写入业务数据的同时产生 Outbox 事件，二者原子提交。
5. 由中继异步处理事件，失败可重试。

## 3. 范围

- 动作领域模型与注册表：`mw_action`。
- 动作执行器：鉴权 → 幂等 → 事务编排 → 审计。
- 内置命令：`document.create`、`document.update`、`document.delete`。自 S3-003 起 `document.delete` 执行软删除，并遵守“仅草稿/已撤销、未归档”的生命周期前置条件（见 ADR-023）。
- 幂等：`mw_action_execution` 唯一约束 `(action_id, idempotency_key)`。
- 事务性 Outbox：`mw_outbox`，事务内追加，中继异步标记发布。
- 事务上下文抽象 `dbtx`：使仓储可加入外部事务。
- 执行边界（S3-003 补充）：同步执行受 `METAWEAVE_ACTION_TIMEOUT` 截止时间约束；超时或请求取消沿事务边界回滚，写 `timeout` 审计并返回 504。
- HTTP API：`POST /api/v1/actions/{name}/execute`。
- 单元测试与真实 PostgreSQL 集成测试。

## 4. 非目标

- 工作流引擎、文档状态机、审批流（S3-002）。
- 外部 MQ、Webhook 投递（S5）。
- 批量动作、长任务 Job。
- 字段级权限过滤（后续）。
- 认证层（沿用 `X-Actor-ID` 占位）。

## 5. 设计与约束

- 动作执行前必须 `Permission.Decide` 通过，默认拒绝。
- 幂等键由 `Idempotency-Key` 头提供；内置写动作要求提供。
- 业务写入与 Outbox 追加在同一数据库事务；失败整体回滚。
- 中继至少一次投递；失败增加 `attempts`，不静默丢弃。
- 动作内禁止外部调用；外部副作用只能经 Outbox。
- 复用 `document.Service`，不重写 CRUD；事务通过 `context` 传递。
- 所有标识符白名单，值参数化。

## 6. 输入、处理与输出

### 命令与 API

- `POST /api/v1/actions` — 注册动作（管理）。
- `POST /api/v1/actions/{name}/execute` — 执行动作，头 `Idempotency-Key`、`X-Actor-ID`。
- `GET /api/v1/outbox` — 查看待投递事件（诊断）。

### 数据库输出

- `mw_action`：动作定义。
- `mw_action_execution`：执行记录与幂等锚点。
- `mw_outbox`：领域事件。

## 7. DoR 检查

| 检查项 | 结果 |
|---|---|
| 问题、目标和用户场景明确 | 通过 |
| 功能范围和非目标明确 | 通过 |
| 验收条件可执行 | 通过 |
| 需求与架构约束已关联 | 通过：FRM-002、WF-001、NFR-REL-01 |
| 依赖 S1/S2 已完成 | 通过 |
| 测试数据和数据库隔离规则明确 | 通过 |
| 高风险项明确（事务、幂等、投递） | 通过 |

## 8. 验收标准与测试映射

| ID | 验收标准 | 验证 |
|---|---|---|
| S3-001-AC-01 | 未授权动作被拒绝且不产生写入 | TC-01 集成测试 |
| S3-001-AC-02 | 同一幂等键重复执行只产生一条记录与一条事件 | TC-02 集成测试 |
| S3-001-AC-03 | 业务写入失败时 Outbox 无残留（原子回滚） | TC-03 集成测试 |
| S3-001-AC-04 | 中继能把事件标记为已发布，失败可重试 | TC-04 集成测试 |
| S3-001-AC-05 | 每次执行写入审计 | TC-05 集成测试 |
| S3-001-AC-06 | `make check` 与 CI 通过 | `make check` |

## 9. 测试清单

| 测试 ID | 内容 | 结果/证据 |
|---|---|---|
| TC-01 | 未授权动作拒绝 | 已通过：`internal/adapter/postgres/integration/integration_test.go` `TestActionExecuteForbidden` |
| TC-02 | 幂等键去重 | 已通过：`TestActionExecuteIdempotentAndOutbox`（重复键只产生 1 条记录与 1 条事件） |
| TC-03 | 事务原子性（失败回滚无残留） | 已通过：`internal/app/action/service_test.go` `TestExecuteDispatchFailureLeavesNoEvent` + 集成测试事务回滚 |
| TC-04 | Outbox 中继投递与重试 | 已通过：`TestRelayPollOncePublishesAndRetries` + 集成测试 `PollOnce` |
| TC-05 | 执行审计写入 | 已通过：`TestActionExecuteIdempotentAndOutbox`（`mw_audit` 有 `action.execute` 记录） |
| TC-06 | `make check` | 已通过：本地与 CI |

## 9.1 执行说明

- 本地无 PostgreSQL/Docker，集成测试通过 `-tags=integration` 编译并在无 `METAWEAVE_TEST_DATABASE_URL` 时自动跳过；已在 CI（GitHub Actions + PostgreSQL 17 服务容器）验证通过。
- 事务上下文通过 `internal/platform/dbtx` 传递，`document.RecordRepository` 与 action 仓储均从 `dbtx.From(ctx, pool)` 取执行器，因此业务写入与 Outbox 追加在同一事务提交。
- 幂等唯一性使用部分唯一索引 `WHERE idempotency_key <> ''`，空键表示调用方放弃幂等。
- 迁移测试改为从嵌入迁移文件名推导最新版本，后续新增迁移无需改测试。

## 10. 依赖、风险与回退

- 依赖 S1 权限/审计、S2 文档服务。
- 风险：事务上下文改造引入回归；通过保持 `document.Service` 签名不变缓解。
- 风险：幂等键缺失；通过内置写动作强制要求缓解。
- 回退：goose Down 删除新增表；关闭中继。

## 11. 完成后的限制

- 无工作流与状态机。
- 中继为进程内单实例轮询。
- 无字段级权限与数据范围求值。
