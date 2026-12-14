# 需求追踪矩阵

> 文档编号：RTM-001　版本：v0.2.0　状态：草案　更新日期：2026-12-13

## 1. 目的和当前证据边界

本矩阵连接需求、设计、验证方向和运维证据，防止“写了需求但无人实现”或“做了功能但无依据”。

**S0–S7 后端切片已实现并留有执行文档、提交与测试证据；前端运行时、生产运维证据与部分行业/扩展能力仍未交付。** 下文“验证重点”是计划口径，具体已执行用例见对应 `docs/09-execution` 文档；“待实现”表示该需求整体尚未达到验收，不代表没有部分实现。每次迭代应继续补充真实用例 ID、代码/变更、测试报告和发布记录。

状态分别维护：

- 需求状态：已确认、方案基线、待决策、已批准、已废弃。
- 实现状态：待实现、开发中、待验证、已实现、已验收。
- 证据状态：无、部分、完整、过期。
- 发布状态：未发布、灰度、已发布、已回退、已退役。

## 2. 功能与技术需求追踪

| 需求 ID | 需求状态 | 主要设计依据 | 验证重点（计划） | 发布/运维证据（待补） | 实现状态 |
|---|---|---|---|---|---|
| GEN-001 | 已确认 | [总体架构](../02-architecture/overall-architecture.md)、[开发规范](../03-engineering/development-standards.md)、[S0-001 实施](../09-execution/S0-001-engineering-skeleton.md)、[S5-004 实施](../09-execution/S5-004-immutable-offline-artifact.md)、[S4-010 SBOM](../09-execution/S4-010-release-sbom.md) | 目标平台构建、Go 测试、静态检查、可重复制品 | 制品摘要、SBOM、目标平台安装记录 | 部分实现（Makefile/CI/`make check`、可重复离线构建与依赖锁定；CycloneDX SBOM 已随发布制品生成；多平台安装记录待补） |
| GEN-002 | 已确认 | [架构决策](../02-architecture/architecture-decisions.md)、[术语表](../01-product/glossary.md)、[ADR 目录](../02-architecture/adr/) | 评审借鉴/改造/放弃项，不检查同名模块数量 | 架构评审和 ADR 记录 | 已实现（ADR-001–043 与架构决策索引持续维护） |
| GEN-003 | 已确认 | [总体架构](../02-architecture/overall-architecture.md)、[应用包规范](../02-architecture/application-package-and-industry-extension.md) | 移除行业包后构建运行；内核无行业依赖 | 内核独立制品和依赖检查 | 待实现 |
| GEN-004 | 已确认 | [应用包规范](../02-architecture/application-package-and-industry-extension.md)、[路线图](../01-product/roadmap-and-acceptance.md) | 不改内核安装两个行业/应用样板；包冲突和升级 | 包版本、安装升级及回退记录 | 待实现 |
| HOS-001 | 已确认，长期 | [产品范围](../01-product/product-vision-and-scope.md)、[路线图](../01-product/roadmap-and-acceptance.md) | 医院样板分阶段验收；高风险领域独立评审 | 各医院应用独立发布与验收，不在平台首发代替 | 待实现 |
| DB-001 | 已确认 | [数据与 PostgreSQL](../02-architecture/data-and-postgresql-design.md)、[ADR-036](../02-architecture/adr/ADR-036-jsonb-unique-and-index-constraints.md) | 真实 PostgreSQL 类型、事务、锁、约束、JSONB、迁移和恢复 | Dialect 能力表、数据库版本和恢复记录 | 部分实现（JSONB 唯一/索引、事务、迁移、备份恢复已交付；Dialect 能力表与数据库版本矩阵待补） |
| XC-001 | 已确认，矩阵待定 | [信创兼容规范](../02-architecture/xinchuang-compatibility.md) | 明确 CPU/OS/DB/浏览器组合的构建、离线、迁移、长稳和恢复 | 完整兼容声明、真实环境报告和已知限制 | 待实现 |
| AI-001 | 已确认 | [AI 架构](../02-architecture/ai-architecture.md)、[安全基线](../06-security/security-and-compliance-baseline.md)、[ADR-029](../02-architecture/adr/ADR-029-ai-gateway-and-controlled-actions.md)、[S6-001 实施](../09-execution/S6-001-ai-gateway.md) | 设计草稿审批、工具权限、RAG 裁剪、注入、重试和模型降级 | 模型/Prompt/工具版本、评测集、告警和独立降级记录 | 已实现（S6-001：受控 AI 动作注册/资源授权/配额/幂等/输入输出 Schema、OpenAI 兼容网关、超时/重试/熔断/数据分级与降级、注入防护与审计；S6-009：固定评测集、JSON 报告与 CLI；S6-010：设计态 AI 草案、四眼审批与安装发布；S6-011：RAG 切片、文档 ACL 过滤、引用回传与 OpenAI 兼容 embedding；S6-012：服务端工具白名单、参数/数量/长度上限、越权拒绝与失败降级、工具与配额指标/告警。异步慢任务与评测趋势见 DEF-049） |
| FRM-001 | 已确认 | [公式与动作语言](../02-architecture/formula-and-action-language.md)、[S4-002 实施](../09-execution/S4-002-master-detail-and-reference-integrity.md) | 解析、类型、函数、依赖、AST 限制、模糊/差分和 golden | 公式/函数版本、兼容报告和前端运行环境 | 部分实现（S2/S4-002：算术/条件/字符串/聚合与依赖校验；采购样板端到端使用聚合公式，见 S4-004；明细独立写入的聚合刷新见 ADR-027；日期时间函数（ADR-039/S4-007）；完整函数集与双端 golden 待补，见 DEF-021） |
| FRM-002 | 已确认，边界待批准 | [公式与动作语言](../02-architecture/formula-and-action-language.md)、[数据设计](../02-architecture/data-and-postgresql-design.md)、[ADR-021](../02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md)、[S3-001 实施](../09-execution/S3-001-controlled-actions-and-outbox.md) | 授权 CRUD、越权、注入、事务、批量、幂等、重试和审计 | 动作权限、迁移、审计和异常恢复证据 | 部分实现（S3-001：受控动作注册/授权/幂等/超时/事务内 outbox 与审计；通用脚本动作与长任务见 DEF-022） |
| FRM-003 | 已确认 | [公式与动作语言](../02-architecture/formula-and-action-language.md)、[测试策略](../04-quality/test-strategy-and-standards.md) | 前后端 golden、错误类别、前端绕过、服务端重算 | 目标浏览器报告和发布阻断记录 | 待实现 |
| META-001 | 方案基线 | [总体架构](../02-architecture/overall-architecture.md)、[应用包规范](../02-architecture/application-package-and-industry-extension.md)、[S4-002 实施](../09-execution/S4-002-master-detail-and-reference-integrity.md) | 草稿/发布隔离、不可变版本、非法引用、并发和缓存切换 | 元数据版本、发布审批、迁移与回退记录 | 部分实现（S1/S4-001/S4-002：暂存/发布隔离、不可变快照、关系与引用校验；发布审批与缓存切换待补） |
| DOC-001 | 方案基线 | [总体架构](../02-architecture/overall-architecture.md)、[数据设计](../02-architecture/data-and-postgresql-design.md)、[ADR-023](../02-architecture/adr/ADR-023-s3-document-lifecycle-and-batch.md)、[S3-003 实施](../09-execution/S3-003-document-lifecycle-and-batch.md)、[S4-002 实施](../09-execution/S4-002-master-detail-and-reference-integrity.md)、[S3-004 实施](../09-execution/S3-004-document-list-query.md)、[S3-005 实施](../09-execution/S3-005-document-restore.md)、[ADR-034](../02-architecture/adr/ADR-034-controlled-document-aggregation.md)、[S3-006 实施](../09-execution/S3-006-document-aggregation.md) | 主子表 CRUD、状态、乐观锁、约束、事务和故障 | 文档运行时版本、数据一致性和审计证据 | 部分实现（S3-003/S4-002/S3-004/S3-006：生命周期、软删除、批量、主子表与引用完整性、列表检索/排序/分页、受控聚合；字段级与数据范围权限待补，见 DEF-019、DEF-010） |
| WF-001 | 方案基线 | [总体架构](../02-architecture/overall-architecture.md)、[公式与动作语言](../02-architecture/formula-and-action-language.md)、[ADR-022](../02-architecture/adr/ADR-022-s3-workflow-and-state-machine.md)、[S3-002 实施](../09-execution/S3-002-workflow-and-state-machine.md) | 非法跃迁、条件授权、系统主体、重试、取消和状态分离 | 流程版本、实例恢复、任务积压和人工处置记录 | 部分实现（S3-002：定义/实例/迁移/历史；S3-008：删除/恢复与实例处置；S3-012：定义版本化与包内同步；任务分配与超时待补） |
| IAM-001 | 方案基线 | [安全基线](../06-security/security-and-compliance-baseline.md)、[数据设计](../02-architecture/data-and-postgresql-design.md)、[ADR-032](../02-architecture/adr/ADR-032-http-principal-authentication.md)、[S6-004 实施](../09-execution/S6-004-http-authentication.md)、[S6-008 OIDC](../09-execution/S6-008-oidc-jwks-authentication.md)、[S7-001 字段级权限](../09-execution/S7-001-field-level-permissions.md)、[S8-002 组织与数据范围](../09-execution/S8-002-organization-and-data-scope.md) | RBAC/ABAC/组织/字段矩阵、IDOR、缓存撤销、全入口同权 | 权限审批、定期复核、高风险授权和安全事件记录 | 已实现（S1–S8-002：RBAC 决策与授权审计、Bearer JWT/OIDC 主体认证（HS256/RS256/ES256、JWKS 轮换、生产禁止 header）、伪造 header 拒绝、字段级读写策略与脱敏、组织树与 all/self/org/org_subtree 行级数据范围；多租户/ABAC 由 DEF-029 跟踪；令牌吊销与权限审批复核为后续运维增强，不在本期基线） |
| PKG-001 | 方案基线 | [应用包规范](../02-architecture/application-package-and-industry-extension.md)、[ADR-024](../02-architecture/adr/ADR-024-s4-package-manifest-and-installation.md)、[S4-001 实施](../09-execution/S4-001-package-manifest-and-installation.md)、[ADR-026](../02-architecture/adr/ADR-026-s4-package-seeds.md)、[S4-003 实施](../09-execution/S4-003-package-seeds.md) | 依赖、签名/摘要、覆盖冲突、迁移、客户扩展和升级矩阵 | 包清单、SBOM、权限差异、安装升级和恢复证据 | 部分实现（S4-001/S4-003：清单/依赖/扩展式升级/停用/回滚/安装日志、权限与工作流种子随安装分发；清单签名、SBOM 与目录制品（S4-009/S4-010/S4-011）、结构弃用与删除（S7-003）已交付；目录制品、资产声明签名与读取见 S4-011，包仓库/制品分发见 DEF-046） |
| API-001 | 方案基线 | [API 与事件规范](../03-engineering/api-and-event-standards.md)、[数据设计](../02-architecture/data-and-postgresql-design.md)、[S3-004 实施](../09-execution/S3-004-document-list-query.md) | UI/API Schema、参数化查询、错误契约、版本、权限和限流 | API 版本、兼容/弃用记录和发布契约测试 | 部分实现（`/api/v1` 契约、错误码、参数化列表/聚合、认证与字段权限；OpenAPI 发布物、兼容/弃用流程与限流待补） |
| INT-001 | 方案基线 | [API 与事件规范](../03-engineering/api-and-event-standards.md)、[数据设计](../02-architecture/data-and-postgresql-design.md)、[ADR-030](../02-architecture/adr/ADR-030-outbox-multi-instance-lease.md)、[ADR-033](../02-architecture/adr/ADR-033-outbox-dead-letter.md)、[S6-002 实施](../09-execution/S6-002-outbox-multi-instance-lease.md)、[S6-005 实施](../09-execution/S6-005-outbox-dead-letter.md) | Outbox 原子性、至少一次、乱序、重放、死信、Webhook 和 SSRF | 事件版本、中继/消费者监控、死信处置和恢复记录 | 部分实现（S3-001/S6-002/S6-005：事务性 outbox、至少一次投递、多实例租约抢占、租约过期重领、重试上限、死信隔离/列表/人工重放与指标；Webhook 已签名投递，见 ADR-038/S5-011；外部 MQ 与 SSRF 白名单另行立项） |
| AUD-001 | 方案基线 | [安全基线](../06-security/security-and-compliance-baseline.md)、[可观测性与恢复](../05-operations/observability-backup-and-dr.md)、[ADR-031](../02-architecture/adr/ADR-031-audit-failure-semantics.md)、[S6-003 实施](../09-execution/S6-003-audit-failure-semantics.md) | 配置、权限、关键数据、公式、任务和 AI 审计完整性与脱敏 | 审计访问、保留、归档、异常告警和恢复证据 | 部分实现（S1–S6-003：关键操作审计写入、事务内 fail-closed 边界、拒绝类 best-effort、失败指标 `metaweave_audit_write_failures_total`；审计访问控制、保留/归档、异常告警阈值与恢复演练证据待补） |
| OPS-001 | 方案基线 | [部署发布与运维](../05-operations/deployment-release-and-operations.md)、[可观测性与恢复](../05-operations/observability-backup-and-dr.md) | 不可变离线制品、迁移锁、升级、优雅停机、监控、备份和真实恢复 | 发布检查单、运行手册、巡检、恢复和事件记录 | 部分实现（S5-001 监控、S5-002 备份恢复、S5-003 调度与停机、S5-004 离线制品、S5-005 依赖故障、S5-006 升级回退、S6-006 保留期清理；告警、RPO/RTO、异地加密保留待补） |
| EXT-001 | 方案基线 | [总体架构](../02-architecture/overall-architecture.md)、[应用包规范](../02-architecture/application-package-and-industry-extension.md) | Go SDK 版本、权限、事务边界、故障隔离和包升级 | 扩展清单、权限审批、制品和兼容声明 | 待实现 |

