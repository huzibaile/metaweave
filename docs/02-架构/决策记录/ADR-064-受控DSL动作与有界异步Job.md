# ADR-064：受控 DSL 动作与有界异步 Job

- 状态：已接受
- 日期：2026-12-20
- 决策者：项目组（按用户确认的默认方案）
- 关联：[S9-010](../../09-实施/S9-010-DEF-022-受控DSL动作与异步Job.md)、DEF-022
- 关系：在既有持久化任务、配额与审计经验之上，为 DEF-022 新增独立的声明式 DSL 与异步 Job 后端切片；不开放任意脚本，不改变既有 AI 异步任务契约。

## 背景

DEF-022 希望让用户提交“通用脚本动作”并异步执行、查询进度、取消和重试。若直接执行用户提供的 JavaScript、Lua、Shell 或 Python，就需要隔离进程/容器、逃逸防护、资源计量、解释器供应链治理。默认方案明确不开放任意脚本，改用白名单受控动作 DSL 和有界异步 Job：既能完成常量计算、输入变换、断言与可取消等待，又能把威胁面限制在纯数据解释与自身任务状态内。

## 决策

1. **动作面是声明式数据，不是可执行脚本。** DSL 为 JSON 步骤数组（1..20 步，原始及规范化文本均不超过 32 KiB），只允许步骤字段 `op/var/as/value/left/right/equals` 和固定操作 `set/add/sub/mul/div/concat/assert/wait/fail`。`set` 写常量或操作数，`add/sub/mul/div` 做有限浮点算术，`concat` 拼接字符串，`assert` 比较两个标量，`wait` 协作等待，`fail` 确定性失败。操作数只能是有限数值、字符串、布尔、`{"var":"变量名"}` 或 `{"input":"输入字段"}`；字符串是原样字面量，**不做模板插值**，因此不会从变量/输入生成新的表达式或指令。未知 op、未知步骤字段、未定义变量/输入、错误类型均在提交时拒绝；运行期仍拒绝除零、非数值、`NaN/Inf` 与绝对值超过 `1e15` 的结果。变量名匹配 `[A-Za-z_][A-Za-z0-9_]{0,63}`，可通过 `var` 或 `as` 顺序定义/覆盖，只能引用此前已定义的变量。
2. **所有资源有硬上界。** 提交输入最多 32 个键，值为字符串（≤4096 字节）、有限数值（绝对值 ≤`1e15`）或布尔；DSL 字符串 ≤4096 字节；结果 JSON ≤32 KiB；最多 5 个 `wait`，单个 `wait` 为非负整数毫秒且 ≤2000ms；Job 总超时 1..60000ms，默认 15000ms；`maxAttempts` 默认 1、范围 1..3；任务名 ≤200 字节，幂等键 ≤128 字符。执行器仅支持调用栈内纯计算与基于 `context.Context` 的等待，不提供文件、网络、进程、模块加载、反射、`eval` 或动态代码入口，因此无需为解释器建立进程/容器沙箱。
3. **异步 Job 持久化到 PostgreSQL，幂等与配额在事务内裁决。** 迁移 `migrations/000036_automation_jobs.sql` 新增 `mw_automation_job`，保存主体、可空幂等键、名称、规范化 DSL、输入、请求指纹、状态、重试次数/上限、超时、进度、结果、错误、取消标记、租约、可用时间与各时间戳；状态限定为 `queued/running/succeeded/failed/canceled`，数据库 CHECK 约束进度、重试范围、尝试次数上限与幂等键长度。部分唯一索引 `(principal_id, idempotency_key) WHERE idempotency_key IS NOT NULL AND idempotency_key <> ''` 保证同主体非空幂等键唯一；服务用 SHA-256 请求指纹区分“同键同请求返回原 Job”与“同键不同请求返回 `ErrIdempotencyConflict`(HTTP 409)”，空幂等键不合并请求。每个主体的 `queued + running` Job 最多 5 个（包含租约已过期的 running，直到 worker 恢复改变其状态；终态立即释放），超限返回 `ErrQuotaExceeded`(HTTP 429)；PostgreSQL 实现按主体持有事务级 advisory lock 串行化并发提交，避免配额与幂等检查被并发穿透。
4. **有界 worker、租约、取消与有限重试。** `RunWorker(ctx, WorkerOptions)` 轮询并调用 `RunWorkerOnce`；单轮最多领取/执行 `Concurrency` 个 Job（默认 1、上限 16），worker 总数为部署方启动的 goroutine 数。PostgreSQL 用 `FOR UPDATE SKIP LOCKED` 领取到期任务并写入 worker ID、attempt、租约到期时间；每完成一步心跳更新进度/租约，过期租约由 `RecoverExpired` 按顺序回收：有剩余尝试则回 `queued` 并延迟可领取，耗尽则 `failed`，已请求取消则 `canceled`。`Cancel` 仅主体本人可调用：queued 立即 `canceled`；running 只置 `cancel_requested`，执行器在步骤间、`wait` 轮询及终态提交前检查并尽快 `canceled`。断言失败、`fail`、运行期类型/除零错误是确定性失败，直接 `failed` 不消耗重试；仅执行超时按指数退避重试（基数 250ms、上限 30s，默认 3 次上限）。heartbeat/finish/retry 以 worker ID 与 attempt 条件更新租约，失去租约的旧 worker 得到 `ErrLeaseLost`，不能覆盖新执行者的状态。进程关停导致的执行中断保留 running，等待租约恢复，不在关停路径里改写为失败。
5. **所有权与审计边界。** `Get/List/Cancel` 只允许本人；他人 Job 返回 `ErrForbidden`，不存在返回 `ErrNotFound`（不向调用方区分探测结果之外的信息）。`List` 投影剥离 `dsl/input/result`，降低列表载荷与敏感输入暴露；`Get` 对本人返回完整 Job。服务通过可选 `AuditWriter`（`Write(context.Context, audit.Record) error`，兼容既有 `audit.Record`）记录提交、幂等重放、拒绝（配额/非法输入/越权取消/越权读取）、领取、每步进度、重试、取消请求、终态、租约恢复/丢失、关停中断等事件，动作名前缀 `automation.job.`。审计是尽力而为：失败通过 `Options.OnError`/`WorkerOptions.OnError` 报告且不改变已提交的 Job 状态，避免审计存储故障导致队列状态分裂；权限与配额拒绝在返回错误前仍尝试写拒绝审计。
6. **HTTP 是薄适配层。** `AutomationService` 接口封装 Submit/Get/List/Cancel；`registerAutomationRoutes(svc)` 注册四条路由且 `svc == nil` 时不注册，避免中央装配未启用时破坏现有路由。所有路由经既有 `requireActor` 取主体；提交从 `Idempotency-Key` 头取幂等键，JSON 请求体拒绝未知顶层字段、多个 JSON 值以及超过 1 MiB 的请求。响应沿用仓库 camelCase：提交 202 返回 Job，查询/取消 200，列表 `{ "items": [...] }` 并支持 `status/limit/offset`（默认 50、上限 100），错误分别映射 400/403/404/409/429，其余为不泄露细节的 500。

