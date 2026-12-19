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
- S9 项目文档多版本管理（DMS-001～DMS-006）；Web 工作台（REQ-WEB-001 WEB-001～WEB-006：Vue 3 + TS + Element Plus、本地账号口令登录与会话吊销（S9-003）、预签发令牌入口、元数据驱动列表/表单、DMS 界面、任务箱、双端公式 golden）；DMS 全文检索（S9-006：当前版本正文索引、权限内检索与重建）；AI 异步任务与离线评测看板（S9-007：持久化队列/租约重试、评测趋势与版本对比、`/ai-ops` 运维看板）；设计工作台（S9-004：可视化元数据/流程设计器、草稿持久化、在线状态与多人协作编辑、revision 乐观锁与冲突解决、自动保存、草稿 JSON 导入导出、发布复用既有端点）

详见 [S0-001](docs/09-实施/S0-001-工程骨架任务.md)、[S1-001](docs/09-实施/S1-001-元数据与权限内核.md)、[S2-001](docs/09-实施/S2-001-业务CRUD与公式引擎.md)、[S3-001](docs/09-实施/S3-001-受控业务动作与事务性Outbox.md)、[S4-001](docs/09-实施/S4-001-包清单与安装机制.md)、[S5-001](docs/09-实施/S5-001-可观测性基线.md)、[S6-001](docs/09-实施/S6-001-模型网关与受控AI动作.md)、[S6-011](docs/09-实施/S6-011-AI知识检索RAG.md)、[S6-012](docs/09-实施/S6-012-AI工具执行.md)、[S7-001](docs/09-实施/S7-001-字段级读写权限与脱敏.md)、[S8-001](docs/09-实施/S8-001-高风险切片独立评审与整改.md)、[S8-002](docs/09-实施/S8-002-组织模型与行级数据范围.md)、[S8-003](docs/09-实施/S8-003-实施人员二次开发验证包.md)。多租户、真实 IdP、包仓库、Office 在线预览与在线编辑、通用定时编排仍未实现；本文档不代表已通过任何认证或生产就绪。

## 1. 阅读顺序

1. [产品愿景与范围](docs/01-产品/产品愿景与范围.md)
2. [需求规格说明书](docs/01-产品/需求规格说明书.md)
3. [总体架构设计](docs/02-架构/总体架构设计.md)
4. [架构决策记录](docs/02-架构/架构决策记录.md)
5. [路线图与阶段验收](docs/01-产品/路线图与验收.md)

## 2. 文档导航

### 使用手册

- [手册总览](docs/10-手册/README.md)：面向操作者的阅读路径
- [快速上手](docs/10-手册/快速上手.md)：本机/测试环境启动，安装样板包并跑通审批
- [控制台操作手册](docs/10-手册/控制台操作手册.md)：`/console` 逐按钮说明、操作顺序与错误速查

### 治理与产品

- [文档、需求与决策治理](docs/00-治理/文档需求与决策治理.md)
- [暂缓工作登记册](docs/00-治理/暂缓工作登记册.md)：统一管理技术债、已知限制及其状态；新增、完成和变更均须同步登记
- [产品愿景与范围](docs/01-产品/产品愿景与范围.md)
- [需求规格说明书](docs/01-产品/需求规格说明书.md)
- [术语表](docs/01-产品/术语表.md)
- [路线图与阶段验收](docs/01-产品/路线图与验收.md)

### 架构设计

- [总体架构设计](docs/02-架构/总体架构设计.md)
- [架构决策记录](docs/02-架构/架构决策记录.md)
- [公式与业务动作语言规范](docs/02-架构/公式与业务动作语言规范.md)
- [应用包与行业扩展规范](docs/02-架构/应用包与行业扩展规范.md)
- [数据与 PostgreSQL 设计](docs/02-架构/数据与PostgreSQL设计.md)
- [AI 能力架构](docs/02-架构/AI能力架构.md)
- [AI 向量化与国产化部署](docs/05-运维/AI向量化与国产化部署.md)
- [信创与部署兼容规范](docs/02-架构/信创与部署兼容规范.md)

