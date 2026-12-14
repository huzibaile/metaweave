# 暂缓工作登记册

> 文档编号：GOV-002　版本：v1.0.0　状态：已生效　更新日期：2026-12-10
> 适用范围：已交付垂直切片中明确推迟的工作、已知行为缺口、技术债、运维准备缺口及文档漂移。

## 1. 登记册定位

本登记册是暂缓工作的**唯一状态事实来源**。讨论记录、截图、提交说明、PR 描述、代码注释和阶段文档可以说明来源，但不得单独承担暂缓工作的登记与状态管理。

本登记册管理“还有什么没做、为什么暂缓、由谁负责、何时复查、如何关闭”；它不替代需求规格、ADR、工程规范或路线图：

- 目标行为与验收口径由需求规格和已接受 ADR 决定；本登记册不得静默改变既有契约。
- 已否决的备选方案不是暂缓工作；已经由后续任务完成的历史限制不重复登记。
- 尚未开始的 S4–S7 整体路线图仍由[路线图与验收](../01-product/roadmap-and-acceptance.md)管理，不机械地把所有未来能力列为技术债；已交付阶段明确推迟且由后续阶段承接的事项必须在此登记。
- 本次基线覆盖提交 `e1cc98a` 的重构遗留，以及 S0–S3 已交付文档中仍有效的明确遗留项。

当前基线共 **47 项**（已关闭 36 项，余 11 项待推进）：截图四项拆成 7 个可独立关闭的事项，另补登审计契约冲突及其余 26 项遗留，S4-001 交付后再补 4 项包管理遗留，S4-004 补登公式存储精度，S4-005 补登日期时间公式函数，S6 补登设计态 AI 与 AI 运营证据，S6-011 补登 embedding 提供方选型，S6-012 关闭 AI 工具执行并补登异步慢任务。未关闭项优先级为 P0 0 项、P1 0 项、P2 11 项。

## 2. 统一管理规则

### 2.1 编号、优先级与状态

- 编号格式为 `DEF-NNN`，创建后不得复用或改变原含义；一个事项必须能独立实现、验收和关闭，组合事项应拆分。
- **P0**：安全、数据正确性或已接受契约的发布阻断项；相关能力发布前必须关闭或经正式变更调整契约。
- **P1**：影响可靠性、主要能力完整性或持续维护，应在当前或下一迭代评审并排期。
- **P2**：有明确触发条件的演进项；触发条件成立时重新评估优先级。

状态只能使用以下值：

```text
待决策 → 待排期 → 进行中 → 待验证 → 已完成
   └────── 任一非关闭状态可转为：已阻塞 / 已取消
```

- **待决策**：产品、架构或运维口径未冻结，不能直接实施。
- **待排期**：目标明确，但尚未承诺迭代或负责人。
- **进行中**：已开始实施，必须补充关联分支或 PR。
- **待验证**：实现已提交，尚需验收、集成测试、发布或运行证据。
- **已阻塞**：存在具体阻塞条件，必须记录阻塞原因和下一次复查时机。
- **已完成**：完成判据全部满足，并留有 PR/提交、测试和文档证据。
- **已取消**：经责任角色决定不再实施，必须记录理由、影响和替代控制；不得删除条目。

### 2.2 新增、实施、完成与取消

1. 任何变更引入“暂不、后续、非目标、遗留、已知限制、TODO”等合并后仍存在的工程事项时，**必须在同一变更中**新增或更新本登记册；不得只留在聊天、截图、提交说明、PR 描述或代码注释中。
2. 新事项至少记录：来源、现状与影响、暂缓原因、优先级、状态、责任角色、复查时机和可验证的完成判据。代码中的 TODO 应附 `DEF-NNN`。
3. 开始实施时将状态改为“进行中”并补充分支/PR；实现、测试、需求追踪和本登记册应在同一变更中同步。需要改变已接受语义时，必须先走需求变更或 ADR，不得以关闭技术债为由改变行为。
4. 实现提交后只能先进入“待验证”；验收通过后改为“已完成”，并补齐合并提交或 PR、测试证据和文档更新。只有代码变更、没有验证证据不得关闭。
5. 取消、降级、升级、重新打开或拆分事项时保留原 ID，并在变更记录中写明日期、原因和关联事项。重新打开沿用原 ID，不新建重复条目。
6. 历史 ADR 和执行记录不被本登记册反向改写；若现状与已接受文档冲突，应登记冲突并通过新 ADR、文档修订或缺陷修复统一事实来源。

### 2.3 评审节奏

- 阶段启动、阶段验收和发布准备时必须评审本登记册；发布评审至少逐项检查全部 P0 和受影响范围内的 P1。
- 触发条件发生（如多副本部署、开放真实用户、启用字段约束、引入保留期）时，不等例行评审，立即重估相关事项。
- 责任栏使用角色而非虚构的个人指派；一人可兼任多个角色，但提出、验证和批准记录不得省略。

## 3. 总览

| ID | 暂缓工作 | 类别 | 优先级 | 状态 |
| --- | --- | --- | --- | --- |
| DEF-001 | 创建记录时应用字段默认值 | 行为一致性 | P1 | 已关闭（S3-007） |
| DEF-002 | Outbox 毒事件隔离与死信处理 | 可靠性 | P1 | 已关闭（S6-005） |
| DEF-003 | JSONB 模式下 Unique/Indexed 落地 | 数据完整性 | P1 | 已关闭（S4-006） |
| DEF-004 | 收敛文档生命周期 mutate 流程 | 可维护性 | P1 | 已关闭（S2-002） |
| DEF-005 | 元数据快照 DTO 化 | 可维护性 | P1 | 已关闭（S7-002） |
| DEF-006 | metadata 仓储 Scan 去重 | 可维护性 | P1 | 已关闭（S1-002） |
| DEF-007 | 批次 action 表驱动 | 可维护性 | P1 | 已关闭（S2-002） |
| DEF-008 | 统一审计失败语义 | 契约/审计 | P0 | 已关闭（S6-003） |
| DEF-009 | 真实认证与可信主体 | 安全 | P0 | 已关闭（S6-004/S6-008） |
| DEF-010 | 数据范围策略运行时求值 | 安全 | P0 | 已关闭（S8-002） |
| DEF-011 | 软删除恢复与已删除记录查询 | 生命周期 | P1 | 已关闭（S3-005） |
| DEF-012 | 软删除保留期与物理清理 | 数据治理 | P2 | 已关闭（S6-006） |
| DEF-013 | 外部 MQ/Webhook 真实投递 | 集成 | P2 | 已关闭（S6-007） |
| DEF-014 | Outbox 多实例协调与消费者幂等 | 可靠性 | P1 | 已关闭（S6-002） |
| DEF-015 | 审计、执行记录与 Outbox 保留策略 | 数据治理 | P2 | 已关闭（S6-006） |
| DEF-016 | 工作流定义的包版本化与跨环境同步 | 工作流 | P2 | 已关闭（S3-012 定义版本化） |
| DEF-017 | 流程任务分配、审批路由与超时升级 | 工作流 | P2 | 待决策 |
| DEF-018 | 文档删除后的流程实例处置 | 工作流/生命周期 | P1 | 已关闭（S3-008） |
| DEF-019 | 文档列表、查询、排序、分页与聚合 | 查询能力 | P1 | 已关闭（S3-004/S3-006/S7-001/S8-002） |
| DEF-020 | 关系、主子文档与引用完整性 | 数据模型 | P1 | 已关闭（S4-002） |
| DEF-021 | 完整公式函数与双端 golden cases | 公式 | P2 | 部分完成（后端函数库；双端待前端） |
| DEF-022 | 通用脚本动作与长任务 Job | 动作/任务 | P2 | 待决策 |
| DEF-023 | 测试环境托管、资源隔离与进程管理 | 测试环境 | P2 | 待排期 |
| DEF-024 | 备份恢复、保留策略与恢复演练 | 运维 | P1 | 已关闭（S5-002/S5-003：备份、恢复演练与每日调度） |
| DEF-025 | 日志、指标、告警与运行手册 | 可观测性 | P1 | 已关闭（S5-001/S5-007/S5-008/S5-010） |
| DEF-026 | 发布流水线与供应链安全 | 发布工程 | P2 | 待排期 |
| DEF-027 | 已交付高风险的独立评审 | 治理 | P1 | 已关闭（S8-001） |
| DEF-028 | README 与需求追踪矩阵现状漂移 | 文档治理 | P1 | 已关闭（2026-12-11 同步 S3–S5 与执行文档索引） |
| DEF-029 | 多租户、组织树、ABAC 与字段脱敏 | 权限演进 | P2 | 待决策 |
| DEF-030 | 业务数据字段级读写权限与脱敏 | 安全 | P1 | 已关闭（S7-001） |
| DEF-031 | 组织级批量权限校验 | 安全 | P1 | 已关闭（S8-002） |
| DEF-032 | 元数据发布校验范围澄清 | 元数据 | P2 | 已关闭（S1-003） |
| DEF-033 | Go module 路径复审 | 发布工程 | P2 | 已关闭（S0-003） |
| DEF-034 | 前端运行时与可视化设计器边界 | 产品/前端 | P2 | 待决策 |
| DEF-035 | 包签名与 SBOM | 发布工程/安全 | P1 | 已关闭（S4-009 签名、S4-010 SBOM） |
| DEF-036 | 包 Contract 结构删除机制 | 数据模型 | P1 | 已关闭（S7-003） |
| DEF-037 | 包内权限与工作流种子分发 | 包管理 | P2 | 已关闭（S4-003） |
| DEF-038 | 多文件目录制品安装 | 包管理 | P2 | 已关闭（目录制品） |
| DEF-046 | 包仓库与签名制品分发 | 发布工程/安全 | P2 | 待决策 |
| DEF-039 | 公式计算结果的存储精度 | 数据模型 | P2 | 待决策 |
| DEF-040 | 公式语言缺少日期时间函数 | 数据模型 | P2 | 已关闭（S4-007） |
| DEF-041 | 设计态 AI 生成与人工审批流 | AI | P1 | 已关闭（S6-010） |
| DEF-042 | AI 运营证据：RAG、工具执行与评测告警 | AI | P1 | 已关闭（S6-012 工具执行与告警） |
| DEF-044 | 独立评审批次整改（S6-003…S7-002） | 安全/可靠性 | P1 | 已关闭（评审整改） |
| DEF-045 | 包资产内容签名 | 包管理/安全 | P2 | 已关闭（清单声明签名） |
| DEF-047 | Embedding 提供方选型与生产接入 | AI/集成 | P2 | 待决策 |
| DEF-049 | AI 异步慢任务与评测趋势看板 | AI/运维 | P2 | 待排期 |