## 威胁模型

- **资产**：服务进程、数据库、其他主体的 Job/输入/结果、审计完整性与队列可用性。
- **对手**：已认证但恶意的普通主体；可构造任意 JSON、超大/深层载荷、未知字段、越权 Job ID、重复幂等键与并发提交。
- **控制**：白名单解析 + 未知字段拒绝 + 静态/运行期边界，无原生代码入口；固定操作数 rpc 无文件/网络/进程访问；请求体、DSL、输入、结果、步骤数、等待次数、时间与重试次数均设上界；主体所有权检查；按主体幂等键/配额与 advisory lock；数据库 CHECK/唯一索引/部分索引；worker 数量有界且每轮执行有超时；租约 fencing 防止旧 worker 写入。
- **残余风险**：恶意主体可在自身配额内消耗最多 5 个 Job 的 worker 时间（每次最多超时上限；worker 并发有界）；服务进程内执行意味着解释器缺陷将影响进程，故保持解释器极小且无 I/O；审计故障可导致记录缺失（可观测但非强一致），Job 状态仍按数据库提交；数据库运维者可读取存储的 DSL/输入/结果；没有额外的租户级 CPU/内存计量与任务优先级。

## 被否决的备选

- **直接运行 JS/Lua/Shell 等任意脚本**：需要成熟沙箱、权限降级、进程/容器隔离与逃逸响应，超出默认方案范围；受控 DSL 已覆盖 DEF-022 演示的常量计算、输入变换、断言与可取消等待。
- **在 Go 里 `eval`/插件加载/反射调用用户类型**：无法证明用户输入不会触及任意代码路径；静态白名单解释器更易审计和测试。
- **提供 HTTP、文件、消息或命令动作**：会引入 SSRF、路径穿越、凭据窃取与提权边界；本期 Job 只修改自身状态并写审计。
- **同步执行或全部在事务内执行**：无法承载等待/取消/进度查询，长任务也会长期占用 HTTP 与数据库资源。
- **引入 Redis/Kafka 等外部队列**：增加部署依赖；当前 PostgreSQL 表 + SKIP LOCKED + 租约足以提供持久化、幂等、恢复与有界 worker。
- **断言/fail 也自动重试**：这些是确定性结果，重试只会浪费额度并延迟失败；仅超时属于可能瞬态的执行失败。

## 影响与未纳入

- 只新增独立 `automation` 模块、迁移、HTTP 自动化 handler/测试与两份文档；不修改 `main.go`、既有 `handler.go`、`cmd`、`web`、`Makefile` 或其他共享装配文件，不执行 git commit。中央接线由 lead 完成：给 Handler 增加 `automation AutomationService` 字段并在构造函数调用 `h.registerAutomationRoutes(h.automation)`；在 main 创建 PostgreSQL 仓储、`automation.NewService` 与审计 writer，并启动受控数量的 `RunWorker` goroutine、纳入停机 WaitGroup。
- 未纳入：前端工作台/路由/状态展示、cron 与周期任务、跨 Job 依赖/DAG、优先级、分布式 worker 自动扩缩容、管理端全量运维列表、独立资源隔离进程、外部告警与指标看板、任意脚本兼容层；列表的 `result/input` 投影仅为降低列表载荷，不构成加密或数据库访问控制。
- 文档：本 ADR 与 [S9-010](../../09-实施/S9-010-DEF-022-受控DSL动作与异步Job.md)；登记册/需求矩阵的状态由 lead 统一更新。

## 验证

- `go test -count=1 ./internal/domain/automation ./internal/app/automation ./internal/adapter/httpapi/v1`：通过（领域 5 条、应用/worker 17 条、handler 5 条测试函数）。
- `METAWEAVE_TEST_DATABASE_URL=postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable go test -tags integration -count=1 ./internal/adapter/postgres/automation`：通过（7 条真实 PostgreSQL 测试，全量迁移已应用到版本 39）。
- `go vet ./internal/domain/automation ./internal/app/automation ./internal/adapter/postgres/automation ./internal/adapter/httpapi/v1` 与 `go vet -tags integration ./internal/adapter/postgres/automation`：通过。
