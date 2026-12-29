# S9-010 受控 DSL 动作与有界异步 Job 实施记录（DEF-022）

> 文档编号：S9-010　版本：v1.0.0　状态：已完成　完成日期：2026-12-20
> 关联需求：DEF-022　关联 ADR：[ADR-064](../02-架构/决策记录/ADR-064-受控DSL动作与有界异步Job.md)

## 1. 目标与范围

为 DEF-022「通用脚本动作与长任务 Job」交付后端最小完整切片：按用户确认的默认方案，不开放任意脚本，只提供白名单受控 DSL；任务以有界 worker 异步执行，并具备持久化状态、幂等、配额拒绝、取消、进度、超时重试、租约恢复和审计。实现独立放在 `domain/app/adapter-postgres/httpapi` 的 automation 文件/包中，未触碰其他模块的共享装配文件；中央接线由 lead 在集成时完成。

不在本期：前端页面、任意代码执行、HTTP/文件/命令动作、定时周期、任务优先级、跨任务 DAG、动态扩缩容与指标看板。不修改登记册/需求矩阵状态。

## 2. 落地内容

### 2.1 迁移与领域模型

- **`migrations/000036_automation_jobs.sql`**：goose `Up` 新建 `mw_automation_job`，字段包含 `id`、`principal_id`、可空 `idempotency_key`、`name`、`dsl jsonb`、`input jsonb`、`request_hash`、`status`、`attempt`、`max_attempts(1..3)`、`timeout_ms(1..60000)`、`progress(0..100)`、`result jsonb`、`error`、`cancel_requested`、`worker_id`、`lease_expires_at`、`available_at`、`created_at`、`updated_at`、`started_at`、`finished_at`。CHECK 限制状态、尝试次数不超过上限、幂等键长度；部分唯一索引 `(principal_id, idempotency_key)` 排除 NULL/空串；另建领取 `(status, available_at, created_at, id)`、本人列表 `(principal_id, created_at DESC, id DESC)`、活跃配额部分索引与租约回收部分索引。`Down` 逆序删除全部索引与表，可回滚。
- **`internal/domain/automation/model.go`**：`Status` 及其 `Valid/Terminal/CanTransition`；`Job`（camelCase JSON、可选时间/结果、请求指纹仅内部使用）、`Clone`、`ListFilter.Normalize`（默认 50、上限 100、非法状态/负数拒绝）、`Quota{MaxActive}`、`RecoverAction`、`RecoveredJob` 与 `Store` 接口。
- **`internal/domain/automation/dsl.go`**：DSL 白名单解析、静态验证与规范化；`ParseInput`、`ValidateInputs`、运行期操作数类型/边界规则。拒绝未知 op/字段、任意脚本、未定义变量/输入、重复/非法字段、超过步数/等待/大小限制的 DSL。

### 2.2 DSL 语义与边界

- 步骤数组 1..20 步，≤5 个 `wait`；仅允许 `op/var/as/value/left/right/equals`。操作：`set/add/sub/mul/div/concat/assert/wait/fail`。`set`/算术/`concat` 可通过 `var` 或 `as` 定义/覆盖变量；只能引用此前已定义的变量。输入字段必须在提交时存在。
- 操作数：有限数值（绝对值 ≤`1e15`）、原样字符串（≤4096 字节）、布尔、单键 `{"var":"x"}`、单键 `{"input":"field"}`。**不实现字符串模板插值**；含 `{{var}}` 的字符串按字面量处理（已测）。输入最多 32 键，字符串≤4096 字节。
- `add/sub/mul/div` 做浮点运算，运行期拒绝非数值、除零、`NaN/Inf`、结果绝对值超 `1e15`；`div` 字面量除零在提交时即拒绝。`concat` 仅接受字符串且总字节≤4096。`assert` 在 `equals`（默认 `true`）成立时继续，否则确定性失败。`wait` 为非负整数 ≤2000ms，期间按小间隔轮询取消并响应执行超时。`fail` 可带消息（默认 `automation step failed`）。
- 总超时 `timeoutMs` 默认 15000、范围 1..60000；`maxAttempts` 默认 1、范围 1..3。DSL 规范化后≤32 KiB，最终成功结果 JSON 也≤32 KiB。执行器仅纯计算 + 上下文等待，无 `eval`/反射/网络/文件/进程入口。
- 确定性失败（断言、`fail`、运行期类型错误/除零）直接 `failed`，不重试；仅**执行超时**重试。每步后进度为 `(已完成步数*100/总步数)` 并写心跳；取消在步骤边界和 `wait` 轮询处生效。