## 4. 事项明细

### 4.1 本轮重构与当前契约

#### DEF-001：创建记录时应用字段默认值

- **责任角色**：产品负责人、架构负责人、开发负责人。
- **来源**：提交 `e1cc98a` 的重构暂缓记录，本次补登记。
- **现状与暂缓原因**：S3-007 已冻结并验证默认值语义：创建/更新省略或显式 `null` 使用默认值，显式值优先，更新省略保留现有值，必填在默认值之后校验，公式字段不套用默认值；UI Schema 与发布快照输出同一 `defaultValue`。运行时行为在 S4-002 前后已存在，本项补齐契约、测试与文档，不改语义。
- **代码证据**：`internal/app/metadata/service.go`、`internal/app/document/schema_applier.go`、`internal/app/document/service.go`。
- **复查时机**：修改 CRUD/UI Schema 契约或引入“显式 null 清空”语义时。
- **完成判据**：明确创建、更新、显式 `null`、零值、必填与公式的语义；UI Schema、快照和运行时行为一致；单元及 PostgreSQL 集成测试覆盖省略值和显式值；相关文档与追踪矩阵同步。
- **关闭证据**：[S3-007](../09-execution/S3-007-field-defaults.md)；测试 `TestFieldDefaultSemantics`、`TestCreateAppliesFieldDefaults`、`TestFieldToMapExposesDefaultValue`；全量单测、`go vet`、`make check` 通过。

#### DEF-002：Outbox 毒事件隔离与死信处理

- **责任角色**：架构负责人、开发负责人、运维负责人。
- **来源**：提交 `e1cc98a` 的重构暂缓记录；[ADR-021](../02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md)。
- **现状与暂缓原因**：原实现默认 `maxAttempts=10`，超限事件只记录日志并跳过，但 `ListUnpublished` 仍查询所有 `published_at IS NULL` 记录，毒事件持续占用批次；死信状态、重放和运维入口均未定义。
- **当前进展（S6-005 已关闭）**：迁移 000016 增加 `dead_lettered_at`；中继轮询先清扫达到上限的事件，死信不参与领取与待发布列表；新增 `GET /outbox/dead-letter` 与 `POST /outbox/dead-letter/{id}/replay`；重放清零尝试次数并清空死信标记；指标 `metaweave_outbox_dead_lettered_total` 与 WARN 日志可观测。
- **代码证据**：`internal/app/action/relay.go`、`internal/app/action/service.go`、`internal/domain/action/repository.go`、`internal/adapter/postgres/action/repository.go`、`internal/adapter/httpapi/v1/action_handler.go`、`migrations/000016_s6_outbox_dead_letter.sql`。
- **复查时机**：接入外部 MQ/Webhook、需要死信失败原因或自动保留/清理时。
- **完成判据**：定义重试、死信、告警、人工重放和保留语义；超限事件不再挤占正常批次且不会静默丢失；集成测试覆盖“首条毒事件不阻塞后续事件”、重试和重放；运行文档同步。
- **关闭证据**：提交 `feat(s6): outbox dead letter isolation and replay`；[S6-005](../09-execution/S6-005-outbox-dead-letter.md) 记录重放/幂等/指标验收；全量单测、集成测试、`go vet`、`make check` 通过。

#### DEF-003：JSONB 模式下 Unique/Indexed 落地

- **责任角色**：产品负责人、架构负责人、开发负责人。
- **来源**：提交 `e1cc98a` 的重构暂缓记录；[ADR-020](../02-architecture/adr/ADR-020-s2-crud-and-formula-engine.md)。
- **现状与暂缓原因**：S4-006 已选择 JSONB 表达式索引方案：唯一字段生成带软删除谓词的类型感知唯一索引，索引字段生成普通表达式索引；唯一冲突由数据库 23505 映射为 409 `duplicate_value`（创建/更新/恢复/子文档）。存量资源需重新发布才获得索引；存量重复数据会使发布失败。
- **代码证据**：`internal/app/document/schema_applier.go`、`internal/adapter/postgres/document/record_repository.go`、`internal/app/document/service.go`。
- **复查时机**：需要组合唯一、条件唯一、大小写归一化或改用生成列模型时。
- **完成判据**：冻结物理模型及不支持能力的失败语义；唯一约束在并发写入下由数据库强制，索引可验证；发布和迁移测试覆盖新增/存量数据；ADR、实施文档和追踪矩阵一致。
- **关闭证据**：[S4-006](../09-execution/S4-006-jsonb-unique-indexes.md) 与 [ADR-036](../02-architecture/adr/ADR-036-jsonb-unique-and-index-constraints.md)；测试 `TestDocumentUniqueAndIndexedFields`；全量单测、集成、`go vet`、`make check` 通过。

#### DEF-004：收敛文档生命周期 mutate 流程

- **责任角色**：开发负责人。
- **来源**：提交 `e1cc98a` 的重构暂缓记录，本次从原“结构性 P1”拆出。
- **现状与暂缓原因**：S2-002 已在 DEF-008 统一审计口径后抽取 `mutateLifecycle`，提交、撤销、归档、取消归档、软删除、恢复共用同一事务+审计+错误分类流程；锁、版本、状态守卫与错误优先级保持不变。
- **代码证据**：`internal/app/document/service.go` 的 `mutateLifecycle`、`transition`、`setArchived`、`Restore`、`Delete`。
- **复查时机**：下一次修改生命周期操作或新增同类状态迁移时。
- **完成判据**：公共流程只有一个权威实现；现有状态机、乐观锁、逐条结果和错误契约测试全部通过；变更不夹带行为变化，代码评审确认重复逻辑确已收敛。
- **关闭证据**：[S2-002](../09-execution/S2-002-lifecycle-and-batch-convergence.md)；生命周期测试与真库集成全绿。

#### DEF-005：元数据快照 DTO 化

- **责任角色**：架构负责人、开发负责人。
- **来源**：提交 `e1cc98a` 的重构暂缓记录，本次从原“结构性 P1”拆出。
- **现状与暂缓原因**：S7-002 已用 `internal/domain/metadata/snapshot.go` 的显式 DTO 统一快照边界；发布、安装、UI Schema、物理表、升级校验和种子回放均先 `DecodeSnapshot`。缺失字段取零值、未知字段忽略、类型错误返回稳定解析错误；存储仍为 JSONB，旧快照无需迁移。
- **代码证据**：`internal/domain/metadata/snapshot.go`、`internal/app/metadata/service.go`、`internal/app/document/schema_applier.go`。
- **复查时机**：扩展快照字段、默认值或唯一/索引能力前；与 DEF-001、DEF-003 协调。
- **完成判据**：快照边界使用显式类型和统一解析/校验；旧快照兼容或迁移策略明确；缺失字段、未知字段和类型错误有稳定行为；现有发布与 schema 集成测试通过。
- **关闭证据**：[ADR-041](../02-architecture/adr/ADR-041-metadata-snapshot-dto.md)、[S7-002](../09-execution/S7-002-metadata-snapshot-dto.md)；单元、vet 与 PostgreSQL 集成套件通过。

#### DEF-006：metadata 仓储 Scan 去重

- **责任角色**：开发负责人。
- **来源**：提交 `e1cc98a` 的重构暂缓记录，本次从原“结构性 P1”拆出。
- **现状与暂缓原因**：S1-002 已用泛型 `collectRows[T]` 收敛三个扫描函数；查询顺序、nil 空结果、扫描/迭代错误文本均保持不变，资源释放仍由调用方负责。
- **代码证据**：`internal/adapter/postgres/metadata/repository.go` 中 `scanPackages`、`scanResources`、`scanFields`、`collectRows`。
- **复查时机**：下一次扩展元数据仓储扫描字段时。
- **完成判据**：扫描和资源释放逻辑复用且类型安全；空结果、扫描错误和迭代错误行为不变；现有单元与真实 PostgreSQL 集成测试通过。
- **关闭证据**：[S1-002](../09-execution/S1-002-metadata-scan-deduplication.md)；全量单测、真库集成、`go vet`、`make check` 通过。

#### DEF-007：批次 action 表驱动

- **责任角色**：开发负责人。
- **来源**：提交 `e1cc98a` 的重构暂缓记录，本次从原“结构性 P1”拆出。
- **现状与暂缓原因**：S2-002 已将 `Batch` 改为 `batchActions` 注册表；未知动作在循环前拒绝，50 条上限、逐条独立事务、结果顺序与部分成功语义保持不变。
- **代码证据**：`internal/app/document/service.go` 的 `Batch`、`batchActions`。
- **复查时机**：新增批处理动作或调整批量错误语义前。
- **完成判据**：动作注册与分派表驱动；未知动作稳定拒绝；批量上限、版本检查、逐条隔离和结果顺序不变；表驱动单元测试及 PostgreSQL 集成测试通过。
- **关闭证据**：[S2-002](../09-execution/S2-002-lifecycle-and-batch-convergence.md)；`TestBatchActionRegistryCoversLifecycle` 锁定 5 个动作。

#### DEF-008：统一审计失败语义

