# ADR-060：AI 异步慢任务队列与离线评测趋势看板

- 状态：已接受
- 日期：2026-12-19
- 决策者：架构负责人、开发负责人、运维负责人
- 关联：[S6-001](../../09-实施/S6-001-模型网关与受控AI动作.md)、[S6-009](../../09-实施/S6-009-AI动作离线评测.md)、[S6-012](../../09-实施/S6-012-AI工具执行.md)、[S9-007](../../09-实施/S9-007-AI异步任务与离线评测看板.md)、DEF-049
- 关系：在既有 AI 动作、权限/配额与审计、离线评测 CLI 之上，新增持久化异步任务与评测留存聚合；不改变同步动作契约，不把 AI 调用放入业务数据库事务。

## 背景

S6-001 的受控 AI 动作在模型网关内同步执行并受动作超时限制；S6-009 只产出一次性 JSON 评测报告，没有按日/版本的留存与趋势。DEF-049 要求为批量索引、长文档处理与定期评测提供持久化异步任务、有界重试/租约、任务状态查询，以及可按日、按版本对比的评测看板；失败/延迟/成本需可观测并在发布验收时作为证据。原有运维接口只认单一凭证且 `/ai/*` 尚无路由，需要在同一服务中区分用户任务接口与运维只读/写入接口。

## 决策

1. **持久化队列采用 PostgreSQL，不引入外部队列**：迁移 `000035_ai_async_eval.sql` 新增 `mw_ai_async_job` 与 `mw_ai_eval_run`。任务表保存 `action_id/action_name/principal_id/idempotency_key/status/attempts/max_attempts/confirmed/input_hash/input_payload/invocation_id/lease_owner/lease_expires_at/available_at/last_error/tokens/时间戳`；部分唯一索引 `(action_id, idempotency_key) WHERE idempotency_key IS NOT NULL` 保证入队幂等，`(status, available_at, created_at)` 服务领取与重试。输入经 JSON Schema 校验并以哈希入队；终态清除 `input_payload`、`last_error` 截断 512 字节，异步任务响应永不序列化输入与租约字段（`json:"-"`）。
2. **入队走既有权限与审计，不绕过动作定义**：`POST /api/v1/ai/actions/{name}/enqueue` 需要已认证用户；服务层复用 AI 动作权限决策（拒绝记 `ai.job.enqueue` deny 审计并返回 403）、`RequiresConfirmation` 需 `confirmed=true`、输入按动作 `InputSchema` 校验；`maxAttempts = min(definition.MaxRetries+1, 4)`。同动作 + 主体 + 幂等键已存在时返回原任务，不做第二次执行；首次入队事务内写允许审计。
3. **租约 worker 在进程内运行，状态机有界**：`internal/app/ai/async.go` 的 `RunWorker` 循环 `RunWorkerOnce`，以 `lease_owner` 与状态条件更新领取任务（默认租约 90s、轮询 2s、重试基数 1s、上限 30s）；执行记录关联 `invocation_id`，失败按 `2^(attempts-1)` 退避并回到 queued，超过 `max_attempts` 进入 failed 并写错误；终态写 `ai.job.<outcome>` 摘要审计（不含输入明文）。主进程在 background WaitGroup 中启动 worker，随优雅停机退出；任务领取采用 `FOR UPDATE SKIP LOCKED` 支持多实例竞争同一队列。
4. **评测留存与聚合由服务端完成**：`POST /api/v1/ai/eval-runs` 接收离线评测结果，校验 suite/version/capability 非空、`passed+failed=total`、计数/成本/延迟非负，缺省补齐 id/时间/`report={}`，计算 `passRate=passed/total`；`GET /api/v1/ai/eval-runs` 列表不返回 `report` 明细；`GET /api/v1/ai/eval-dashboard?suite=&days=` 默认 30 天、上限 365、最多读取 5000 条，按 UTC 日期聚合趋势点（runs/passed/total/passRate/平均延迟/输入输出 token/微美元成本），按版本聚合对比（最新时间、capability/provider/model 取最新记录），versions 按最新时间倒序。`cmd/metaweave-eval` 新增 `-version/-server/-token/-input-price/-output-price`，报告包含 `costMicroUsd`，可显式 POST 到服务端留存；未指定 `-server` 时保持离线不联网。
5. **运维接口使用独立令牌与独立分发**：`GET /ai/jobs`（分页/过滤/计数四键固定）、`POST /ai/eval-runs`、`GET /ai/eval-runs`、`GET /ai/eval-dashboard` 以 `X-Operations-Token`（或 `Authorization: Bearer <METAWEAVE_OPERATIONS_TOKEN>`，显式 X 令牌优先）保护，未配置令牌 403 `operations_disabled`、错误令牌 403 `operations_forbidden`。运维路由在用户 JWT 认证中间件之前由独立 `opsRouter` 分发：用户 JWT 不能解锁运维接口；运维令牌也不能访问普通业务接口；通过后服务层注入 `system:operations` 主体写入审计，忽略客户端 `X-Actor-ID` 伪造。写操作审计失败时拒绝执行。
6. **运营可观测性与前端内存令牌**：worker 输出 `metaweave_ai_async_job_total{status}`、`metaweave_ai_async_job_duration_seconds`、队列积压 gauge `metaweave_ai_async_jobs{status}`，评测留存更新 `metaweave_ai_eval_pass_rate`、`metaweave_ai_eval_cost_micro_usd`、`metaweave_ai_eval_avg_latency_ms`。Web 工作台 `/ai-ops` 的「AI 运维」页仅在组件内存保存运维令牌，不写 localStorage/sessionStorage/cookie，刷新/离开即回登录页；失败令牌提示无数据展示，任务响应不出现输入负载。