### 2.3 服务、worker 与审计

- **`internal/app/automation/service.go`**：`NewService(store, AuditWriter, Options)`。
  - `Submit(ctx, principalID, idempotencyKey, SubmitRequest)`：校验名称/幂等键/重试/超时/DSL/输入，规范化 DSL，计算 SHA-256 请求指纹，创建 queued Job。同主体同非空幂等键同指纹返回既有 Job（即使已终态），不同指纹返回 `ErrIdempotencyConflict`；非空键超 128 字符拒绝；空键不合并。提交时按主体 `queued + running` 计数，达到 5 个即 `ErrQuotaExceeded`（过期 running 仍计数，直到恢复改状态）。存储错误与审计事件（含提交拒绝）按 ADR-064 处理。
  - `Get/List/Cancel`：仅本人可见/可取消，他人返回 `ErrForbidden`，不存在 `ErrNotFound`；List 去除 `dsl/input/result` 并返回非 nil 切片。queued 取消立即 `canceled`；running 取消仅置 `cancelRequested` 并等待 worker 在检查点取消。重复取消已终态任务不报错，按现状返回并记 `cancel_ignored`。
  - 审计通过可选 `AuditWriter`（`Write(ctx, audit.Record) error`，与既有 `audit.Record` 兼容）尽力写入，失败经 `Options.OnError` 报告，不阻断/回滚已提交状态。
- **`internal/app/automation/worker.go`**：
  - `RunWorker(ctx, WorkerOptions)` 循环 `RunWorkerOnce`；`WorkerID` 为空自动生成，单轮 `Concurrency` 默认 1、上限 16，租约默认 2 分钟，轮询默认 500ms，重试基数 250ms、上限 30s，恢复批量默认 50、上限 500。上下文取消后返回 nil，交由停机逻辑收尾。
  - `RunWorkerOnce` 先恢复过期租约，再领取可执行任务。领取时写 worker/attempt/租约，可执行前若已有取消请求则直接 canceled。启动、每步进度、重试、取消、终态、租约丢失/恢复与关停中断均记 `automation.job.*` 审计。
  - 执行成功 `FinishJob`；确定性失败直接 failed；超时且仍有尝试则 `RetryJob` 回到 queued（退避可领取时间），耗尽则 failed；取消则 canceled；关停/ctx 取消导致的中断保留 running 供租约恢复。租约丢失（旧 worker 写入被拒）不再修改任务，记 `lease_lost`。
- **`internal/app/automation/executor.go`**：DSL 解释器、逐步进度心跳、超时/取消分类与结果 JSON 上限检查；等待通过可配置小轮询间隔检查取消，不 sleep 到不可取消。
- **`internal/app/automation/memory_store.go`**：并发安全内存 `MemoryStore`，实现同一 `Store` 契约，供单测确定性地推进时钟、领取、租约恢复与并发提交；与 PostgreSQL 实现的配额（严格计 queued/running）、幂等冲突、租约 fencing 和恢复语义对齐。

### 2.4 PostgreSQL 仓储

- **`internal/adapter/postgres/automation/repository.go`**：`NewRepository(pool)` 实现 `Store`。
  - `CreateJob`：事务内 `pg_advisory_xact_lock(hashtextextended(principal,0))` 串行化同主体提交；查非空幂等键（同指纹返回原 Job、不同指纹冲突），统计 queued/running 配额，插入并回读。唯一索引冲突时返回幂等冲突/明确错误。
  - `GetJob`、`ListJobs`（主体、状态/limit/offset、按创建倒序）、`ClaimJob`（`FOR UPDATE SKIP LOCKED`，到期且 queued、attempt<maxAttempts；写租约/worker/attempt/started）、`HeartbeatJob`（租约 fencing，更新进度/租约）、`FinishJob`、`RetryJob`（attempt 条件、退避、取消优先）、`CancelJob`（queued 立即终态，running 置标记，终态幂等返回）、`RecoverExpired`（过期 running 事务内按顺序锁定，恢复为 retry/fail/cancel 并返回动作）。所有写路径返回更新后的完整 Job；租约不匹配返回 `ErrLeaseLost`。