- **责任角色**：架构负责人、安全负责人、产品负责人。
- **来源**：[ADR-019](../02-architecture/adr/ADR-019-s1-metadata-permission-kernel.md)、[ADR-023](../02-architecture/adr/ADR-023-s3-document-lifecycle-and-batch.md)、[S3-002](../09-execution/S3-002-workflow-and-state-machine.md)、[S3-003](../09-execution/S3-003-document-lifecycle-and-batch.md) 与提交 `e1cc98a` 的代码/测试。
- **现状与暂缓原因**：最新代码把工作流和文档生命周期审计改为 best-effort，测试也期望审计失败仍成功；但 ADR-023、S3-002、S3-003 仍要求事务内审计失败回滚，ADR-019 则允许管理操作审计失败不阻断。代码、测试与已接受契约冲突，不能默认任一方正确。
- **代码证据**：`internal/app/document/service.go` 的 `writeAudit`、`internal/app/workflow/service.go` 的 `writeAudit` 及对应测试。
- **复查时机**：立即；下一次发布或任何依赖审计追责的上线前必须关闭。
- **完成判据**：按管理、动作、工作流和生命周期操作明确 fail-closed/best-effort 边界及补偿监控；通过新 ADR 或正式修订统一口径；代码、测试、实施文档和追踪矩阵无相互矛盾；故障注入测试证明所选语义。
- **关闭证据**：已由 [ADR-031](../02-architecture/adr/ADR-031-audit-failure-semantics.md) 统一口径（取代 ADR-019 中“管理操作审计失败不阻断”条款）；文档/工作流/动作/权限/元数据/AI 的状态变更与审计同事务，拒绝类与补偿记录为 best-effort；审计失败记录 `metaweave_audit_write_failures_total{resource_kind}`；`TestAuditFailureAbortsLifecycle`、`TestAuditFailureAbortsTransition`、`TestWriteReportsMetricsOnFailure` 与集成测试 `TestAuditFailureFailClosedAndMeasured` 通过；见 [S6-003](../09-execution/S6-003-audit-failure-semantics.md)。见提交 `feat(s6)`。

### 4.2 安全、数据与可靠性遗留

#### DEF-009：真实认证与可信主体

- **责任角色**：安全负责人、架构负责人、开发负责人。
- **来源**：[S3-001](../09-execution/S3-001-controlled-actions-and-outbox.md)、[安全与合规基线](../06-security/security-and-compliance-baseline.md)。
- **现状与暂缓原因**：当前 HTTP actor 直接取 `X-Actor-ID`，源码 TODO 明确等待 IAM；调用方可伪造主体，授权和审计不能视为生产安全闭环。
- **代码证据**：`internal/adapter/httpapi/v1/handler.go` 的 `actor`。
- **复查时机**：开放非可信调用方、真实用户或任何非隔离环境前；属于生产上线阻断项。
- **当前进展**：S6-004 实现 HS256 与服务账号/匿名拒绝；S6-008 增补 OIDC/JWKS（RS256/ES256）、未知 `kid` 轮换刷新、`METAWEAVE_ENV=production` 禁止 `header` 模式与强制 https；[ADR-032](../02-architecture/adr/ADR-032-http-principal-authentication.md)、[S6-008](../09-execution/S6-008-oidc-jwks-authentication.md) 已提交。
- **完成判据**：接入经评审的认证机制，主体只能来自已验证会话/令牌；伪造 header 不得覆盖身份；服务账号、匿名拒绝和审计主体有测试；安全文档和部署配置同步。
- **关闭证据**：[S6-008](../09-execution/S6-008-oidc-jwks-authentication.md)；测试 `TestJWKSAuthenticateRS256AndES256`、`TestJWKSRejectsAndRefreshesRotation`、`TestNewJWKSAuthenticatorRejectsUnavailableEndpoint`、`TestLoadOIDCAndProductionGuard`、S6-004 的 401/伪造 header 用例；`make check` 与集成测试通过。

#### DEF-010：数据范围策略运行时求值 — 已关闭

- **责任角色**：安全负责人、架构负责人、开发负责人。
- **状态**：已关闭（S8-002，2026-12-13）。
- **来源**：[ADR-019](../02-architecture/adr/ADR-019-s1-metadata-permission-kernel.md)、[ADR-020](../02-architecture/adr/ADR-020-s2-crud-and-formula-engine.md)、[数据与 PostgreSQL 设计](../02-architecture/data-and-postgresql-design.md)。
- **完成判据**：冻结策略模型和默认拒绝语义；CRUD、查询、批量、动作及工作流相关访问统一施加行级范围；动态 SQL 标识符白名单化、值参数化；测试覆盖允许、拒绝和跨范围访问。
- **关闭证据**：[ADR-047](../02-architecture/adr/ADR-047-organization-and-row-data-scope.md)、[S8-002](../09-execution/S8-002-organization-and-data-scope.md)。单一授权点求值（`all/self/org/org_subtree`，最宽 allow 合并、deny 优先），资源首次配置授权后默认拒绝；`internal/app/document/access.go` 在 CRUD、列表、聚合、批量与动作链路统一校验，列表/聚合把范围下推 SQL；测试覆盖可见性矩阵、列表下推、批量整批拒绝、真实库组织子树。工作流启动/流转已校验关联业务行范围；实例只读接口仍只校验动作权限，边界记录在 S8-002 §6。

#### DEF-011：软删除恢复与已删除记录查询

- **责任角色**：产品负责人、架构负责人、开发负责人。
- **来源**：[ADR-023](../02-architecture/adr/ADR-023-s3-document-lifecycle-and-batch.md)。
- **现状与暂缓原因**：软删除记录对普通读取不可见，ADR 后果称“可恢复”，但当前服务没有恢复端点，也没有已删除记录列表；恢复权限、版本和状态口径未定义。
- **复查时机**：向用户承诺回收站、误删恢复或软删除可恢复能力前。
- **完成判据**：明确恢复入口、权限、状态、乐观锁和审计语义；提供受控的已删除记录查询；测试覆盖恢复、重复恢复、版本冲突及未授权拒绝；API 和追踪文档同步。
- **关闭证据**：S3-005 已交付 `POST /data/{namespace}/{resource}/{id}/restore`、身份必填、409 状态/版本冲突、`document.restore` 审计与控制台恢复按钮；`TestDocumentRestore` 覆盖删除→回收站→恢复→重复恢复/版本冲突/空身份；执行文档见 [S3-005](../09-execution/S3-005-document-restore.md)。

#### DEF-012：软删除保留期与物理清理

- **责任角色**：产品负责人、运维负责人、架构负责人。
- **来源**：[ADR-023](../02-architecture/adr/ADR-023-s3-document-lifecycle-and-batch.md)。
- **现状与暂缓原因**：S6-006 已交付默认关闭、有界、可观测的软删除文档清理：仅删除超过保留期的 `deleted_at` 行，活动与归档文档不受影响；保留期、批量与扫描表数均可配置。主子表按资源表独立清理，不提供定向删除。
- **复查时机**：确定数据保留/合规要求、软删除数据持续增长或生产上线前。
- **完成判据**：冻结保留期、例外、清理权限和审计规则；清理任务可观测、可重试、可回退或有安全保障；与备份恢复及流程实例处置一致；测试和运行手册齐备。
- **关闭证据**：[S6-006](../09-execution/S6-006-data-retention.md)、[ADR-035](../02-architecture/adr/ADR-035-data-retention-and-purge.md)；测试 `TestRunPurgesSoftDeletedDocuments`、`TestRetentionStoreDeletesOnlyExpiredSoftDeletedDocuments`；运行手册见部署与运维 §16.1。备份恢复与法定例外仍由合规评审决定，默认关闭。

#### DEF-013：外部 MQ/Webhook 真实投递

- **责任角色**：架构负责人、开发负责人、运维负责人。
- **来源**：[ADR-021](../02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md)，明确延至 S5。
- **现状与暂缓原因**：当前“投递”是进程内 EventHandler，默认仅日志处理；没有外部 MQ、Webhook、签名、重试策略和外部失败隔离。
- **复查时机**：进入 S5、出现真实外部消费者或跨系统集成需求时。
- **完成判据**：外部投递契约、至少一次语义、超时、重试、死信、签名/认证和机密管理明确；外部调用不占用核心事务；端到端及故障测试、监控和运行手册通过评审。
- **关闭证据**：[ADR-038](../02-architecture/adr/ADR-038-outbox-webhook-delivery.md)、[S5-011](../09-execution/S5-011-outbox-webhook-delivery.md)；签名/超时/非 2xx 单测与真库端到端通过。

#### DEF-014：Outbox 多实例协调与消费者幂等

- **责任角色**：架构负责人、开发负责人、运维负责人。
- **来源**：[ADR-021](../02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md) 的风险与技术债。
- **现状与暂缓原因**：进程内中继适用于单实例；多副本会重复投递，消费者幂等只能降低影响，不能替代协调和运维规范。
- **复查时机**：服务副本数大于 1、消费者扩容或 S5 外部投递实施前。
- **完成判据**：选定租约/选主/数据库抢占或 MQ 方案；事件 ID 与消费者幂等键稳定；并发中继测试证明无事件卡死且重复可正确处理；部署和告警文档同步。
- **关闭证据**：S6-002 采用数据库租约抢占（`FOR UPDATE SKIP LOCKED` + `lease_expires_at`/`leased_by`）；[ADR-030](../02-architecture/adr/ADR-030-outbox-multi-instance-lease.md) 与 [S6-002](../09-execution/S6-002-outbox-multi-instance-lease.md) 交付；真库测试覆盖双中继并发不重复领取、租约过期重领、失败释放租约、耗尽事件不再投递；消费者幂等仍以事件 ID 为键。

#### DEF-015：审计、执行记录与 Outbox 保留策略