## 3. 非功能需求追踪

| 需求 ID | 设计与规范 | 验证重点（计划） | 当前缺口 |
|---|---|---|---|
| NFR-SEC-01 | [安全基线](../06-security/security-and-compliance-baseline.md)、[测试策略](../04-quality/test-strategy-and-standards.md) | 认证、会话、默认拒绝、数据分类、上传/SSRF、供应链、渗透和恢复 | 认证方案、保留期限和客户合规矩阵待决策 |
| NFR-REL-01 | [数据设计](../02-architecture/data-and-postgresql-design.md)、[事件规范](../03-engineering/api-and-event-standards.md) | 事务、隔离、幂等、超时、重试、Outbox、依赖故障和降级 | 可用性 SLO 和恢复目标未量化 |
| NFR-PRF-01 | [测试策略](../04-quality/test-strategy-and-standards.md)、[部署运维](../05-operations/deployment-release-and-operations.md) | 查询/公式/导出限额、基准、负载、压力、浸泡和容量边界 | 用户、并发、数据量和响应目标未量化 |
| NFR-CMP-01 | [架构决策](../02-architecture/architecture-decisions.md)、[API 与事件规范](../03-engineering/api-and-event-standards.md) | API、AST、包、事件、Schema 和扩展的兼容矩阵与升级 | 支持版本窗口和弃用周期待批准 |
| NFR-OPS-01 | [部署运维](../05-operations/deployment-release-and-operations.md)、[可观测性与恢复](../05-operations/observability-backup-and-dr.md) | 离线交付、监控、告警、备份、恢复、升级和事件演练 | RPO/RTO、巡检和值守制度待批准 |
| NFR-AI-01 | [AI 架构](../02-architecture/ai-architecture.md)、[安全基线](../06-security/security-and-compliance-baseline.md) | 版本化评测、权限、提示注入、输出 Schema、人工确认和故障降级 | 场景指标、阈值和模型边界待决策 |
| NFR-DATA-01 | [数据设计](../02-architecture/data-and-postgresql-design.md) | Decimal、时区、逻辑 ID、迁移重复性、约束、备份一致性和归档 | 保留、归档、销毁和租户模型待决策 |

