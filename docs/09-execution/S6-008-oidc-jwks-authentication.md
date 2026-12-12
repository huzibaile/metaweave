# S6-008 OIDC/JWKS 认证与生产模式守卫

- 状态：已完成
- 日期：2026-12-13
- 关联：ADR-032、DEF-009、S6-004

## 目标

在 S6-004 的 HS256 基础上接入正式 IdP：验证 RS256/ES256 令牌、从 JWKS 获取公钥并支持轮换，同时阻止生产环境使用可伪造主体的 `header` 模式。

## 配置

| 变量 | 语义 |
|---|---|
| `METAWEAVE_ENV` | `development`（默认）或 `production`；生产禁止 header 模式、JWKS 必须 https |
| `METAWEAVE_AUTH_MODE` | `header`、`jwt` 或 `oidc` |
| `METAWEAVE_AUTH_JWKS_URL` | OIDC JWKS 端点，oidc 必填 |
| `METAWEAVE_AUTH_JWT_ISSUER` | 令牌签发方，必须与 `iss` 完全一致 |
| `METAWEAVE_AUTH_AUDIENCE` | 可选，逗号分隔的期望受众；设置后 `aud` 必须包含其一 |

## 行为

- 启动时拉取 JWKS，失败即启动失败；未知 `kid` 触发刷新，最小间隔 10 秒，刷新失败保留旧公钥。
- 支持 `RS256`（RSA PKCS#1 v1.5）与 `ES256`（P-256 ASN.1）；拒绝 `none`、算法与密钥类型不匹配、重复 `kid`/多义匹配及非 `sig` 用途密钥。
- `sub` 作为主体，`kind` 保留 `user`/`service`；`exp`/`nbf` 30 秒时钟宽容；`iss` 严格匹配；配置受众时校验 `aud`（支持字符串与数组）。
- 伪造 `X-Actor-ID` 在 `jwt`/`oidc` 模式不生效；匿名请求仍返回 401。

## 测试证据

| 用例 | 位置 |
|---|---|
| RS256/ES256 有效令牌 | `TestJWKSAuthenticateRS256AndES256` |
| 过期、错误 issuer、未知 kid 刷新轮换 | `TestJWKSRejectsAndRefreshesRotation` |
| aud 允许/错误/缺失（jwt 与 oidc） | `TestJWTAudience`、`TestJWKSAudience` |
| JWKS 不可用启动失败 | `TestNewJWKSAuthenticatorRejectsUnavailableEndpoint` |
| oidc 配置与生产 header/JWKS 守卫 | `TestLoadOIDCAndProductionGuard` |

命令：

```bash
go test ./internal/platform/auth ./internal/platform/config -count=1
make check
```

## 边界

- 不实现令牌撤销列表、客户端登录/刷新流程与服务账号签发；这些由 IAM 事项承接。
- JWKS 刷新为按需触发，未配置后台定时刷新；低频长期空闲实例可在首个请求时刷新。