- **`internal/adapter/postgres/automation/integration_test.go`**：`//go:build integration`，仅在测试数据库（最多 60s 连接超时、校验库名以 `_test` 结尾）运行；全量应用仓库迁移，每个测试前清理表。覆盖真实 PostgreSQL 下单 worker/服务闭环、领取/心跳/完成/重试/租约丢失 fencing、queued 取消与所有权/非法 ID、过期租约恢复、并发配额与幂等、并发领取无重复及 worker 端到端。

### 2.5 HTTP handler

- **`internal/adapter/httpapi/v1/automation_handler.go`**：定义 `AutomationService` 接口和 `func (h *Handler) registerAutomationRoutes(svc AutomationService)`；不引用 Handler 上任何新字段，未中央接线时包仍可编译。路由在既有 `/api/v1` 组内以相对路径注册，全部经 `requireActor` 取主体。
  - `POST /automation/jobs`：JSON 顶层只接受 `name/dsl/input/maxAttempts/timeoutMs`；`Idempotency-Key` 头可选；成功 202 返回完整 Job。
  - `GET /automation/jobs/{id}`（本人，200）、`POST /automation/jobs/{id}/cancel`（本人，200）、`GET /automation/jobs?status=&limit=&offset=`（本人，200，`{"items":[...]}`，不含 dsl/input/result）。
  - 提交入口拒绝非 `application/json`、未知顶层字段、多个 JSON 值、>1 MiB 请求体；列表拒绝非整数/越界 limit/offset 或非法 status。错误映射：非法输入 400、越权/他人 403、不存在 404、幂等冲突 409、配额 429、其他 500（不泄露内部细节）。
- **`internal/adapter/httpapi/v1/automation_handler_test.go`**：5 条测试，覆盖真实服务+httptest 的提交→查询→列表→取消闭环、畸形/超大/未知字段/任意脚本风格载荷拒绝、领域错误映射、请求参数与 `Idempotency-Key` 透传（fake service）、nil 服务不注册路由。

## 3. 接口速查

| 方法 | 路径 | 主体 | 说明 |
|---|---|---|---|
| POST | `/api/v1/automation/jobs` | 当前登录主体 | body `{name, dsl, input?, maxAttempts?, timeoutMs?}`，可选 `Idempotency-Key`；202 Job |
| GET | `/api/v1/automation/jobs/{id}` | 仅本人 | 200 完整 Job；他人 403，不存在 404 |
| POST | `/api/v1/automation/jobs/{id}/cancel` | 仅本人 | 200 最新 Job；queued 立即 canceled，running 置 cancelRequested |
| GET | `/api/v1/automation/jobs?status=&limit=&offset=` | 仅本人 | 200 `{items:[Job]}`，默认 50/上限 100，列表省略 dsl/input/result |

Job 响应字段（camelCase）：`id/principalId/idempotencyKey/name/dsl/input/status/attempt/maxAttempts/timeoutMs/progress/result/error/cancelRequested/workerId/leaseExpiresAt/availableAt/createdAt/updatedAt/startedAt/finishedAt`。状态：`queued/running/succeeded/failed/canceled`。提交失败为 400/403/409/429/500。

示例请求（输入 `{"price":10}`）：

```json
{
  "name": "calculate-invoice",
  "input": {"price": 10},
  "maxAttempts": 2,
  "timeoutMs": 5000,
  "dsl": [
    {"op": "set", "var": "total", "value": {"input": "price"}},
    {"op": "mul", "var": "total", "left": {"var": "total"}, "right": 2},
    {"op": "concat", "var": "stdout", "left": "total=", "right": "20"},
    {"op": "wait", "value": 100},
    {"op": "assert", "left": {"var": "total"}, "right": 20, "equals": true}
  ]
}
```