- **责任角色**：运维负责人、安全负责人、架构负责人。
- **来源**：[ADR-019](../02-architecture/adr/ADR-019-s1-metadata-permission-kernel.md)、[ADR-021](../02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md)。
- **现状与暂缓原因**：S6-006 已交付默认关闭、有界、可观测的保留期清理：审计、终态执行记录、已投递 Outbox 分别按天数分批删除；未投递、死信和带租约事件永不删除；执行记录去重窗口等于保留期。归档到冷存储与法定保留标记仍未实现。
- **复查时机**：生产数据量达到容量阈值、引入冷归档或法定保留标记时。
- **完成判据**：按数据类别冻结保留期、归档和删除权限；清理不影响未投递事件、幂等检查或法定审计；有容量指标、测试、运行手册和恢复验证。
- **关闭证据**：[S6-006](../09-execution/S6-006-data-retention.md) 与 [ADR-035](../02-architecture/adr/ADR-035-data-retention-and-purge.md)；测试 `TestRunPurgesEachConfiguredDatasetInBatches`、`TestRunStopsAtMaxBatches`、`TestRetentionStoreDeletesOnlyExpiredTerminalData`；运行手册见部署与运维 §16.1。

#### DEF-029：多租户、组织树、ABAC 与字段脱敏

- **责任角色**：产品负责人、安全负责人、架构负责人。
- **来源**：[ADR-019](../02-architecture/adr/ADR-019-s1-metadata-permission-kernel.md) 的非目标及 `DATA-TBD-01`。
- **现状与暂缓原因**：完整多租户/组织树、复杂 ABAC 和字段脱敏未冻结也未实现；现有 RBAC 与字段可见性不能替代这些能力。
- **进展**：S8-002 已交付单租户组织树、主组织与 `all/self/org/org_subtree` 行级数据范围；多租户隔离、ABAC 属性条件与跨租户共享仍未交付。
- **复查时机**：引入多组织客户、复杂属性条件或敏感字段分级前；与 DEF-010 同步设计。
- **完成判据**：通过需求和 ADR 冻结租户隔离、组织继承、属性求值和脱敏口径；默认拒绝及跨租户测试通过；缓存、审计、UI Schema、API 和数据库行为一致。
- **关闭证据**：待补。

#### DEF-030：业务数据字段级读写权限与脱敏

- **责任角色**：安全负责人、架构负责人、开发负责人。
- **来源**：[S2-001](../09-execution/S2-001-crud-and-formula-engine.md)、[S3-001](../09-execution/S3-001-controlled-actions-and-outbox.md)、[S3-003](../09-execution/S3-003-document-lifecycle-and-batch.md)、[ADR-021](../02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md)。
- **现状与暂缓原因**：S7-001 已交付字段级读/写策略：`mw_field`/`mw_table_column` 保存 `read_permission`/`write_permission`，文档服务在 CRUD、列表/聚合查询、受控动作路径统一判定；写越权整体拒绝并审计，读越权字段置空且依赖公式一并脱敏，审计与 Outbox 载荷使用脱敏副本。
- **代码证据**：`internal/app/document/field_policy.go`、`internal/app/document/service.go`、`migrations/000019_s7_field_permissions.sql`。
- **复查时机**：需要组织级/数据范围组合策略（DEF-010、DEF-029、DEF-031）或元数据管理 API 字段级授权时。
- **完成判据**：字段级读/写/脱敏规则经 ADR 冻结；CRUD、查询、动作和 Outbox 载荷一致施加；越权读写被拒绝且有审计；测试覆盖允许、拒绝与脱敏场景。
- **关闭证据**：[ADR-040](../02-architecture/adr/ADR-040-field-level-permissions.md)、[S7-001](../09-execution/S7-001-field-level-permissions.md)；单元、HTTP 契约与真库集成测试通过。

#### DEF-031：组织级批量权限校验 — 已关闭

- **责任角色**：安全负责人、开发负责人。
- **状态**：已关闭（S8-002，2026-12-13）。
- **来源**：[S3-003](../09-execution/S3-003-document-lifecycle-and-batch.md) 遗留清单。
- **关闭证据**：[ADR-047](../02-architecture/adr/ADR-047-organization-and-row-data-scope.md)、[S8-002](../09-execution/S8-002-organization-and-data-scope.md)。`Service.Batch` 在逐条执行前调用 `preflightBatch`：只要任一条目不在主体数据范围，整批返回 403，不产生部分成功；范围条件与单条/列表共用同一 `AccessResolver`。测试 `TestBatchRejectsOutOfScopeItemAtomically` 覆盖跨范围整批拒绝。

#### DEF-032：元数据发布校验范围澄清

- **责任角色**：架构负责人、产品负责人。
- **来源**：[S1-001](../09-execution/S1-001-metadata-and-permission-kernel.md) 明确"不实现全部校验"。
- **现状与暂缓原因**：S1-003 已列出 V1–V11 已实现规则并补齐公式字段唯一/索引、关系名与字段名冲突两项校验；其余 8 项逐条标记放弃/延期，附理由与去向。
- **代码证据**：`internal/app/metadata/service.go` 的 `validateForPublish`、`validateRelationsForPublish`。
- **复查时机**：扩展元数据模型或下一次发布校验增强前。
- **完成判据**：列出延期校验规则的显式清单（含验收标准）；每条标记实现或正式放弃；发布校验测试与清单一一对应。
- **关闭证据**：[S1-003](../09-execution/S1-003-publish-validation-scope.md)；V1–V11 测试对应，放弃/延期规则附理由。

### 4.3 工作流与能力演进

#### DEF-016：工作流定义的包版本化与跨环境同步

- **责任角色**：架构负责人、产品负责人、开发负责人。
- **来源**：[ADR-022](../02-architecture/adr/ADR-022-s3-workflow-and-state-machine.md)。
- **现状与暂缓原因**：原实现升级时原地替换流程定义，运行实例语义可能漂移；无版本标识，跨环境回滚不可比较。
- **复查时机**：需要包级流程版本、跨环境可重复交付或流程回滚时。
- **完成判据**：流程定义、版本、兼容和发布语义进入已接受 ADR；包导入导出及升级可重复；运行实例绑定明确版本；迁移、回滚和跨环境测试通过。
- **关闭证据**：[ADR-050](../02-architecture/adr/ADR-050-workflow-definition-versioning.md) 与 [S3-012](../09-execution/S3-012-workflow-definition-versioning.md)。定义不可变追加，`active` 单版本；实例持久化 `workflow_version`；包内容相同不产生新版本。测试 `TestStartBindsDefinitionVersion`、`TestDefinitionContentEqualIgnoresIdentityAndTimestamps`，`make check` 通过。

#### DEF-017：流程任务分配、审批路由与超时升级

- **责任角色**：产品负责人、架构负责人、开发负责人。
- **来源**：[ADR-022](../02-architecture/adr/ADR-022-s3-workflow-and-state-machine.md)。
- **现状与暂缓原因**：当前只有状态、迁移和实例；没有任务分配、审批人路由、并行会签、超时和升级策略。
- **复查时机**：WF-001 后续增量或真实审批场景进入需求时。
- **完成判据**：需求明确任务归属、候选人、会签、时钟、时区、超时和权限；状态迁移保持幂等与审计；并发、超时和重复回调测试通过。
- **关闭证据**：待补。

#### DEF-018：文档删除后的流程实例处置

- **责任角色**：架构负责人、开发负责人。
- **来源**：[ADR-022](../02-architecture/adr/ADR-022-s3-workflow-and-state-machine.md)。
- **现状与暂缓原因**：动态文档表与流程实例之间没有外键；删除文档后实例需要调用方归档，当前没有统一的自动处置和防孤儿机制。
- **复查时机**：实现软删除恢复/物理清理、开放流程实例查询或自动清理前；依赖 DEF-011、DEF-012 的生命周期口径。
- **完成判据**：冻结软删除、恢复和物理删除时的实例状态与审计规则；实现一致的级联、应用服务或后台处置；测试覆盖删除、恢复、重复操作和失败回滚。
- **关闭证据**：待补。

#### DEF-019：文档列表、查询、排序、分页与聚合 — 已关闭

- **责任角色**：产品负责人、架构负责人、开发负责人。
- **状态**：已关闭（S8-002，2026-12-13）。
- **来源**：[ADR-020](../02-architecture/adr/ADR-020-s2-crud-and-formula-engine.md) 与 [S2-001](../09-execution/S2-001-crud-and-formula-engine.md) 的非目标。
- **关闭证据**：列表/查询/排序/分页：[S3-004](../09-execution/S3-004-document-list-query.md)；聚合：[S3-006](../09-execution/S3-006-document-aggregation.md) 与 [ADR-034](../02-architecture/adr/ADR-034-controlled-document-aggregation.md)；字段级权限与脱敏：[S7-001](../09-execution/S7-001-field-level-permissions.md)；行级数据范围：[S8-002](../09-execution/S8-002-organization-and-data-scope.md) 与 [ADR-047](../02-architecture/adr/ADR-047-organization-and-row-data-scope.md)。列表、聚合、批量与单条读写共用同一范围求值，过滤在分页前下推；测试覆盖稳定排序、边界、字段策略、范围下推与跨范围批量拒绝。深分页/专用索引仍属性能优化，不阻塞功能验收。

#### DEF-020：关系、主子文档与引用完整性

- **责任角色**：产品负责人、架构负责人、开发负责人。
- **来源**：[ADR-020](../02-architecture/adr/ADR-020-s2-crud-and-formula-engine.md) 与 [S2-001](../09-execution/S2-001-crud-and-formula-engine.md) 的非目标。
- **现状与暂缓原因**：S4-002 已按 ADR-025 交付受控完整性：`master_detail` 关系随快照物化、主子单事务写入与整体替换、聚合公式、reference 写入存在性校验和删除保护；物理外键、级联删除与跨包引用仍按 ADR-025 非目标暂缓。
- **复查时机**：启用 reference、主细表或跨文档一致性需求前；与 DEF-003 的物理模型共同评审。
- **完成判据**：关系类型、目标完整性、级联、权限和事务语义经 ADR 冻结；物理约束与运行时一致；集成测试覆盖孤儿引用、删除、批量和回滚。
- **关闭证据**：待补。

#### DEF-021：完整公式函数与双端 golden cases

