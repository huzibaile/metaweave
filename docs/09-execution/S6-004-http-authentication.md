# S6-004：HTTP 主体认证与开发回退

> 类型：安全实施　版本：v0.1.0　状态：已完成　创建日期：2026-12-12
> 风险级别：R1（内部测试/预集成）
> 关联需求：IAM-001
> 关联：[ADR-032](../02-architecture/adr/ADR-032-http-principal-authentication.md)、[DEF-009](../00-governance/deferred-work-register.md)

## 1. 目标

消除 v1 API 对 `X-Actor-ID` 的无条件信任：引入可验证的 Bearer 令牌，使伪造 header 无法覆盖主体，同时保留本地开发与现有测试的 `header` 回退。

## 2. 实现

- 新增 `internal/platform/auth`：
  - 认证模式由配置控制；`JWTAuthenticator` 校验 HS256 签名、`iss`、`exp`（30s 宽容）、`nbf` 与 `sub`；
  - `kind` 支持 `user`/`service`，缺省 `user`；
  - `NewToken` 仅供测试/运维脚本签发；
  - 认证错误分类为 `ErrMissingCredentials`、`ErrInvalidCredentials`、`ErrExpiredCredentials`。
- 配置新增 `METAWEAVE_AUTH_MODE`（`header`|`jwt`，默认 `header`）、`METAWEAVE_AUTH_JWT_SECRET`（`jwt` 模式必填且 ≥32 字节）、`METAWEAVE_AUTH_JWT_ISSUER`（默认 `metaweave`）。
- v1 处理器新增 `WithAuthenticator`：启用后包裹 `/api/v1/*`，认证成功把主体放入请求上下文，`actor` 优先读上下文，`X-Actor-ID` 被忽略；失败返回 401 `unauthorized`。
- 健康检查、就绪检查、`/metrics`、控制台保持匿名；`/api/v1/*` 在 `jwt` 模式全部受保护。
- `main` 在 `jwt` 模式构建认证器并注入 `httpapi`；`header` 模式保持现状。

## 3. 验证

```bash
go test ./internal/platform/auth/ ./internal/platform/config/ ./internal/adapter/httpapi/...
go test ./...
go vet ./...
make check
```

2026-12-12 实测结果：

- `TestAuthenticateValidUserAndService`：user/service 令牌均解析出正确 `sub` 与 `kind`。
- `TestAuthenticateRejects`：缺失头、错误 scheme、非 JWT、载荷篡改、过期、错误 `iss`、错误签名均返回对应错误。
- `TestNewJWTAuthenticatorRequiresStrongSecret`：短密钥拒绝启动。
- `TestHandlerUsesTokenSubjectNotActorHeader`：携带合法令牌并伪造 `X-Actor-ID` 时，服务层收到令牌 `sub`。
- `TestHandlerRejectsUnauthenticatedRequests`：无凭证、仅 header、畸形 Bearer、过期令牌、错误 scheme 全部 401 且未触达服务层。
- 配置测试覆盖默认值、`JWT` 大写归一、非法模式与短密钥拒绝。
- 全量：`go test ./...`、`go vet ./...`、`make check` 通过。

## 4. 边界

- 不包含登录、SSO/OIDC、密钥轮换、撤销与服务账号签发；正式 IdP 接入仍属 IAM-001 剩余范围。
- `header` 模式仍是默认，部署到任何共享环境必须在配置中显式改为 `jwt`；未做启动时“生产环境禁止 header”探测。
- 匿名端点（健康、指标、控制台）不鉴权，靠网络边界控制。
- 无令牌吊销：已签发令牌在 `exp` 前一直有效。

## 5. 关闭证据

- 提交：`feat(s6): HTTP principal authentication`（含 ADR-032 与 S6-004）。
- 测试：上述 4 个认证测试与配置测试；`go test ./...`、`go vet ./...`、`make check` 通过。
