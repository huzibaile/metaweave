# MetaWeave（元织）

[![CI](https://github.com/huzibaile/metaweave/actions/workflows/ci.yml/badge.svg)](https://github.com/huzibaile/metaweave/actions/workflows/ci.yml)

> 通用低代码应用平台　文档基线：v0.1.0　状态：草案　更新日期：2026-12-13

本项目拟使用 Go 构建一个**行业无关、元数据驱动、AI 原生、支持信创部署、原生使用 PostgreSQL** 的低代码应用平台。平台借鉴 Frappe 的设计思想，但不以完整复刻 Frappe 为目标；医院管理软件是重要的行业应用方向，而不是平台内核的唯一用途。

当前仓库已实现：

- S0 最小后端骨架（配置、`/healthz`、`/readyz`、显式迁移）
- S1 元数据/权限内核（包、资源、字段、版本发布、RBAC、审计、UI Schema API）
- S2 业务数据 CRUD 与公式引擎（发布自动建表、JSONB 业务记录、字段公式计算、公式调试 API）
- S3 受控业务动作与事务性 Outbox、工作流状态机、文档生命周期与批量操作
- S4 应用包安装/升级/停用/恢复、主子文档与引用完整性、聚合公式、包内角色/授权/工作流种子
- S5 可观测性基线、备份与恢复演练、每日备份调度、优雅停机、依赖故障演练、离线制品与升级回退演练
- S6 AI 网关与知识检索、签名 Webhook 投递、Outbox 多实例租约/死信、审计失败语义、HTTP 认证、保留期清理
- S7 字段级读写权限与脱敏、元数据快照 DTO、包结构弃用/删除、包停用/启用审计
- S8 已交付高风险切片独立评审与整改（S8-001）、组织模型与行级数据范围（S8-002）、实施人员二次开发验证包（S8-003）

详见 [S0-001](docs/09-execution/S0-001-engineering-skeleton.md)、[S1-001](docs/09-execution/S1-001-metadata-and-permission-kernel.md)、[S2-001](docs/09-execution/S2-001-crud-and-formula-engine.md)、[S3-001](docs/09-execution/S3-001-controlled-actions-and-outbox.md)、[S4-001](docs/09-execution/S4-001-package-manifest-and-installation.md)、[S5-001](docs/09-execution/S5-001-observability-baseline.md)、[S6-001](docs/09-execution/S6-001-ai-gateway.md)、[S6-011](docs/09-execution/S6-011-ai-knowledge-retrieval.md)、[S6-012](docs/09-execution/S6-012-ai-tool-execution.md)、[S7-001](docs/09-execution/S7-001-field-level-permissions.md)、[S8-001](docs/09-execution/S8-001-independent-review-and-remediation.md)、[S8-002](docs/09-execution/S8-002-organization-and-data-scope.md)、[S8-003](docs/09-execution/S8-003-implementation-secondary-development-kit.md)。设计器、多租户、真实 IdP、包仓库、AI 异步慢任务仍未实现；本文档不代表已通过任何认证或生产就绪。

## 1. 阅读顺序

1. [产品愿景与范围](docs/01-product/product-vision-and-scope.md)
2. [需求规格说明书](docs/01-product/requirements-specification.md)
3. [总体架构设计](docs/02-architecture/overall-architecture.md)
4. [架构决策记录](docs/02-architecture/architecture-decisions.md)
5. [路线图与阶段验收](docs/01-product/roadmap-and-acceptance.md)

## 2. 文档导航

### 使用手册

- [手册总览](docs/10-manual/README.md)：面向操作者的阅读路径
- [快速上手](docs/10-manual/quick-start.md)：本机/测试环境启动，安装样板包并跑通审批
- [控制台操作手册](docs/10-manual/console.md)：`/console` 逐按钮说明、操作顺序与错误速查

### 治理与产品

- [文档、需求与决策治理](docs/00-governance/documentation-and-decision-guide.md)
- [暂缓工作登记册](docs/00-governance/deferred-work-register.md)：统一管理技术债、已知限制及其状态；新增、完成和变更均须同步登记
- [产品愿景与范围](docs/01-product/product-vision-and-scope.md)
- [需求规格说明书](docs/01-product/requirements-specification.md)
- [术语表](docs/01-product/glossary.md)
- [路线图与阶段验收](docs/01-product/roadmap-and-acceptance.md)

### 架构设计

- [总体架构设计](docs/02-architecture/overall-architecture.md)
- [架构决策记录](docs/02-architecture/architecture-decisions.md)
- [公式与业务动作语言规范](docs/02-architecture/formula-and-action-language.md)
- [应用包与行业扩展规范](docs/02-architecture/application-package-and-industry-extension.md)
- [数据与 PostgreSQL 设计](docs/02-architecture/data-and-postgresql-design.md)
- [AI 能力架构](docs/02-architecture/ai-architecture.md)
- [AI 向量化与国产化部署](docs/05-operations/ai-embedding-and-domestic-deployment.md)
- [信创与部署兼容规范](docs/02-architecture/xinchuang-compatibility.md)

### 工程、质量与运维

- [开发规范](docs/03-engineering/development-standards.md)
- [API 与领域事件规范](docs/03-engineering/api-and-event-standards.md)
- [测试策略与质量规范](docs/04-quality/test-strategy-and-standards.md)
- [部署、发布与运维规范](docs/05-operations/deployment-release-and-operations.md)
- [可观测性、备份与灾难恢复](docs/05-operations/observability-backup-and-dr.md)
- [事件响应与复盘](docs/05-operations/incident-management.md)
- [安全与合规基线](docs/06-security/security-and-compliance-baseline.md)

### 模板与追踪

- [ADR 模板](docs/07-templates/adr-template.md)
- [需求条目模板](docs/07-templates/requirement-template.md)
- [测试计划模板](docs/07-templates/test-plan-template.md)
- [威胁建模记录模板](docs/07-templates/threat-model-template.md)
- [发布检查单](docs/07-templates/release-checklist.md)
- [运维 Runbook 模板](docs/07-templates/runbook-template.md)
- [需求追踪矩阵](docs/08-traceability/requirements-traceability-matrix.md)

### 工程实施

- [S0-001 工程骨架任务](docs/09-execution/S0-001-engineering-skeleton.md)
- [S0-002 GitHub 远端与 CI](docs/09-execution/S0-002-github-remote-and-ci.md)
- [S1-001 元数据与权限内核](docs/09-execution/S1-001-metadata-and-permission-kernel.md)
- [S1-002 元数据仓储扫描去重](docs/09-execution/S1-002-metadata-scan-deduplication.md)
- [S1-003 发布校验范围清单](docs/09-execution/S1-003-publish-validation-scope.md)
- [S2-001 业务数据 CRUD 与公式引擎](docs/09-execution/S2-001-crud-and-formula-engine.md)
- [S3-001 受控业务动作与事务性 Outbox](docs/09-execution/S3-001-controlled-actions-and-outbox.md)
- [S3-002 工作流与状态机](docs/09-execution/S3-002-workflow-and-state-machine.md)
- [S3-003 文档生命周期与批量](docs/09-execution/S3-003-document-lifecycle-and-batch.md)
- [S3-004 文档列表、查询、排序与分页](docs/09-execution/S3-004-document-list-query.md)
- [S3-005 软删除恢复与回收站处置](docs/09-execution/S3-005-document-restore.md)
- [S3-006 文档受控聚合](docs/09-execution/S3-006-document-aggregation.md)
- [S3-007 字段默认值契约](docs/09-execution/S3-007-field-defaults.md)
- [S3-008 文档删除/恢复联动流程实例](docs/09-execution/S3-008-workflow-instance-disposal.md)
- [S4-001 包清单与安装机制](docs/09-execution/S4-001-package-manifest-and-installation.md)
- [S4-002 主子文档、引用完整性与聚合公式](docs/09-execution/S4-002-master-detail-and-reference-integrity.md)
- [S4-003 包内权限与工作流种子分发](docs/09-execution/S4-003-package-seeds.md)
- [S4-004 采购申请样板包](docs/09-execution/S4-004-purchase-request-sample.md)
- [S4-005 设备维修工单样板包](docs/09-execution/S4-005-repair-ticket-sample.md)
- [S4-006 JSONB 字段唯一与索引约束](docs/09-execution/S4-006-jsonb-unique-indexes.md)
- [S4-007 公式日期时间函数](docs/09-execution/S4-007-formula-datetime.md)
- [S4-008 公式字符串与数值函数](docs/09-execution/S4-008-formula-string-and-math-functions.md)
- [S4-009 包清单签名验证](docs/09-execution/S4-009-package-manifest-signature.md)
- [S4-011 包目录制品（ZIP）安装与资产读取](docs/09-execution/S4-011-package-directory-artifacts.md)
- [S4-010 发布制品 SBOM 生成](docs/09-execution/S4-010-release-sbom.md)
- [S5-001 可观测性基线](docs/09-execution/S5-001-observability-baseline.md)
- [S5-002 备份与恢复演练](docs/09-execution/S5-002-backup-restore-drill.md)
- [S5-003 优雅停机与备份调度](docs/09-execution/S5-003-graceful-stop-and-backup-schedule.md)
- [S5-004 不可变离线制品](docs/09-execution/S5-004-immutable-offline-artifact.md)
- [S5-005 依赖故障演练](docs/09-execution/S5-005-dependency-failure-drill.md)
- [S5-006 升级与回退演练](docs/09-execution/S5-006-upgrade-rollback-drill.md)
- [S5-007 告警基线与运行手册](docs/09-execution/S5-007-alerting-and-runbook.md)
- [S5-008 Prometheus + Grafana 监控仪表盘](docs/09-execution/S5-008-monitoring-dashboards.md)
- [S5-009 OpenTelemetry 链路追踪](docs/09-execution/S5-009-tracing.md)
- [S5-010 Alertmanager 告警外发](docs/09-execution/S5-010-alertmanager.md)
- [S6-001 模型网关与受控 AI 动作](docs/09-execution/S6-001-ai-gateway.md)
- [S6-002 Outbox 多实例租约与消费者幂等](docs/09-execution/S6-002-outbox-multi-instance-lease.md)
- [S6-003 统一审计失败语义](docs/09-execution/S6-003-audit-failure-semantics.md)
- [S6-004 HTTP 主体认证](docs/09-execution/S6-004-http-authentication.md)
- [S6-005 Outbox 死信隔离与重放](docs/09-execution/S6-005-outbox-dead-letter.md)
- [S6-006 审计、执行记录与 Outbox 保留期清理](docs/09-execution/S6-006-data-retention.md)
- [S6-008 OIDC/JWKS 认证](docs/09-execution/S6-008-oidc-jwks-authentication.md)
- [S6-009 AI 动作离线评测](docs/09-execution/S6-009-ai-offline-eval.md)
- [S6-010 设计态 AI 草案与人工审批](docs/09-execution/S6-010-ai-design-draft-approval.md)
- [S6-011 AI 知识检索（RAG）](docs/09-execution/S6-011-ai-knowledge-retrieval.md)
- [S6-012 AI 工具执行与运营告警闭环](docs/09-execution/S6-012-ai-tool-execution.md)
- [S7-001 字段级读写权限与脱敏](docs/09-execution/S7-001-field-level-permissions.md)
- [S7-002 元数据发布快照 DTO 化](docs/09-execution/S7-002-metadata-snapshot-dto.md)
- [S7-003 包结构弃用与删除](docs/09-execution/S7-003-package-structure-deprecation-and-removal.md)
- [S8-002 组织模型与行级数据范围](docs/09-execution/S8-002-organization-and-data-scope.md)
- [S8-003 实施人员二次开发验证包](docs/09-execution/S8-003-implementation-secondary-development-kit.md)
- [测试环境部署拓扑](docs/09-execution/test-environment-topology.md)
- [ADR-018 S0 工程基线](docs/02-architecture/adr/ADR-018-s0-engineering-baseline.md)
- [ADR-019 S1 元数据与权限内核](docs/02-architecture/adr/ADR-019-s1-metadata-permission-kernel.md)
- [ADR-020 S2 CRUD 与公式引擎](docs/02-architecture/adr/ADR-020-s2-crud-and-formula-engine.md)
- [ADR-021 S3 受控动作与 Outbox](docs/02-architecture/adr/ADR-021-s3-controlled-actions-and-outbox.md)
- [ADR-022 S3 工作流与状态机](docs/02-architecture/adr/ADR-022-s3-workflow-and-state-machine.md)
- [ADR-023 S3 文档生命周期与批量](docs/02-architecture/adr/ADR-023-s3-document-lifecycle-and-batch.md)
- [ADR-024 S4 包清单与安装机制](docs/02-architecture/adr/ADR-024-s4-package-manifest-and-installation.md)
- [ADR-025 S4 主子文档与引用完整性](docs/02-architecture/adr/ADR-025-s4-master-detail-and-reference-integrity.md)
- [ADR-026 S4 包内权限与工作流种子](docs/02-architecture/adr/ADR-026-s4-package-seeds.md)
- [ADR-027 父表聚合重算](docs/02-architecture/adr/ADR-027-parent-aggregate-refresh.md)
- [ADR-028 可观测性基线](docs/02-architecture/adr/ADR-028-observability-baseline.md)
- [ADR-029 模型网关与受控 AI 动作](docs/02-architecture/adr/ADR-029-ai-gateway-and-controlled-actions.md)
- [ADR-030 Outbox 多实例租约](docs/02-architecture/adr/ADR-030-outbox-multi-instance-lease.md)
- [ADR-031 审计失败语义](docs/02-architecture/adr/ADR-031-audit-failure-semantics.md)
- [ADR-032 HTTP 主体认证](docs/02-architecture/adr/ADR-032-http-principal-authentication.md)
- [ADR-033 Outbox 死信隔离与重放](docs/02-architecture/adr/ADR-033-outbox-dead-letter.md)
- [ADR-034 文档受控聚合](docs/02-architecture/adr/ADR-034-controlled-document-aggregation.md)
- [ADR-035 数据保留期与清理](docs/02-architecture/adr/ADR-035-data-retention-and-purge.md)
- [ADR-036 JSONB 唯一与索引约束](docs/02-architecture/adr/ADR-036-jsonb-unique-and-index-constraints.md)
- [ADR-037 流程实例处置](docs/02-architecture/adr/ADR-037-workflow-instance-disposal.md)
- [ADR-038 Outbox Webhook 投递](docs/02-architecture/adr/ADR-038-outbox-webhook-delivery.md)
- [ADR-039 公式日期时间](docs/02-architecture/adr/ADR-039-formula-datetime.md)
- [ADR-040 字段级读写权限与脱敏](docs/02-architecture/adr/ADR-040-field-level-permissions.md)
- [ADR-041 元数据发布快照 DTO 化](docs/02-architecture/adr/ADR-041-metadata-snapshot-dto.md)
- [ADR-042 包结构弃用与删除](docs/02-architecture/adr/ADR-042-package-contract-deprecation-and-removal.md)
- [ADR-043 包清单签名](docs/02-architecture/adr/ADR-043-package-manifest-signature.md)
- [ADR-045 包目录制品](docs/02-architecture/adr/ADR-045-package-directory-artifacts.md)
- [ADR-046 设计态 AI 草案与四眼审批](docs/02-architecture/adr/ADR-046-ai-design-draft-approval.md)
- [ADR-047 组织树与行级数据范围](docs/02-architecture/adr/ADR-047-organization-and-row-data-scope.md)
- [ADR-048 AI 知识检索与国产化向量存储](docs/02-architecture/adr/ADR-048-ai-knowledge-retrieval.md)
- [ADR-049 AI 工具执行白名单与降级边界](docs/02-architecture/adr/ADR-049-ai-tool-execution.md)

## 3. 快速开始（当前仅后端骨架）

前置：Go 1.27+、可访问的 PostgreSQL 17、`make`。

```bash
# 1. 启动本地 PostgreSQL（可选）
docker compose up -d postgres

# 2. 配置并启动服务
cp .env.example .env          # 修改连接串；.env 不入库
set -a && . ./.env && set +a
make migrate                  # 显式迁移，服务启动不会自动迁移
make serve                    # 监听 $METAWEAVE_HTTP_ADDR，默认 :8080

# 3. 检查
curl 127.0.0.1:8080/healthz   # 存活：不依赖数据库
curl 127.0.0.1:8080/readyz    # 就绪：带超时的数据库 Ping

# 4. 快速体验 S2（需先发布元数据）
# 注册包/资源/字段 -> POST /api/v1/packages, /resources, /fields
# 发布 -> POST /api/v1/packages/{id}/publish
# CRUD -> POST /api/v1/data/{namespace}/{resource}
#      -> GET    /api/v1/data/{namespace}/{resource}/{id}
# 公式 -> POST /api/v1/formula/eval {"expression":"1 + 2 * 3","context":{}}

# 5. 快速体验 S3（受控动作，需先授权）
# 注册动作 -> POST /api/v1/actions {"name":"article.create","kind":"document.create","resourceId":"...","permission":"create"}
# 执行动作 -> POST /api/v1/actions/article.create/execute
#             Header: Idempotency-Key: <key>, X-Actor-ID: <principal>
#             Body:   {"input":{"data":{"title":"Hello"}}}
# 查看事件 -> GET  /api/v1/outbox

# 6. 质量门禁
make check                    # fmt + vet + test + race + build
METAWEAVE_TEST_DATABASE_URL=postgresql://metaweave:metaweave@localhost:5432/metaweave make test-integration
```

远程测试环境的容器化部署与限制见[测试环境部署拓扑](docs/09-execution/test-environment-topology.md)；服务、数据库、迁移和冒烟的实际验证记录见 [S0-001](docs/09-execution/S0-001-engineering-skeleton.md)。

## 4. 基线状态说明

- **已确认**：用户在讨论中明确提出的目标或约束。
- **方案基线**：为实现目标提出的设计建议，需经项目负责人评审后才转为正式约束。
- **待决策**：尚无足够信息，不能擅自确定的产品、技术或服务目标。

因此，“原生 PostgreSQL”“Go 后端”“通用行业平台”“公式编辑器”“AI”“信创”属于已确认方向；“具体数据库版本”“前端框架”“模型供应商”“RPO/RTO”“兼容产品清单”等仍需决策。

## 5. 贡献流程

单人开发也走同一条门禁，避免“直接改 main”：

```bash
git switch -c feat/<任务号>-<简述>     # 分支名带任务号，如 feat/S0-003-metadata-model
# 小步实现，每步可编译、可测试
make check                            # 提交前必须通过
git add -A && git commit              # 提交信息写清范围与验证结果
git push -u origin HEAD               # 推送后 CI 自动运行
gh pr create --fill                   # 建 PR，等待质量与集成两个作业变绿
gh pr merge --merge --delete-branch   # CI 通过后再合并
```

- CI 定义在 `.github/workflows/ci.yml`，包含格式、vet、单元测试、`-race`、本机与 Linux 构建，以及真实 PostgreSQL 17 集成测试。
- 跳过测试、删除失败的检查、用 `--no-verify` 绕过钩子，都不算通过。
- 高风险变更（权限、资金、数据库迁移、公式执行、AI 写入）即使 CI 全绿，也仍需人工复核后才能进入生产。

## 6. 当前核心设计原则

1. 强类型平台内核，动态业务外层。
2. 设计态与运行态分离，生产变更必须版本化发布。
3. 纯表达式无副作用；写数据只能通过受控业务动作。
4. 前端校验改善体验，服务端始终拥有最终裁决权。
5. 所有入口统一授权，包括 API、导出、报表、公式和 AI。
6. 平台内核不得依赖任何行业包。
7. AI 可独立降级或关闭，不得成为核心交易可用性的单点依赖。
8. PostgreSQL 是主数据库；信创适配以真实环境测试矩阵为准。
9. 元数据、数据库、应用包和公式必须能够版本化、迁移和审计。
10. 以可运行的垂直业务样板驱动平台演进，而不是先堆叠设计器数量。