- **责任角色**：产品负责人、开发负责人、测试负责人。
- **来源**：[S2-001](../09-execution/S2-001-crud-and-formula-engine.md)。
- **现状与暂缓原因**：服务端已补字符串与数值函数、日期函数（S4-008、S4-007），并冻结类型/精度/错误语义；双端共享 golden cases 与前端求值器仍待前端技术栈冻结。
- **复查时机**：客户端公式或更复杂业务表达式进入需求时。
- **完成判据**：函数白名单、类型、精度、时区、错误和资源限制形成规范；服务端与客户端共享 golden cases 且结果一致；安全与兼容性测试通过。
- **关闭证据**：服务端函数库见 [S4-008](../09-execution/S4-008-formula-string-and-math-functions.md) 与 [S4-007](../09-execution/S4-007-formula-datetime.md)；双端 golden 与前端求值器待补。

#### DEF-022：通用脚本动作与长任务 Job

- **责任角色**：产品负责人、架构负责人、安全负责人。
- **来源**：[ADR-021](../02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md) 的非目标。
- **现状与暂缓原因**：当前动作覆盖受控文档操作，通用脚本动作语言、跨动作通用批量和异步长任务尚未设计；文档批量不等于通用 Job。
- **复查时机**：FRM-MVP-4 或真实长任务需求启动时。
- **完成判据**：脚本沙箱、权限、资源限制、幂等、取消、进度、重试和审计经 ADR 冻结；外部调用不占用核心事务；安全、并发和故障恢复测试通过。
- **关闭证据**：待补。

#### DEF-046：包仓库与签名制品分发

- **责任角色**：架构负责人、发布工程、运维负责人。
- **来源**：原 DEF-035 拆分（S4-009/S4-010 已交付签名与 SBOM）。
- **现状与暂缓原因**：安装入口只接受直接提交的清单 JSON；没有远程包仓库的推送、拉取、版本列表、签名制品存储、时间戳与吊销。仓库涉及制品分发基础设施与信任服务，需独立设计。
- **代码证据**：`internal/adapter/httpapi/v1/install_handler.go`；签名格式见 ADR-043。
- **复查时机**：对外开放第三方包安装、建立制品分发渠道或需要吊销/时间戳时。
- **完成判据**：包仓库推送/拉取/版本列表有契约测试；签名制品与公钥分发、吊销和时间戳方案冻结；发布脚本可发布到仓库；安全基线与追踪矩阵同步。
- **关闭证据**：待补。

### 4.4 工程、运维与治理遗留

#### DEF-023：测试环境托管、资源隔离与进程管理

- **责任角色**：测试负责人、运维负责人、开发负责人。
- **来源**：[S0-001](../09-execution/S0-001-engineering-skeleton.md) 的完成限制。
- **现状与暂缓原因**：早期测试环境的资源限制、日志轮转、进程托管、数据初始化和隔离未系统建设；部署脚本仍使用 `--network host`，未设置 `--memory`、`--cpus` 或日志策略；systemd 单元文件虽已备好但未投入使用，部署形态（systemd 与容器/compose）未选定。本机可运行不等于环境可重复、可恢复。
- **复查时机**：提供共享测试/预发布环境、多人协作或长时间运行测试前。
- **完成判据**：选定部署形态并落实资源限额、日志轮转、进程托管和数据重置，可重复执行；测试库隔离及 `_test` 保护保持有效；运行手册和验收记录齐备。
- **关闭证据**：待补。

#### DEF-024：备份恢复、保留策略与恢复演练

- **责任角色**：运维负责人、测试负责人、安全负责人。
- **来源**：[可观测性、备份与灾备](../05-operations/observability-backup-and-dr.md)、[部署、发布与运维](../05-operations/deployment-release-and-operations.md)、[S0-001](../09-execution/S0-001-engineering-skeleton.md)。
- **现状与暂缓原因**：已有备份规范，但没有已验收的自动备份、保留、恢复和灾难恢复演练证据。
- **复查时机**：生产或预发布承载真实数据前；RPO/RTO 需先由责任角色冻结。
- **完成判据**：RPO/RTO、加密、保留和异地策略明确；自动备份有监控；完成至少一次从备份恢复到可用环境的演练并记录耗时、数据校验和问题闭环。
- **关闭证据**：待补。

#### DEF-025：日志、指标、告警与运行手册

- **责任角色**：运维负责人、开发负责人、测试负责人。
- **来源**：[可观测性、备份与灾备](../05-operations/observability-backup-and-dr.md)、[部署、发布与运维](../05-operations/deployment-release-and-operations.md)、[ADR-021](../02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md)。
- **现状与暂缓原因**：当前以基础结构化日志为主，Outbox 超限仅日志；缺少完整指标、告警、仪表板和针对积压、审计失败、迁移、备份等的运行手册。
- **复查时机**：持续 worker、外部投递、多实例或生产环境启用前；与 DEF-002、DEF-008 联动。
- **完成判据**：定义并验证关键 RED/资源/积压/失败指标和告警级别；告警有处置手册且不含敏感载荷；通过故障注入验证告警到处置的闭环。
- **关闭证据**：[S5-001](../09-execution/S5-001-observability-baseline.md)（指标/日志）、[S5-007](../09-execution/S5-007-alerting-and-runbook.md)（告警级别与手册）、[S5-008](../09-execution/S5-008-monitoring-dashboards.md)（Prometheus/Grafana）、[S5-010](../09-execution/S5-010-alertmanager.md)（Alertmanager 外发与抑制，已用临时接收器验证 firing 通知）、[S5-005](../09-execution/S5-005-dependency-failure-drill.md)（依赖故障注入与处置）。AI 降级告警补充于 [S6-001](../09-execution/S6-001-ai-gateway.md)（`MetaweaveAICircuitOpen/MetaweaveAIDegraded/MetaweaveAIInvalidResponses`）。生产 IM/邮件渠道与 SLA 属部署环境配置，不阻塞本项关闭。

#### DEF-026：发布流水线与供应链安全

- **责任角色**：运维负责人、开发负责人、安全负责人。
- **来源**：[S0-002](../09-execution/S0-002-github-remote-and-ci.md) 的非目标。
- **现状与暂缓原因**：CI 已覆盖质量、真实数据库集成、SBOM 生成、`govulncheck` 漏洞扫描与制品构建；部署流水线、制品仓库、镜像发布、环境提升与制品签名尚未交付。
- **复查时机**：构建正式发布制品、部署预发布/生产或引入发布供应链要求时。
- **完成判据**：版本化不可变制品、SBOM、漏洞扫描、签名和环境提升进入流水线；发布可追踪、可回退；秘密与权限最小化；在测试环境完成一次端到端发布和回退验证。
- **关闭证据**：待补。

#### DEF-027：已交付高风险的独立评审

- **责任角色**：项目负责人、安全负责人、测试负责人。
- **来源**：[ADR-018](../02-architecture/adr/ADR-018-s0-engineering-baseline.md)、[S0-001](../09-execution/S0-001-engineering-skeleton.md)、[S0-002](../09-execution/S0-002-github-remote-and-ci.md)。
- **现状与暂缓原因**：文档明确单人项目 CI 通过不等于独立评审通过；权限、动态 SQL、公式、事务和 AI 等高风险面需要保留外部复核证据。
- **复查时机**：高风险能力发布前，至少先覆盖当前权限、元数据发布、CRUD/公式、动作/Outbox、工作流与生命周期。
- **完成判据**：由非实现者完成有范围的评审，记录版本、威胁/边界、发现、整改和残余风险；阻断问题关闭或由有权角色正式接受；证据链接到需求追踪矩阵。
- **关闭证据**：[S8-001](../09-execution/S8-001-independent-review-and-remediation.md)：HEAD `73e4c75` 独立评审（无 P0、3 项 P1、6 项 P2），整改提交 `689518e`，回归测试与 `make check` 通过；残余风险已记录。

#### DEF-028：README 与需求追踪矩阵现状漂移

- **责任角色**：开发负责人、测试负责人。
- **来源**：`README.md`、`docs/08-traceability/requirements-traceability-matrix.md` 与已交付 S3-002/S3-003 代码和文档的对照。
- **现状与暂缓原因**：已按阶段同步 README 与追踪矩阵；为避免再次漂移，新增 Markdown 相对链接检查并纳入 `make check`/CI。
- **复查时机**：下一次阶段验收前；此后每次阶段完成必须同步。
- **完成判据**：README 准确列出已实现与未实现能力；追踪矩阵按需求关联设计、代码、测试和未关闭 DEF 项；不存在把历史状态写成当前状态的表述；链接检查通过。
- **关闭证据**：`make link-check`（`scripts/linkcheck`）校验 README 与 `docs/**` 相对链接，`TestCheckFindsBrokenRelativeLinks` 覆盖缺失链接；README 已列出 S0–S8 交付与未实现边界；RTM 已同步 S6/S7 证据及 DEF-035 签名/SBOM 状态。

#### DEF-033：Go module 路径复审

- **责任角色**：开发负责人、运维负责人。
- **来源**：[ADR-018](../02-architecture/adr/ADR-018-s0-engineering-baseline.md) 要求正式公开发布前按实际仓库地址重审模块路径；[S0-002](../09-execution/S0-002-github-remote-and-ci.md) 已记录仓库公开。
- **现状与暂缓原因**：S0-003 已按公开仓库路径改为 `github.com/huzibaile/metaweave`；`manifest.apiVersion` 保持 `metaweave/v1alpha1`（合同契约，不随模块路径变化）。
- **代码证据**：`go.mod`、`internal/domain/metadata/manifest.go`。
- **复查时机**：确认正式发布定义后立即复审；发布第一个对外版本前必须关闭。
- **完成判据**：明确正式发布定义；模块路径按决议修改（含全部 import 和 CI）或记录保持现状的批准理由；构建与集成测试通过。
- **关闭证据**：[S0-003](../09-execution/S0-003-go-module-path.md)；模块重命名后全量单测与真库集成通过。

#### DEF-034：前端运行时与可视化设计器边界