### 工程、质量与运维

- [开发规范](docs/03-工程/开发规范.md)
- [API 与领域事件规范](docs/03-工程/API与领域事件规范.md)
- [测试策略与质量规范](docs/04-质量/测试策略与质量规范.md)
- [部署、发布与运维规范](docs/05-运维/部署发布与运维规范.md)
- [可观测性、备份与灾难恢复](docs/05-运维/可观测性备份与灾难恢复.md)
- [事件响应与复盘](docs/05-运维/事件响应与复盘.md)
- [安全与合规基线](docs/06-安全/安全与合规基线.md)

### 模板与追踪

- [ADR 模板](docs/07-模板/ADR模板.md)
- [需求条目模板](docs/07-模板/需求条目模板.md)
- [测试计划模板](docs/07-模板/测试计划模板.md)
- [威胁建模记录模板](docs/07-模板/威胁建模记录模板.md)
- [发布检查单](docs/07-模板/发布检查单.md)
- [运维 Runbook 模板](docs/07-模板/运维Runbook模板.md)
- [需求追踪矩阵](docs/08-追踪/需求追踪矩阵.md)

### 工程实施

- [S0-001 工程骨架任务](docs/09-实施/S0-001-工程骨架任务.md)
- [S0-002 GitHub 远端与 CI](docs/09-实施/S0-002-GitHub远端与CI.md)
- [S1-001 元数据与权限内核](docs/09-实施/S1-001-元数据与权限内核.md)
- [S1-002 元数据仓储扫描去重](docs/09-实施/S1-002-元数据仓储扫描去重.md)
- [S1-003 发布校验范围清单](docs/09-实施/S1-003-发布校验范围清单.md)
- [S2-001 业务数据 CRUD 与公式引擎](docs/09-实施/S2-001-业务CRUD与公式引擎.md)
- [S3-001 受控业务动作与事务性 Outbox](docs/09-实施/S3-001-受控业务动作与事务性Outbox.md)
- [S3-002 工作流与状态机](docs/09-实施/S3-002-工作流与状态机.md)
- [S3-003 文档生命周期与批量](docs/09-实施/S3-003-文档生命周期与批量.md)
- [S3-004 文档列表、查询、排序与分页](docs/09-实施/S3-004-文档列表查询排序与分页.md)
- [S3-005 软删除恢复与回收站处置](docs/09-实施/S3-005-软删除恢复与回收站处置.md)
- [S3-006 文档受控聚合](docs/09-实施/S3-006-文档受控聚合.md)
- [S3-007 字段默认值契约](docs/09-实施/S3-007-字段默认值契约.md)
- [S3-008 文档删除/恢复联动流程实例](docs/09-实施/S3-008-文档删除恢复联动流程实例.md)
- [S4-001 包清单与安装机制](docs/09-实施/S4-001-包清单与安装机制.md)
- [S4-002 主子文档、引用完整性与聚合公式](docs/09-实施/S4-002-主子文档引用完整性与聚合公式.md)
- [S4-003 包内权限与工作流种子分发](docs/09-实施/S4-003-包内权限与工作流种子分发.md)
- [S4-004 采购申请样板包](docs/09-实施/S4-004-采购申请样板包.md)
- [S4-005 设备维修工单样板包](docs/09-实施/S4-005-设备维修工单样板包.md)
- [S4-006 JSONB 字段唯一与索引约束](docs/09-实施/S4-006-JSONB字段唯一与索引约束.md)
- [S4-007 公式日期时间函数](docs/09-实施/S4-007-公式日期时间函数.md)
- [S4-008 公式字符串与数值函数](docs/09-实施/S4-008-公式字符串与数值函数.md)
- [S4-009 包清单签名验证](docs/09-实施/S4-009-包清单签名验证.md)
- [S4-011 包目录制品（ZIP）安装与资产读取](docs/09-实施/S4-011-包目录制品ZIP安装与资产读取.md)
- [S4-010 发布制品 SBOM 生成](docs/09-实施/S4-010-发布制品SBOM生成.md)
- [S5-001 可观测性基线](docs/09-实施/S5-001-可观测性基线.md)
- [S5-002 备份与恢复演练](docs/09-实施/S5-002-备份与恢复演练.md)
- [S5-003 优雅停机与备份调度](docs/09-实施/S5-003-优雅停机与备份调度.md)
- [S5-004 不可变离线制品](docs/09-实施/S5-004-不可变离线制品.md)
- [S5-005 依赖故障演练](docs/09-实施/S5-005-依赖故障演练.md)
- [S5-006 升级与回退演练](docs/09-实施/S5-006-升级与回退演练.md)
- [S5-007 告警基线与运行手册](docs/09-实施/S5-007-告警基线与运行手册.md)
- [S5-008 Prometheus + Grafana 监控仪表盘](docs/09-实施/S5-008-Prometheus与Grafana监控仪表盘.md)
- [S5-009 OpenTelemetry 链路追踪](docs/09-实施/S5-009-OpenTelemetry链路追踪.md)
- [S5-010 Alertmanager 告警外发](docs/09-实施/S5-010-Alertmanager告警外发.md)
- [S6-001 模型网关与受控 AI 动作](docs/09-实施/S6-001-模型网关与受控AI动作.md)
- [S6-002 Outbox 多实例租约与消费者幂等](docs/09-实施/S6-002-Outbox多实例租约与消费者幂等.md)
- [S6-003 统一审计失败语义](docs/09-实施/S6-003-统一审计失败语义.md)
- [S6-004 HTTP 主体认证](docs/09-实施/S6-004-HTTP主体认证.md)
- [S6-005 Outbox 死信隔离与重放](docs/09-实施/S6-005-Outbox死信隔离与重放.md)
- [S6-006 审计、执行记录与 Outbox 保留期清理](docs/09-实施/S6-006-审计执行记录与Outbox保留期清理.md)
- [S6-008 OIDC/JWKS 认证](docs/09-实施/S6-008-OIDC与JWKS认证.md)
- [S6-009 AI 动作离线评测](docs/09-实施/S6-009-AI动作离线评测.md)
- [S6-010 设计态 AI 草案与人工审批](docs/09-实施/S6-010-设计态AI草案与人工审批.md)
- [S6-011 AI 知识检索（RAG）](docs/09-实施/S6-011-AI知识检索RAG.md)
- [S6-012 AI 工具执行与运营告警闭环](docs/09-实施/S6-012-AI工具执行.md)
- [S7-001 字段级读写权限与脱敏](docs/09-实施/S7-001-字段级读写权限与脱敏.md)
- [S7-002 元数据发布快照 DTO 化](docs/09-实施/S7-002-元数据发布快照DTO化.md)
- [S7-003 包结构弃用与删除](docs/09-实施/S7-003-包结构弃用与删除.md)
- [S8-002 组织模型与行级数据范围](docs/09-实施/S8-002-组织模型与行级数据范围.md)
- [S8-003 实施人员二次开发验证包](docs/09-实施/S8-003-实施人员二次开发验证包.md)
- [S9-001 项目文档多版本管理](docs/09-实施/S9-001-项目文档多版本管理.md)
- [S9-002 Web 前端与元数据驱动 UI](docs/09-实施/S9-002-Web前端与元数据驱动UI.md)
- [S9-003 本地账号与登录会话](docs/09-实施/S9-003-本地账号与登录会话.md)
- [S9-004 设计工作台](docs/09-实施/S9-004-设计工作台.md)
- [S9-005 真实用户验收走查记录](docs/09-实施/S9-005-真实用户验收走查记录.md)
- [S9-006 DMS 全文检索](docs/09-实施/S9-006-DMS全文检索.md)
- [S9-007 AI 异步任务与离线评测看板](docs/09-实施/S9-007-AI异步任务与离线评测看板.md)
- [ADR-053 前端技术栈](docs/02-架构/决策记录/ADR-053-前端技术栈.md)
- [ADR-054 UI Schema 契约扩展与列表布局](docs/02-架构/决策记录/ADR-054-UI-Schema契约扩展与列表布局.md)
- [ADR-059 DMS 文档全文检索](docs/02-架构/决策记录/ADR-059-DMS文档全文检索.md)
- [ADR-060 AI 异步任务与离线评测看板](docs/02-架构/决策记录/ADR-060-AI异步任务与离线评测看板.md)
- [ADR-061 设计草稿导入导出](docs/02-架构/决策记录/ADR-061-设计草稿导入导出.md)
- [测试环境部署拓扑](docs/09-实施/测试环境部署拓扑.md)
- [ADR-018 S0 工程基线](docs/02-架构/决策记录/ADR-018-S0工程基线.md)
- [ADR-019 S1 元数据与权限内核](docs/02-架构/决策记录/ADR-019-S1元数据与权限内核.md)
- [ADR-020 S2 CRUD 与公式引擎](docs/02-架构/决策记录/ADR-020-S2业务CRUD与公式引擎.md)
- [ADR-021 S3 受控动作与 Outbox](docs/02-架构/决策记录/ADR-021-S3受控动作与Outbox.md)
- [ADR-022 S3 工作流与状态机](docs/02-架构/决策记录/ADR-022-S3工作流与状态机.md)
- [ADR-023 S3 文档生命周期与批量](docs/02-架构/决策记录/ADR-023-S3文档生命周期与批量.md)
- [ADR-024 S4 包清单与安装机制](docs/02-架构/决策记录/ADR-024-S4包清单与安装机制.md)
- [ADR-025 S4 主子文档与引用完整性](docs/02-架构/决策记录/ADR-025-S4主子文档与引用完整性.md)
- [ADR-026 S4 包内权限与工作流种子](docs/02-架构/决策记录/ADR-026-S4包内权限与工作流种子.md)
- [ADR-027 父表聚合重算](docs/02-架构/决策记录/ADR-027-父表聚合重算.md)
- [ADR-028 可观测性基线](docs/02-架构/决策记录/ADR-028-可观测性基线.md)
- [ADR-029 模型网关与受控 AI 动作](docs/02-架构/决策记录/ADR-029-模型网关与受控AI动作.md)
- [ADR-030 Outbox 多实例租约](docs/02-架构/决策记录/ADR-030-Outbox多实例租约.md)
- [ADR-031 审计失败语义](docs/02-架构/决策记录/ADR-031-审计失败语义.md)
- [ADR-032 HTTP 主体认证](docs/02-架构/决策记录/ADR-032-HTTP主体认证.md)
- [ADR-033 Outbox 死信隔离与重放](docs/02-架构/决策记录/ADR-033-Outbox死信隔离.md)
- [ADR-034 文档受控聚合](docs/02-架构/决策记录/ADR-034-文档受控聚合.md)
- [ADR-035 数据保留期与清理](docs/02-架构/决策记录/ADR-035-数据保留期与清理.md)
- [ADR-036 JSONB 唯一与索引约束](docs/02-架构/决策记录/ADR-036-JSONB唯一与索引约束.md)
- [ADR-037 流程实例处置](docs/02-架构/决策记录/ADR-037-流程实例处置.md)
- [ADR-038 Outbox Webhook 投递](docs/02-架构/决策记录/ADR-038-OutboxWebhook投递.md)
- [ADR-039 公式日期时间](docs/02-架构/决策记录/ADR-039-公式日期时间.md)
- [ADR-040 字段级读写权限与脱敏](docs/02-架构/决策记录/ADR-040-字段级读写权限与脱敏.md)
- [ADR-041 元数据发布快照 DTO 化](docs/02-架构/决策记录/ADR-041-元数据发布快照DTO化.md)
- [ADR-042 包结构弃用与删除](docs/02-架构/决策记录/ADR-042-包结构弃用与删除.md)
- [ADR-043 包清单签名](docs/02-架构/决策记录/ADR-043-包清单签名.md)
- [ADR-045 包目录制品](docs/02-架构/决策记录/ADR-045-包目录制品.md)
- [ADR-046 设计态 AI 草案与四眼审批](docs/02-架构/决策记录/ADR-046-设计态AI草案与四眼审批.md)
- [ADR-047 组织树与行级数据范围](docs/02-架构/决策记录/ADR-047-组织树与行级数据范围.md)
- [ADR-048 AI 知识检索与国产化向量存储](docs/02-架构/决策记录/ADR-048-AI知识检索与国产化向量存储.md)
- [ADR-049 AI 工具执行白名单与降级边界](docs/02-架构/决策记录/ADR-049-AI工具执行.md)

