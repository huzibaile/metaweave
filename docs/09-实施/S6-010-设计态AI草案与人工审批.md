# S6-010 设计态 AI 草案与人工审批闭环

- 状态：已实现
- 关联需求：AI-001
- 关联决策：ADR-046

## 1. 范围

后端实现“生成→差异预览→人工确认→安装发布”，不包含设计器前端。首版只支持为新命名空间生成完整包清单，避免覆盖既有包时丢失清单外状态。

## 2. 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/ai/design-drafts` | 生成草案；请求 `{namespace,prompt}` |
| GET | `/ai/design-drafts/{id}` | 查看提案、差异与状态 |
| POST | `/ai/design-drafts/{id}/decision` | 人工审批；`{approve,comment,proposalHash}` |
| POST | `/ai/design-drafts/{id}/apply` | 审批人安装发布 |

草案状态：`pending → approved|rejected → applied`。安装失败保持 `approved`，可重试。

## 3. 关键语义

- 模型能力固定为 `design.package`，Prompt 版本 `design.package.v1`，输出必须是 `ManifestKind=PackageManifest` 的 JSON；服务端重新校验 `apiVersion/kind/namespace/packageKind/version/resources`。
- 目标命名空间已存在时拒绝生成（409/400 语义由校验返回）；提案命名空间与请求不一致时拒绝。
- 创建人不能审批自己的草案；仅审批人可应用；审批与应用均校验提案 SHA-256。
- 安装调用既有 `InstallPackage`，因此继承包签名校验、schema 变更保护、审计与回滚语义。
- 审计动作：`ai.design.generate`、`ai.design.approve`、`ai.design.reject`、`ai.design.apply`。

## 4. 配置

部署方需在模型网关路由中配置能力 `design.package`（数据等级至少 `internal`）。未配置时生成返回 503 `ai_no_route`；网关不可用返回 `ai_unavailable`。

## 5. 证据

- 迁移：`migrations/000022_ai_design_drafts.sql`
- 领域：`internal/domain/ai/design.go`
- 服务：`internal/app/ai/design.go`
- 元数据适配：`internal/app/metadata/design.go`
- HTTP：`internal/adapter/httpapi/v1/design_handler.go`
- 单测：`internal/app/ai/design_test.go`、`internal/adapter/httpapi/v1/design_handler_test.go`
- 集成：`internal/adapter/postgres/integration/design_integration_test.go`

## 6. 未覆盖与后续

- 设计器 UI、草案版本历史与多人协作。
- 存量包的 AI 增量设计（需要差异合并与字段权限保留策略）。
- 资源级授权内建（当前依赖部署层网关）。