- **责任角色**：产品负责人、架构负责人。
- **来源**：[S1-001](../09-execution/S1-001-metadata-and-permission-kernel.md)、[S3-002](../09-execution/S3-002-workflow-and-state-machine.md)、[S3-003](../09-execution/S3-003-document-lifecycle-and-batch.md)。
- **现状与暂缓原因**：仓库无前端实现；可视化设计器、流程图形设计器、草稿自动保存和协作编辑均留在各阶段非目标中。TECH-TBD-02（双端公式/前端栈）与 PRODUCT-TBD-04（设计器用户与权限范围）未冻结，是否及何时立项属于产品决策。
- **代码证据**：不适用。
- **复查时机**：产品负责人冻结前端技术栈和设计器范围时；与 DEF-021 的双端公式联动。
- **完成判据**：需求和 ADR 冻结前端栈、设计器用户与权限、自动保存/协作语义；实现后有对应的权限、审计和端到端测试证据。
- **关闭证据**：待补。

### 4.5 S4 包安装遗留

#### DEF-035：包签名与 SBOM

- **责任角色**：架构负责人、开发负责人、运维负责人。
- **来源**：[ADR-024](../02-architecture/adr/ADR-024-s4-package-manifest-and-installation.md) 与 [S4-001](../09-execution/S4-001-package-manifest-and-installation.md) 非目标。
- **现状与暂缓原因**：S4-009 已按 ADR-043 交付 Ed25519 清单签名、安装端静态信任公钥验签、可选强制签名与签名命令行；S4-010 在发布制品中生成 CycloneDX 1.5 SBOM 并记录摘要。远程包仓库、签名制品分发、时间戳与吊销拆分为 DEF-046。
- **代码证据**：`internal/app/metadata/install.go`（`verifyManifestSignature`）、`internal/domain/metadata/manifest.go`（`Sign`/`CanonicalBytes`）、`cmd/metaweave-sign/main.go`、`internal/platform/sbom/sbom.go`、`cmd/metaweave-sbom/main.go`、`deploy/release/build-release.sh`。
- **复查时机**：对外开放第三方包安装或建立制品分发渠道前。
- **完成判据**：冻结签名算法、密钥管理和信任链方案；安装入口验签并可强制；SBOM 随发布产物生成。已完成；包仓库/制品分发拆分为 DEF-046。
- **关闭证据**：[ADR-043](../02-architecture/adr/ADR-043-package-manifest-signature.md)、[S4-009](../09-execution/S4-009-package-manifest-signature.md)、[S4-010](../09-execution/S4-010-release-sbom.md)；`TestInstallPackage*Signature*`、`TestLoadPackageTrust`、`TestRunSignsManifest`、`TestParseAndGenerateDeterministicSBOM`。

#### DEF-036：包 Contract 结构删除机制

- **责任角色**：架构负责人、开发负责人。
- **来源**：[ADR-024](../02-architecture/adr/ADR-024-s4-package-manifest-and-installation.md) 与 [S4-001](../09-execution/S4-001-package-manifest-and-installation.md) 非目标。
- **现状与暂缓原因**：升级仅允许扩展式变更（新增资源/字段、放宽约束），已发布结构永不可删除；长期演进会累积废弃字段。删除涉及存量数据迁移、下游依赖包兼容和回滚语义，需要独立设计。
- **代码证据**：`internal/app/metadata/install.go`（`checkExpandOnly`）。
- **复查时机**：出现首个确需删除已发布字段/资源的包演进需求时。
- **完成判据**：ADR 冻结删除语义（含数据迁移、依赖包影响、回滚和废弃期）；实现对删除做显式声明与数据校验；单元与集成测试覆盖删除、迁移和回滚；追踪矩阵同步。
- **关闭证据**：[ADR-042](../02-architecture/adr/ADR-042-package-contract-deprecation-and-removal.md)、[S7-003](../09-execution/S7-003-package-structure-deprecation-and-removal.md)；`deprecation_test.go` 与 `deprecation_integration_test.go`；`000020` 迁移使用 `ADD COLUMN IF NOT EXISTS`，并发迁移测试通过（提交 `f58c4d6`）。

#### DEF-037：包内权限与工作流种子分发

- **责任角色**：架构负责人、开发负责人。
- **来源**：[ADR-024](../02-architecture/adr/ADR-024-s4-package-manifest-and-installation.md) 与 [S4-001](../09-execution/S4-001-package-manifest-and-installation.md) 范围说明。
- **现状与暂缓原因（已交付）**：S4-003 按 ADR-026 在清单增加 `seeds` 段（roles/grants/workflows），种子随安装事务落库，升级幂等刷新、停用保留、回滚按快照恢复；角色名为全局身份、升级只增不删等边界见 ADR。
- **代码证据**：`internal/domain/metadata/manifest_seeds.go`、`internal/app/metadata/seeds.go`、`internal/adapter/seeding/sink.go`。
- **复查时机**：需要包级私有角色身份、按包删除种子或跨包角色共享时复审。
- **完成判据**：清单模型扩展权限/工作流种子段并通过 ADR；安装事务内落种子且可回滚；升级/停用/回滚语义一致；集成测试覆盖；追踪矩阵同步。
- **关闭证据**：S4-003 交付记录（[执行文档](../09-execution/S4-003-package-seeds.md)）；单元用例 `TestManifestValidateSeeds`、`TestInstallPackageSeedsInstalled`、`TestInstallPackageSeedsRequireSink`、`TestRollbackReappliesSeeds`；集成用例 `TestPackageSeedInstallation`；`go vet`、全量单元、`-race` 与真库集成通过。

#### DEF-038：多文件目录制品安装 — 已关闭

- **责任角色**：开发负责人。
- **来源**：[ADR-024](../02-architecture/adr/ADR-024-s4-package-manifest-and-installation.md) 非目标。
- **关闭结论**：ZIP 目录制品（根 `manifest.json` + `assets/**`）已支持；压缩包/文件数/单文件/总量限额、安全解压、资产按版本存储与回滚、同版本资产冲突检测均已实现。
- **代码证据**：`internal/adapter/httpapi/v1/package_archive.go`、`internal/app/metadata/install.go`、`internal/adapter/postgres/metadata/repository.go`、`migrations/000021_s4_package_assets.sql`。
- **关闭证据**：[ADR-045](../02-architecture/adr/ADR-045-package-directory-artifacts.md)、[S4-011](../09-execution/S4-011-package-directory-artifacts.md)；单测 6 组、真库测试 2 组；`make check` 与全量集成测试通过；资产签名缺口登记为 DEF-045。
- **剩余限制**：资产签名依赖清单信任公钥配置（DEF-043）；无容量配额与删除回收。

#### DEF-039：公式计算结果的存储精度

- **责任角色**：架构负责人、开发负责人。
- **来源**：[S4-004 采购样板](../09-execution/S4-004-purchase-request-sample.md) 交付记录。
- **现状与暂缓原因**：公式结果是十进制值，写入 JSONB 时编码为 JSON number（有限小数），回读可经过 float64 表示；原始输入（数量/单价/税率）以字符串保存并在每次写入时重算，但直接读取存储值的地方可能看到精度漂移。关闭需要先由 DEC-004 冻结金额存储与舍入口径，影响面包括 JSONB 编码、API 输出与报表。
- **代码证据**：`internal/app/document/service.go`、`internal/domain/formula/eval.go`、`internal/platform/decimal/decimal.go`。
- **复查时机**：DEC-004 冻结金额精度，或出现金额核对/审计要求存储值精确。
- **完成判据**：确定十进制存储格式与舍入规则；存储值与重算值一致且可验证；单元与真库集成覆盖小数、税额与汇总；文档、ADR 与追踪矩阵同步。
- **关闭证据**：待补。

#### DEF-040：公式语言缺少日期时间函数

- **责任角色**：产品负责人、架构负责人。
- **来源**：[S4-005 设备维修样板](../09-execution/S4-005-repair-ticket-sample.md) 交付记录。
- **现状与暂缓原因**：S4-007 已交付 `DateTimeValue`、`now()`、`date_add`、`date_diff`，冻结 UTC/RFC3339、月末夹取、跨 DST 绝对时长与错误语义；SLA 可计算截止时间与差值。
- **代码证据**：`internal/domain/formula/ast.go`、`internal/domain/formula/eval.go`。
- **复查时机**：出现 SLA 倒计时、任务到期、超期提醒等需求，或扩展公式函数集时。
- **完成判据**：冻结日期时间类型与函数语义（时区、精度、边界）；公式求值、文档服务与 UI Schema 支持；测试覆盖跨日、DST 与空值；ADR 与追踪矩阵同步。
- **关闭证据**：[ADR-039](../02-architecture/adr/ADR-039-formula-datetime.md)、[S4-007](../09-execution/S4-007-formula-datetime.md)；日期函数与文档内求值测试通过。

#### DEF-041：设计态 AI 生成与人工审批流

- **责任角色**：产品负责人、架构负责人、开发负责人。
- **来源**：[S6-001 模型网关与受控 AI 动作](../09-execution/S6-001-ai-gateway.md) 边界记录。
- **现状与暂缓原因**：S6-001 已交付运行态 AI 动作注册、模型网关、权限/配额/幂等/降级与审计，但 AI-001 验收要求的设计态能力——自然语言生成实体/字段/公式/流程草稿、差异预览、人工确认后发布——尚未实现。该链路涉及设计器界面、草稿版本与发布审批，超出当前后端范围。
- **代码证据**：`internal/app/ai/design.go`、`internal/adapter/httpapi/v1/design_handler.go`、`internal/app/metadata/design.go`、`migrations/000022_ai_design_drafts.sql`。
- **复查时机**：扩展设计器 UI、存量包 AI 增量设计或资源级授权内建时重新评估。
- **完成判据**：生成→差异预览→人工确认→草稿落库→发布审批全链路可追踪；记录模型、Prompt 版本、审批人与确认内容；测试覆盖拒绝、篡改、超时与越权；追踪矩阵与实施文档同步。
- **关闭证据**：S6-010 与 ADR-046。`POST /ai/design-drafts` 生成完整 `PackageManifest` 提案并落库（模型能力 `design.package`、Prompt 版本 `design.package.v1`、提案 SHA-256、结构化 diff）；`POST /ai/design-drafts/{id}/decision` 实施四眼审批与哈希校验；`POST /ai/design-drafts/{id}/apply` 由审批人调用既有安装事务发布。测试覆盖：提案校验/命名空间不一致/已存在命名空间拒绝、创建人自批拒绝、非审批人应用拒绝、哈希篡改冲突、拒绝后不可应用、重复应用冲突、超时/无路由/网关不可用映射、真实仓储往返。首版仅支持新命名空间，存量包增量设计作为后续事项在文档中记录。