## 3. 快速开始（后端 + Web 工作台）

前置：Go 1.27+、可访问的 PostgreSQL 17、`make`；构建或开发前端还需 Node 24 + npm。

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
make check                    # fmt + vet + test + race + build + web-check（type-check/lint/Vitest/build+embed）
METAWEAVE_TEST_DATABASE_URL=postgresql://metaweave:metaweave@localhost:5432/metaweave make test-integration

# 7. Web 工作台（默认 /app/，Go embed 内嵌；独立 /console、/dms 演示页保留）
npm --prefix web ci
make web-dev                  # Vite 开发服务器（/api 代理到 :8080；打开 /app/）
make web-build                # 生产构建并同步进 internal/adapter/httpapi/webui/dist
./bin/metaweave token issue --subject <主体UUID> --ttl 12h   # 需 METAWEAVE_AUTH_MODE=jwt 与 ≥32 字符 JWT 密钥；输出令牌并写审计
./bin/metaweave account create --username zhangsan       # 本地账号（口令从 stdin 读入，不回显）；set-password / disable / enable / unlock / revoke-sessions 同 --username
# 浏览器工作台登录页支持「用户名 + 口令」或预签发访问令牌两种入口（/auth/login、/auth/logout，见 docs/09-实施/S9-003）
# 浏览器打开 http://127.0.0.1:8080/app/，粘贴令牌登录；令牌只保存在页面内存
make web-e2e                  # Playwright（vite preview + 浏览器内 mock API，不依赖后端/数据库）
make web-e2e-real             # 真实 Go 服务 + PostgreSQL + JWT + DMS 强制权限（会重建专用测试库 schema，见 web/e2e-real/README.md）
```

Web 使用说明、职责边界与已知限制见 [S9-002](docs/09-实施/S9-002-Web前端与元数据驱动UI.md) 与 [web/e2e/README.md](web/e2e/README.md)。

远程测试环境的容器化部署与限制见[测试环境部署拓扑](docs/09-实施/测试环境部署拓扑.md)；服务、数据库、迁移和冒烟的实际验证记录见 [S0-001](docs/09-实施/S0-001-工程骨架任务.md)。

## 4. 基线状态说明

- **已确认**：用户在讨论中明确提出的目标或约束。
- **方案基线**：为实现目标提出的设计建议，需经项目负责人评审后才转为正式约束。
- **待决策**：尚无足够信息，不能擅自确定的产品、技术或服务目标。

因此，“原生 PostgreSQL”“Go 后端”“通用行业平台”“公式编辑器”“AI”“信创”属于已确认方向；“具体数据库版本”“模型供应商”“RPO/RTO”“兼容产品清单”等仍需决策（前端框架已于 2026-12-14 决策为 Vue 3 + TypeScript + Element Plus，见 [ADR-053](docs/02-架构/决策记录/ADR-053-前端技术栈.md)）。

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
