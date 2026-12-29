package auth

import (
	"context"
	"net/http"
)

// SessionVerifier 校验已认证主体的会话或主体状态（由账号服务实现）。
type SessionVerifier interface {
	VerifyPrincipal(ctx context.Context, principalID, sessionID string) (bool, error)
}

// SessionCheckingAuthenticator 在令牌验证之后追加会话校验：
// 带 jti 的令牌要求会话未吊销、未过期；无 jti 的预签发令牌要求主体未被停用。
type SessionCheckingAuthenticator struct {
	inner    Authenticator
	verifier SessionVerifier
}

// NewSessionCheckingAuthenticator 包装认证器。
func NewSessionCheckingAuthenticator(inner Authenticator, verifier SessionVerifier) *SessionCheckingAuthenticator {
	return &SessionCheckingAuthenticator{inner: inner, verifier: verifier}
}

// Authenticate 验证 Bearer 令牌并检查会话。
func (a *SessionCheckingAuthenticator) Authenticate(r *http.Request) (Principal, error) {
	principal, err := a.inner.Authenticate(r)
	if err != nil {
		return Principal{}, err
	}
	valid, err := a.verifier.VerifyPrincipal(r.Context(), principal.ID, principal.TokenID)
	if err != nil || !valid {
		return Principal{}, ErrInvalidCredentials
	}
	return principal, nil
}
