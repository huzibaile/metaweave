# ADR-032：HTTP 主体认证与开发回退

> 状态：已采纳（2026-12-13 增补 OIDC/JWKS 与生产模式守卫）　日期：2026-12-12　关联：DEF-009、S6-004、S6-008、ADR-019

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

### 3. OIDC/JWKS 模式（S6-008）

- `oidc`：接受 `Authorization: Bearer <JWT>`，签名算法支持 `RS256` 与 `ES256`；公钥从 `METAWEAVE_AUTH_JWKS_URL` 拉取，启动时立即拉取一次，未知 `kid` 时按 10 秒最小间隔刷新以支持 IdP 轮换。
- 令牌契约：`sub`、`iss`（与 `METAWEAVE_AUTH_JWT_ISSUER` 完全一致）、`exp` 必填，`nbf` 可选，`kind` 为 `user`/`service`；可选 `METAWEAVE_AUTH_AUDIENCE` 设置后校验 `aud`。算法必须与 JWK 类型匹配，拒绝 `none`、未知 `kid`、多义匹配与非签名用途密钥。
- `METAWEAVE_ENV=production` 时禁止 `auth_mode=header`，且 JWKS URL 必须为 https，防止可伪造主体进入生产。
- JWKS 拉取失败时启动失败；运行期刷新失败保留旧公钥并返回未认证，避免把网络故障放大为可用性故障。

### 4. 边界

- `oidc` 已覆盖正式 IdP 的联合登录与密钥轮换；令牌撤销列表、客户端登录流程、服务账号签发与组织/数据范围权限仍由 IAM 事项承接。
- 不引入外部依赖：JWT 解析、HMAC/RSA/ECDSA 校验与 JWKS 解析使用标准库。
- 认证失败不写入业务审计（没有可信主体），只由 HTTP 访问日志和指标观察。

## 后果

- `header` 模式与现有测试、本地脚本兼容；`jwt`/`oidc` 模式使伪造 header 失效；生产环境拒绝 `header` 模式。
- 运维必须分发密钥并保证 `METAWEAVE_AUTH_JWT_SECRET` 不出现在日志、仓库或镜像层；密钥轮换需重启或滚动发布。
- 令牌有效期由签发方控制；过期令牌无法续期，客户端需重新获取。