成功结果形如 `{"variables":{"total":20,"stdout":"total=20"}}`；字符串字面量原样拼接，不做模板插值。

## 4. 验证记录（2026-12-20）

前置：`export GOCACHE=$PWD/.gocache GOMODCACHE=$PWD/.tmp/gomod`；PostgreSQL 测试库为本机 `.tools/postgresql-19.0.0-aarch64-apple-darwin/bin` 管理的 `metaweave_test`，未被本记录创建或修改端口。

| 验证项 | 命令/环境 | 实际结果 |
|---|---|---|
| 领域 DSL 单测（5 条） | `go test -count=1 ./internal/domain/automation` | `ok`（静态拒绝脚本/未知字段/超限、规范化与类型保持、字符串不插值、输入边界和引用检查） |
| 应用/worker 单测（17 条） | `go test -count=1 ./internal/app/automation` | `ok`（DSL 算术/断言/fail、幂等/指纹/主体隔离、严格配额、16 类失败/取消/超时重试/租约恢复/关停中断/列表投影/审计失败不丢状态/退避上限等） |
| HTTP handler + 整个 v1 包（5 条新增测试） | `go test -count=1 ./internal/adapter/httpapi/v1` | `ok`（真实服务 httptest 生命周期、畸形/超大/未知字段拒绝、错误映射、fake 参数透传、nil 服务无路由） |
| PostgreSQL 集成（7 条） | `METAWEAVE_TEST_DATABASE_URL=postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable go test -tags integration -count=1 -v ./internal/adapter/postgres/automation` | `PASS`，`ok ... 0.739s`；全量 goose 迁移 `000038_workflow_countersign.sql`、`000039_dms_document_links.sql` 成功，migrated to version 39；包括 5.1 后严格配额改动再跑无标签结果仍为 `ok 0.803s` |
| 并发校验 | 集成测试中 12 个 goroutine 同时以配额 2 提交不同幂等键；6 个 goroutine 同时领取 | 恰好 2 个提交成功、10 个 `ErrQuotaExceeded`；同 Job 仅被领取一次；同一幂等键并发只落一行（断言见集成测试） |
| 静态检查 | `go vet ./internal/domain/automation ./internal/app/automation ./internal/adapter/postgres/automation ./internal/adapter/httpapi/v1`；`go vet -tags integration ./internal/adapter/postgres/automation` | 通过（无输出，退出码 0） |

注：集成测试通过标准入口 `internal/adapter/postgres.Migrate` 应用全量迁移；期间曾因共享迁移 `000038` 的 goose `StatementBegin` 问题受阻，lead 修复后已复跑通过。自动化模块自身的真实 PostgreSQL 测试文件为 `internal/adapter/postgres/automation/integration_test.go`，不是其他模块的测试目录。

## 5. 中央接线（留给 lead，本切片未修改共享文件）

1. **Handler/Services 字段与调用**：在 `internal/adapter/httpapi/v1/handler.go` 的 `Services` 增加一个字段（复用 automation_handler.go 已定义的 `AutomationService` 接口），在 `Handler` 增加对应小写字段，并在 `NewHandler` 创建 `h` 时赋值、注册路由：

```go
type Services struct {
    // 既有字段 ...
    Automation AutomationService
}

type Handler struct {
    // 既有字段 ...
    automation AutomationService
}

// NewHandler 中，在创建 h 时追加：
//     automation: services.Automation,
// 并在 h 完成构造后调用（svc 为 nil 时不注册任何自动化路由）：
h.registerAutomationRoutes(h.automation)
```

2. **main 装配**：使用已有的 pgxpool（`database`）、审计服务（`auditService`，其 `Write(context.Context, audit.Record) error` 直接满足 `AuditWriter`）与后台 WaitGroup（`background`/`relayContext`）。新增 import `appautomation "github.com/huzibaile/metaweave/internal/app/automation"` 与 `postgresautomation "github.com/huzibaile/metaweave/internal/adapter/postgres/automation"`；仓储与服务构造如下（包别名可按 main 现有风格调整）：