#### DEF-042：AI 运营证据：RAG、工具执行与评测告警

- **责任角色**：架构负责人、安全负责人、运维负责人。
- **来源**：[S6-001 模型网关与受控 AI 动作](../09-execution/S6-001-ai-gateway.md) 边界记录。
- **现状与暂缓原因**：RAG 已由 S6-011 交付（`REAL[]` 向量、文档 ACL 过滤、引用回传、OpenAI 兼容 embedding）；S6-012 补齐服务端工具白名单（`knowledge`、`document_lookup`）、2 次/8 KiB 上限、越权拒绝与失败降级、`metaweave_ai_tool_total`/`metaweave_ai_quota_total` 指标、工具失败/配额告警与独立降级记录；异步慢任务与生产评测趋势看板拆出为 DEF-049。
- **代码证据**：`internal/adapter/ai/gateway/`、`internal/app/ai/service.go`、`internal/app/knowledge/`、`internal/adapter/ai/embedding/`、`internal/adapter/postgres/knowledge/`、`migrations/000024_ai_knowledge.sql`、`internal/app/ai/eval/`、`cmd/metaweave-eval/`、`internal/platform/metrics`。
- **复查时机**：接入知识问答、工具调用或准备 AI-001 发布验收时。
- **完成判据**：检索按主体权限过滤且引用不越权；工具执行有白名单、参数范围与循环上限；评测集与离线评测可重复；降级/超时/配额有指标、告警与独立记录；文档、ADR 与追踪矩阵同步。
- **关闭证据**：[S6-012](../09-execution/S6-012-ai-tool-execution.md) 与 [ADR-049](../02-architecture/adr/ADR-049-ai-tool-execution.md)；`TestInvokeExecutesWhitelistedToolAndInjectsResult`、`TestInvokeToolForbiddenDeniesBeforeModelCall`、`TestInvokeToolFailureDegradesButContinues`、`TestRegisterActionRejectsUnknownOrExcessiveTools`、`TestDocumentLookup*`、`TestInvokeRecordsQuotaRejectionMetric`；告警 `MetaweaveAIToolFailures`、`MetaweaveAIQuotaRejected`；RAG 部分见 [S6-011](../09-execution/S6-011-ai-knowledge-retrieval.md) 与 ADR-048。

#### DEF-049：AI 异步慢任务与评测趋势看板

- **责任角色**：架构负责人、运维负责人、产品负责人。
- **来源**：[S6-012 AI 工具执行](../09-execution/S6-012-ai-tool-execution.md) 边界与 [ADR-049](../02-architecture/adr/ADR-049-ai-tool-execution.md)。
- **现状与暂缓原因**：当前工具在模型调用前同步执行，受动作超时约束；批量索引、长文档处理、定期评测与趋势看板仍缺少持久化异步任务、重试/租约与运营视图。离线评测 CLI 已存在，但未形成按日趋势与发布门禁。
- **代码证据**：`internal/app/ai/service.go`、`internal/app/ai/eval/`、`cmd/metaweave-eval/`、`internal/platform/metrics`。
- **复查时机**：AI 动作出现超过 15 秒的同步工具、需要按时段统计质量/成本、或 AI-001 发布验收要求趋势证据时。
- **完成判据**：异步任务持久化、租约与重试有界；任务状态可查询且与调用记录关联；评测按日/版本留存并可对比；失败/延迟/成本看板与告警接通；文档、ADR 与追踪矩阵同步。

#### DEF-047：Embedding 提供方选型与生产接入

- **责任角色**：架构负责人、安全负责人、运维负责人。
- **来源**：[S6-011 AI 知识检索](../09-execution/S6-011-ai-knowledge-retrieval.md) 与 ADR-048。
- **现状与暂缓原因**：RAG 代码链路与提供方注册表已完成（`Embedder` 端口、`Register` 工厂、`METAWEAVE_AI_EMBEDDING_PROVIDER`），但尚未冻结生产提供方：价格/配额、数据出境与分级、国产化网络可达性、维度与模型版本都需要选型确认。当前默认 `openai` 兼容工厂，测试可用硅基流动/百炼/智谱或本地 Ollama。
- **代码证据**：`internal/adapter/ai/embedding/{client,provider}.go`、`internal/app/knowledge/service.go`、`cmd/metaweave/main.go`、`migrations/000024_ai_knowledge.sql`、`migrations/000025_ai_knowledge_field_permissions.sql`。
- **复查时机**：确定生产 embedding 供应商、采购/合规评审、或需要按数据分级路由向量化服务时。
- **完成判据**：选定提供方与模型版本并冻结维度；真实凭据、超时、限流与重试策略落实；按数据分级决定外部/内网路由；端到端 RAG 验收与容量/成本记录；运维手册与追踪矩阵同步。
- **关闭证据**：待补。

#### DEF-044：独立评审批次整改（S6-003…S7-002）

- **责任角色**：后端负责人、安全负责人。
- **来源**：S6-003…S7-002 独立评审报告（HEAD `73e4c75`）。
- **现状与暂缓原因**：评审发现 3 项 P1 与 6 项 P2：派生列绕过字段读策略、包停用/启用审计 fail-open、retention/outbox 运维接口无授权无审计，以及租约、写回、聚合截断、深度上限、执行记录终态等技术债。本次集中整改，不改变既有 API 契约。
- **代码证据**：`internal/app/document/field_policy.go`、`internal/app/metadata/install.go`、`internal/adapter/httpapi/v1/{operations,retention_handler,action_handler}.go`、`internal/adapter/postgres/{action,retention}`。
- **复查时机**：后续修改字段策略、运维接口或 outbox 写回语义时。
- **完成判据**：P1 全部关闭且有回归测试；P2 有明确处置（修复或文档化）；文档与运行手册同步。
- **关闭证据**：`unreadableFields` 读策略闭包复用于过滤/聚合；停用/启用审计移入事务并新增 `TestDeactivateAuditFailureFailsClosed`；运维令牌 `METAWEAVE_OPERATIONS_TOKEN` + `opsAudit`；租约按批次推导、写回限定 worker、死信清扫跳过有效租约；聚合返回 `truncated`；深度超限 fail-closed；执行记录仅删终态并要求影响行数；`go test ./...` 与集成编译通过。

#### DEF-045：包资产内容签名 — 已关闭

- **责任角色**：安全负责人、开发负责人。
- **来源**：[ADR-045](../02-architecture/adr/ADR-045-package-directory-artifacts.md) 已知限制。
- **关闭结论**：清单新增 `assets[]`（路径 + SHA-256），进入规范化序列化、摘要与 Ed25519 签名载荷；安装端要求实际资产与声明完全一致，篡改、缺失、多余与未声明资产均拒绝。
- **代码证据**：`internal/domain/metadata/manifest.go`、`internal/app/metadata/install.go`、`internal/adapter/httpapi/v1/package_archive.go`。
- **关闭证据**：清单校验与安装篡改测试 5 组、真库版本/回滚/冲突测试；`make check` 与全量集成测试通过；ADR-045、S4-011、RTM PKG-001 同步。
- **剩余限制**：签名字段本身仍依赖安装端信任公钥配置（ADR-043）。

## 5. 新事项模板

复制以下结构，使用下一个未占用的 `DEF-NNN`；不得直接保留模板中的说明文字作为正式条目。

```markdown
#### DEF-NNN：简短、可独立关闭的标题

- **责任角色**：填写负责决策/实施/验收的角色。
- **来源**：链接需求、ADR、阶段文档、PR、提交或缺陷。
- **现状与暂缓原因**：记录当前真实行为、影响、风险以及为什么现在不做。
- **代码证据**：填写源码路径；非代码事项写“不适用”。
- **复查时机**：填写具体阶段、发布门禁或可观察的触发条件。
- **完成判据**：填写可测试、可验收的条件，包含需要同步的文档和追踪关系。
- **关闭证据**：待补；关闭时填写 PR/提交、测试、验收及文档证据。
```

同时在总览表登记 ID、标题、类别、优先级和状态，在下方变更记录追加一条；若总数或优先级分布变化，同步更新第 1 节基线统计。

## 6. 变更记录

