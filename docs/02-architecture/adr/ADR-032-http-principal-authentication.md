# ADR-032：HTTP 主体认证与开发回退

> 状态：已采纳　日期：2026-12-12　关联：DEF-009、S6-004、ADR-019

## 背景

v1 HTTP API 与事件处理器直接从 `X-Actor-ID` 读取操作者（`internal/adapter/httpapi/v1/handler.go` 的 `actor`），调用方可任意伪造主体；授权判断与审计只记录该不可信值。DEF-009 要求“主体只能来自已验证会话/令牌；伪造 header 不得覆盖身份”，并保留服务账号与匿名拒绝测试。

## 决策

### 1. 认证模式

`METAWEAVE_AUTH_MODE` 控制 v1 API 主体来源：

- `header`（默认）：保留 `X-Actor-ID`，仅用于本地开发、测试和 `make check`；部署文档必须标注为不可用于任何多用户或非隔离环境。
- `jwt`：只接受 `Authorization: Bearer <HS256 JWT>`；认证成功后主体来自令牌 `sub`，`X-Actor-ID` 被忽略。未认证、签名错误、`alg` 非 HS256、`iss` 不匹配、过期（30s 时钟宽容）统一返回 401 `unauthorized`。

健康检查、就绪检查、`/metrics` 与控制台保持匿名；`/api/v1/*` 在 `jwt` 模式下全部受保护。

### 2. 令牌契约

- 算法：HS256（对称密钥），密钥至少 32 字节，由 `METAWEAVE_AUTH_JWT_SECRET` 注入；不支持 `none` 或非对称算法。
- 声明：`sub`（主体 UUID，必填）、`iss`（与 `METAWEAVE_AUTH_JWT_ISSUER` 一致，默认 `metaweave`）、`exp`（必填）、`nbf`（可选）、`kind`（`user` 或 `service`，缺省 `user`）。
- 审计与授权使用 `sub`；`kind` 暂只用于客户端展示，后续接入服务账号策略时复用。

### 3. 边界

- 本 ADR 只解决“令牌可验证、header 不可覆盖”。用户登录、SSO/OIDC、密钥轮换、撤销列表、服务账号签发与权限模型仍由 IAM 事项承接；在接入正式 IdP 前，`jwt` 模式的令牌应由受控运维脚本签发。
- 不引入外部依赖：JWT 解析与 HMAC 校验使用标准库，避免供应链面扩大。
- 认证失败不写入业务审计（没有可信主体），只由 HTTP 访问日志和指标观察。

## 后果

- `header` 模式与现有测试、本地脚本兼容；`jwt` 模式使伪造 header 失效，并为后续 OIDC 预留 `Authenticator` 接口。
- 运维必须分发密钥并保证 `METAWEAVE_AUTH_JWT_SECRET` 不出现在日志、仓库或镜像层；密钥轮换需重启或滚动发布。
- 令牌有效期由签发方控制；过期令牌无法续期，客户端需重新获取。