## 被否决的备选

- **引入 Redis/RabbitMQ/Kafka 作为队列**：增加部署依赖，离线交付与事务一致性变复杂；当前规模 PostgreSQL SKIP LOCKED 足够且便于备份恢复。
- **同步执行慢任务或把模型调用放进业务事务**：长耗时占用数据库事务/连接，超时不可恢复；持久化队列将模型调用与业务写入解耦。
- **浏览器直接调用评测 CLI 或由前端聚合趋势**：无法留存与版本对比，且会让运维令牌暴露给非运维用户；服务端聚合是单一数据源。
- **把运维令牌与用户 JWT 混为一个认证器**：用户令牌不应具备运维权限，运维令牌也不应成为登录凭据；独立 opsRouter 避免中间件先 401 拦截脚本/浏览器场景。

## 影响与未纳入

- 后端：`migrations/000035_ai_async_eval.sql`、`internal/domain/ai/operations.go`、`internal/app/ai/async.go`、`internal/adapter/postgres/ai/operations_repository.go`、`internal/adapter/httpapi/v1/{ai_ops_handler,operations,handler,workflow_handler,retention_handler,action_handler}.go`、`cmd/metaweave/main.go`、`cmd/metaweave-eval/main.go`。
- 前端：`AiOpsView.vue`、`api.ts/types.ts`、路由/导航、`client.ts` 运维头支持、时间百分比/成本格式化与单测。
- 未纳入：通用定时编排（cron）、分布式 worker 自动扩缩容、任务优先级/取消、跨动作共享限流、外部模型供应商真实评测与告警阈值值守（沿用 S6-009/S6-012）、AI RAG 自动接入异步索引。
- 文档：本 ADR、[S9-007](../../09-实施/S9-007-AI异步任务与离线评测看板.md)；关闭登记册 DEF-049；更新需求追踪矩阵 AI-001 与 DEF-049 行。

## 验证

- Go 单测：`internal/domain/ai/operations_test.go`、`internal/app/ai/async_test.go`、`internal/app/ai/operations_test.go`（入队权限/确认/Schema/幂等、租约/重试/终态、评测聚合与成本）、`internal/adapter/httpapi/v1/{ai_ops_handler,operations_auth}_test.go`（路由、权限、审计主体、token 隔离）。
- Go 集成测试：`internal/adapter/postgres/integration/ai_operations_integration_test.go`（真实 PostgreSQL 迁移、领取租约、幂等、评测留存与版本聚合）。
- CLI/评测：`cmd/metaweave-eval` 单测（成本计算与 `-server` 上报）；真实后端 E2E `ai-ops.real.spec.ts` 4 条与全量 22 passed。
- 前端：`make web-check`（类型检查/lint/vitest/构建 embed）。