| 日期 | 变更 | 原因/证据 |
| --- | --- | --- |
| 2026-12-14 | 补登 DEF-047（embedding 提供方选型与生产接入）；基线 46 项，已关闭 34，余 12（P0 0、P1 1、P2 11）。 | [S6-011](../09-execution/S6-011-ai-knowledge-retrieval.md)；提供方注册表与配置已预留，选型待定。 |
| 2026-12-10 | 建立登记册；将截图四项拆为 DEF-001～DEF-007；补登 DEF-008～DEF-029；建立新增、实施、验证、完成、取消和复查规则。 | 原四项只存在于重构沟通记录；统一收敛 S0–S3 仍有效的明确遗留，并记录代码与审计契约冲突。 |
| 2026-12-10 | 补登 DEF-030～DEF-034（字段级权限、组织级批量权限、元数据校验范围、module 路径复审、前端/设计器边界）；更新 DEF-023 测试环境细节；修复目录重构后的失效文档链接。 | 独立文档审计子代理发现遗漏候选；docs 目录已重构为 04-quality/05-operations/06-security。 |
| 2026-12-10 | 补登 DEF-035～DEF-038（包签名/SBOM/仓库、Contract 结构删除、包内权限与工作流种子、多文件目录制品）；基线更新为 38 项。 | [ADR-024](../02-architecture/adr/ADR-024-s4-package-manifest-and-installation.md) 与 [S4-001](../09-execution/S4-001-package-manifest-and-installation.md) 非目标落地登记。 |
| 2026-12-10 | 补登 DEF-039（公式计算结果存储精度）；基线更新为 39 项。 | [S4-004 采购样板](../09-execution/S4-004-purchase-request-sample.md) 交付记录。 |
| 2026-12-10 | 补登 DEF-040（公式语言缺少日期时间函数）；基线更新为 40 项，P2 16 项。 | [S4-005 设备维修样板](../09-execution/S4-005-repair-ticket-sample.md) 交付记录（SLA 只能存目标分钟数）。 |
| 2026-12-12 | 关闭 DEF-014（Outbox 多实例协调与消费者幂等）；剩余 36 项。 | [S6-002](../09-execution/S6-002-outbox-multi-instance-lease.md) 与 [ADR-030](../02-architecture/adr/ADR-030-outbox-multi-instance-lease.md) 交付。 |
| 2026-12-12 | DEF-009 进入待验证（S6-004）：JWT Bearer 认证与 header 回退已实现，IdP/轮换/吊销待接。 | [ADR-032](../02-architecture/adr/ADR-032-http-principal-authentication.md) 与 [S6-004](../09-execution/S6-004-http-authentication.md)。 |
| 2026-12-13 | DEF-010、DEF-019、DEF-031 关闭（S8-002）：组织树与 all/self/org/org_subtree 行级范围在文档 CRUD、列表、聚合、批量与动作链路统一生效。 | [ADR-047](../02-architecture/adr/ADR-047-organization-and-row-data-scope.md) 与 [S8-002](../09-execution/S8-002-organization-and-data-scope.md)。 |
| 2026-12-12 | 关闭 DEF-008（统一审计失败语义）；剩余 35 项，P0 降为 2 项。 | [S6-003](../09-execution/S6-003-audit-failure-semantics.md) 与 [ADR-031](../02-architecture/adr/ADR-031-audit-failure-semantics.md) 交付；故障注入测试通过。 |
| 2026-12-13 | DEF-019 补齐受控聚合（S3-006）；列表/查询/排序/分页/聚合已满足，字段级与数据范围权限仍待补。 | [S3-006](../09-execution/S3-006-document-aggregation.md) 与 [ADR-034](../02-architecture/adr/ADR-034-controlled-document-aggregation.md)。 |
| 2026-12-13 | 关闭 DEF-015（保留期清理）；剩余 33 项，P2 降为 15 项。 | [S6-006](../09-execution/S6-006-data-retention.md) 与 [ADR-035](../02-architecture/adr/ADR-035-data-retention-and-purge.md) 交付；默认关闭、有界删除、真库验证与运行手册。 |
| 2026-12-13 | 关闭 DEF-001（字段默认值）；剩余 32 项，P1 降为 15 项。 | [S3-007](../09-execution/S3-007-field-defaults.md) 冻结语义并补测试；UI Schema 暴露验证。 |
| 2026-12-13 | 关闭 DEF-003（JSONB 唯一/索引）；剩余 31 项，P1 降为 14 项。 | [S4-006](../09-execution/S4-006-jsonb-unique-indexes.md) 与 [ADR-036](../02-architecture/adr/ADR-036-jsonb-unique-and-index-constraints.md)；真库唯一/索引验证。 |
| 2026-12-13 | 关闭 DEF-006（metadata 扫描去重）；剩余 30 项，P1 降为 13 项。 | [S1-002](../09-execution/S1-002-metadata-scan-deduplication.md)；泛型 collectRows 收敛扫描逻辑。 |
| 2026-12-13 | 关闭 DEF-004、DEF-007；剩余 28 项，P1 降为 11 项。 | [S2-002](../09-execution/S2-002-lifecycle-and-batch-convergence.md)；生命周期唯一流程与批处理动作表。 |
| 2026-12-13 | 关闭 DEF-018；剩余 27 项，P1 降为 10 项。 | [ADR-037](../02-architecture/adr/ADR-037-workflow-instance-disposal.md) 与 [S3-008](../09-execution/S3-008-workflow-instance-disposal.md)；删除/恢复与流程实例原子联动。 |
| 2026-12-13 | 关闭 DEF-032；剩余 26 项，P2 降为 14 项。 | [S1-003](../09-execution/S1-003-publish-validation-scope.md)；发布校验 V1–V11 清单与测试对应。 |
| 2026-12-13 | 关闭 DEF-033；剩余 25 项，P2 降为 13 项。 | [S0-003](../09-execution/S0-003-go-module-path.md)；模块路径对齐公开仓库。 |
| 2026-12-13 | 关闭 DEF-013；剩余 24 项，P1 降为 9 项。 | [ADR-038](../02-architecture/adr/ADR-038-outbox-webhook-delivery.md) 与 [S5-011](../09-execution/S5-011-outbox-webhook-delivery.md)；签名 Webhook 通道。 |
| 2026-12-13 | 关闭 DEF-012（软删除文档保留期清理，S6-006）、DEF-009（OIDC/JWKS 与生产模式守卫，S6-008）、DEF-035（包签名+SBOM），新增 DEF-046；余 16 项（P0 1、P1 4、P2 11）。 | [ADR-032](../02-architecture/adr/ADR-032-http-principal-authentication.md)、[S6-008](../09-execution/S6-008-oidc-jwks-authentication.md)、[ADR-043](../02-architecture/adr/ADR-043-package-manifest-signature.md)、[S4-009](../09-execution/S4-009-package-manifest-signature.md)。 |
| 2026-12-13 | 关闭 DEF-025（可观测性/告警）；余 18 项（P0 2、P1 5、P2 11）。 | [S5-010](../09-execution/S5-010-alertmanager.md) 外发验证、[S5-005](../09-execution/S5-005-dependency-failure-drill.md) 故障演练；新增 AI 降级告警。 |
| 2026-12-13 | 关闭 DEF-027（独立评审）与 DEF-013、DEF-040 状态同步；余 19 项（P0 2、P1 6、P2 11）。 | [S8-001](../09-execution/S8-001-independent-review-and-remediation.md)；总览表与变更记录对齐。 |
| 2026-12-13 | 关闭 DEF-044（独立评审整改）；基线更新为 43 项，剩余 21 项。 | 3 项 P1 + 6 项 P2 修复，新增回归测试与运维令牌文档。 |
| 2026-12-13 | 关闭 DEF-038（目录制品 ZIP），新增 DEF-045（资产签名）；基线 45 项，已关闭 29，余 16（P0 1、P1 4、P2 11）。 | [ADR-045](../02-architecture/adr/ADR-045-package-directory-artifacts.md)、[S4-011](../09-execution/S4-011-package-directory-artifacts.md)；安全解压、限额、按版本资产、回滚与冲突测试。 |
| 2026-12-13 | 关闭 DEF-045（资产声明与校验）；基线 45 项，已关闭 30，余 15（P0 1、P1 4、P2 10）。 | 清单 `assets[]` 进入签名载荷；安装端逐项校验，篡改/缺失/多余资产测试与全量集成通过。 |
| 2026-12-13 | 关闭 DEF-040；剩余 23 项，P2 降为 12 项。 | [ADR-039](../02-architecture/adr/ADR-039-formula-datetime.md) 与 [S4-007](../09-execution/S4-007-formula-datetime.md)；公式日期时间函数。 |
| 2026-12-12 | 关闭 DEF-002（Outbox 死信隔离与人工重放）；剩余 34 项，P1 降为 16 项。 | [S6-005](../09-execution/S6-005-outbox-dead-letter.md) 与 [ADR-033](../02-architecture/adr/ADR-033-outbox-dead-letter.md) 交付；毒事件隔离、重放与指标集成测试通过。 |
| 2026-12-13 | 关闭 DEF-041（设计态 AI 草案、四眼审批与安装发布）。 | [S6-010](../09-execution/S6-010-ai-design-draft-approval.md) 与 [ADR-046](../02-architecture/adr/ADR-046-ai-design-draft-approval.md) 交付；AI-001 设计态链路补齐。 |
| 2026-12-12 | 补登 DEF-041、DEF-042（设计态 AI 与人工审批；RAG/工具执行/评测告警运营证据）；基线更新为 42 项，新增 2 项 P1。 | [S6-001](../09-execution/S6-001-ai-gateway.md) 与 [ADR-029](../02-architecture/adr/ADR-029-ai-gateway-and-controlled-actions.md) 边界记录；AI-001 仍为部分实现。 |
| 2026-12-10 | 关闭 DEF-020（主子文档与引用完整性）。 | [S4-002](../09-execution/S4-002-master-detail-and-reference-integrity.md) 与 [ADR-025](../02-architecture/adr/ADR-025-s4-master-detail-and-reference-integrity.md) 交付。 |
| 2026-12-14 | 关闭 DEF-016（流程定义不可变版本与包内同步），基线 47 项、已关闭 36、余 11（P0 0、P1 0、P2 11）。 | [ADR-050](../02-architecture/adr/ADR-050-workflow-definition-versioning.md) 与 [S3-012](../09-execution/S3-012-workflow-definition-versioning.md)；版本迁移、实例绑定与幂等种子测试通过。 |
| 2026-12-14 | 关闭 DEF-042（AI 工具执行与告警闭环），新增 DEF-049（异步慢任务/评测趋势）；基线 47 项，已关闭 35，余 12（P0 0、P1 0、P2 12）。 | [S6-012](../09-execution/S6-012-ai-tool-execution.md) 与 [ADR-049](../02-architecture/adr/ADR-049-ai-tool-execution.md)；白名单工具、限额、指标/告警与降级记录测试通过。 |
| 2026-12-10 | 关闭 DEF-037（包内权限与工作流种子分发）；剩余 36 项。 | [S4-003](../09-execution/S4-003-package-seeds.md) 与 [ADR-026](../02-architecture/adr/ADR-026-s4-package-seeds.md) 交付。 |