```go
automationRepo := postgresautomation.NewRepository(database)
automationSvc := appautomation.NewService(automationRepo, auditService, appautomation.Options{})
```

`Options{}` 使用默认值：`Now=time.Now`、每主体并发活跃最多 5、租约 2 分钟；`OnError` 可留空（worker 错误默认忽略审计旁路错误）或传入记录错误日志的钩子。随后在 `services := httpapi.Services{...}` 中加 `Automation: automationSvc`。启动全局有界 worker（建议按可行配置设一个或少量 goroutine；同一 goroutine 内顺序处理，单个 `Concurrency` 默认 1、上限 16）：

```go
background.Add(1)
go func() {
    defer background.Done()
    if err := automationSvc.RunWorker(relayContext, appautomation.WorkerOptions{
        Concurrency:  2,
        PollInterval: 500 * time.Millisecond,
        RecoveryBatch: 50,
    }); err != nil {
        slog.Error("automation worker stopped", "error", err)
    }
}()
```

每个 `RunWorker`（不论 goroutine 还是进程实例）的 worker ID 必须唯一；`WorkerID` 留空时每次调用自动生成，建议直接留空。`relayContext` 在 `serve` 返回时由既有 `defer stopRelay()` 取消，随后既有 `defer background.Wait()` 等 worker 返回；被中断的 running Job 会保留租约状态，由下一轮/下一次启动的 `RecoverExpired` 恢复。若想显式配置可传 `Lease: 2*time.Minute`、`RetryBase: 250*time.Millisecond`、`RetryCap: 30*time.Second` 等（全为零值时有默认值）。

## 6. 已知边界与后续

- 只交付后端独立模块与 handler；未改 `main.go`/`handler.go`/`cmd`/`web`/`Makefile`，因此在实际二进制中启用前必须完成第 5 节接线；本切片不包含前端。
- 单次执行只在步骤边界、`wait` 轮询及终态提交前协作检查取消/超时；单个纯计算步骤很快但有界，超时精度受调度与检查点影响。进程崩溃或关停时未提交的步骤结果会丢弃并在恢复重试时从头执行（DSL 幂等、无外部副作用）。
- 只重试超时；断言/`fail`/类型/除零等确定性错误不重试。退避和最大尝试次数是硬上限，没有人工重跑/优先级/队列公平性策略。
- 每主体配额严格统计状态为 queued/running 的全部 Job（包含过期租约的 running，直到 worker 恢复改状态）；无 worker 运行时过期 running 会占名额。没有租户级全局 CPU/内存计量或动态扩缩容。
- 审计为尽力而为的旁路写入：失败不阻断 Job 生命周期，依靠 `OnError` 可观测；不提供事务 outbox 或审计重放。列表仅剥离 dsl/input/result，详情返回本人完整 Job；数据库中的 payload 未加密，依赖数据库访问控制。
- 无 `{{var}}` 模板字符串插值，无变量数组/对象、条件分支、循环或外部动作；DSL/输入/结果大小、字符串长度、步数、等待、超时与重试均为固定上界。无管理端跨主体列表、定时触发、跨 Job 编排或指标看板。

## 7. 变更文件

- 新增 `migrations/000036_automation_jobs.sql`
- 新增 `internal/domain/automation/model.go`、`internal/domain/automation/dsl.go`、`internal/domain/automation/dsl_test.go`
- 新增 `internal/app/automation/service.go`、`internal/app/automation/executor.go`、`internal/app/automation/worker.go`、`internal/app/automation/memory_store.go`、`internal/app/automation/service_test.go`
- 新增 `internal/adapter/postgres/automation/repository.go`、`internal/adapter/postgres/automation/integration_test.go`
- 新增 `internal/adapter/httpapi/v1/automation_handler.go`、`internal/adapter/httpapi/v1/automation_handler_test.go`
- 新增 `docs/02-架构/决策记录/ADR-064-受控DSL动作与有界异步Job.md`、`docs/09-实施/S9-010-DEF-022-受控DSL动作与异步Job.md`