## 4. 待决策项追踪

| 决策 ID | 阻塞的能力/承诺 | 关闭证据 | 当前处理 |
|---|---|---|---|
| TECH-TBD-01 | 可重复构建、数据库基线和制品支持 | 版本 ADR、依赖锁定、真实环境构建和测试 | 未关闭 |
| TECH-TBD-02 | UI Schema、公式编辑器和双端执行 | 前端选型 ADR、AST/golden 技术验证 | 未关闭 |
| TECH-TBD-03 | 工作流、任务、缓存和文件实现 | 组件 ADR、最小部署和降级测试 | 未关闭 |
| XC-TBD-01 | 任何具体信创支持声明 | 完整产品版本矩阵和真实测试报告 | 未关闭 |
| AI-TBD-01 | AI 数据处理、模型接入和上线 | 模型/数据边界评审、隐私和离线评测批准 | 未关闭 |
| NFR-TBD-01 | 生产性能、SLO、RPO/RTO 验收 | 业务容量调查、量化需求和演练结果 | 未关闭 |
| DATA-TBD-01 | 数据模型冻结、多院区和租户隔离 | 数据架构 ADR、安全评审和隔离测试 | 未关闭 |
| PRODUCT-TBD-01 | 项目命名、目标用户和总体架构批准 | 正式名称、目标用户优先级和产品评审记录 | 未关闭 |
| PRODUCT-TBD-02 | 通用性第二行业验证 | 第二行业样板需求和不改内核验收 | 未选择 |
| PRODUCT-TBD-03 | 医院组织、权限和数据模型冻结 | 单院区/多院区/集团化决策及数据架构 ADR | 未关闭，与 DATA-TBD-01 联合评审 |
| PRODUCT-TBD-04 | 设计器角色、权限和开发范围 | 业务用户/实施人员能力矩阵及安全评审 | 未关闭 |
| PRODUCT-TBD-05 | 临床业务范围与排期 | 独立领域、安全、合规评审和明确批准 | 未关闭，默认不在首期范围 |

## 5. 首批样板验收追踪

| 样板 | 覆盖需求 | 核心场景 | 必须补充的证据 |
|---|---|---|---|
| 采购申请 | META、DOC、FRM、IAM、WF、AUD、DB、PKG | 主子表、计算、校验、组织权限、审批、并发、报表 | [S4-004 样板实施](../09-execution/S4-004-purchase-request-sample.md) 与 `TestPurchaseRequestSamplePackage` 提供清单安装、公式、并发、审批和审计证据；组织权限/报表仍待补（DEF-010、DEF-019 聚合部分） |
| 设备维修工单 | DOC、WF、INT、IAM、AUD、AI、PKG | 派工、状态机、SLA、附件、任务、分类/摘要和 AI 降级 | [S4-005 样板实施](../09-execution/S4-005-repair-ticket-sample.md) 与 `TestRepairTicketSamplePackage` 提供设备引用、派工状态机、维修记录、默认 SLA 目标、权限和审计证据；SLA 倒计时/附件/通知任务/AI 仍待补（DEF-040、INT-001、DEF-022） |
| 第二行业样板 | GEN-003/004、PKG、EXT | 不改内核建模、安装、升级和必要 Go 扩展 | 行业选择、独立需求和通用性评审 |

## 6. 每次变更的更新规则

1. 新需求先分配稳定 ID，再建立设计、风险、测试和运维链接。
2. 方案变化必须更新 ADR 或设计文档，不能只改代码和矩阵。
3. 测试完成后填写真实用例 ID、报告、环境和制品版本；未执行不能标通过。
4. 缺陷、豁免和遗留风险必须关联需求及发布版本。
5. 发布时附[发布检查单](../07-templates/release-checklist.md)，运维操作附[运行手册](../07-templates/runbook-template.md)。
6. 需求废弃保留历史及替代关系，禁止把其 ID 分配给新需求。
7. 每次发布前检查矩阵中的“待实现、无证据、TBD”是否影响本次范围，并明确记录接受或阻断。

## 7. 迭代记录模板

| 需求 ID | 变更/代码版本 | 用例 ID | 测试报告及环境 | 缺陷/风险 | 发布版本 | 证据状态 |
|---|---|---|---|---|---|---|
| <REQ-ID> | <提交、MR 或制品摘要> | <TC-ID> | <链接、版本和日期> | <ID 或无> | <版本> | 无/部分/完整/过期 |
