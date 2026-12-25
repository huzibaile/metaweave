// Package auth 提供请求主体认证。当前支持 HMAC-SHA256 签名的 JWT，
// 用于在接入正式 IAM 前替换可伪造的 X-Actor-ID。
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Kind 是主体类型。
type Kind string

const (
	// KindUser 表示交互式用户。
	KindUser Kind = "user"
	// KindService 表示服务账号。
	KindService Kind = "service"
)

// Principal 是已认证的主体。
type Principal struct {
	ID   string
	Kind Kind
	// TokenID 是令牌的 jti 声明：本地账号登录会话的 ID。
	// 预签发令牌（token issue）没有该值。
	TokenID string
}

// 认证错误，调用方据此返回 401。
var (
	ErrMissingCredentials = errors.New("auth: missing credentials")
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	ErrExpiredCredentials = errors.New("auth: expired credentials")
)

// Authenticator 从 HTTP 请求解析并验证主体。
type Authenticator interface {
	Authenticate(r *http.Request) (Principal, error)
}

// JWTAuthenticator 验证 HS256 JWT 的 Bearer 令牌。
type JWTAuthenticator struct {
	secret   []byte
	issuer   string
	audience []string
	now      func() time.Time
	leeway   time.Duration
}

// JWTConfig 是 JWTAuthenticator 的配置。
type JWTConfig struct {
	Secret   []byte
	Issuer   string
	Audience []string
}

// NewJWTAuthenticator 创建 JWT 认证器；secret 至少 32 字节。
func NewJWTAuthenticator(cfg JWTConfig) (*JWTAuthenticator, error) {
	if len(cfg.Secret) < 32 {
		return nil, errors.New("auth: jwt secret must be at least 32 bytes")
	}
	issuer := strings.TrimSpace(cfg.Issuer)
	if issuer == "" {
		issuer = "metaweave"
	}
	return &JWTAuthenticator{secret: cfg.Secret, issuer: issuer, audience: cleanAudience(cfg.Audience), now: time.Now, leeway: 30 * time.Second}, nil
}

// Authenticate 校验 Authorization: Bearer <jwt> 并返回主体。
func (a *JWTAuthenticator) Authenticate(r *http.Request) (Principal, error) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		return Principal{}, ErrMissingCredentials
	}
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return Principal{}, ErrInvalidCredentials
	}
	return a.verify(strings.TrimSpace(token))
}

func (a *JWTAuthenticator) verify(token string) (Principal, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Principal{}, ErrInvalidCredentials
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Principal{}, ErrInvalidCredentials
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil || header.Alg != "HS256" {
		return Principal{}, ErrInvalidCredentials
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Principal{}, ErrInvalidCredentials
	}
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return Principal{}, ErrInvalidCredentials
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Principal{}, ErrInvalidCredentials
	}
	var claims struct {
		Subject   string          `json:"sub"`
		Issuer    string          `json:"iss"`
		Audience  json.RawMessage `json:"aud"`
		ExpiresAt int64           `json:"exp"`
		NotBefore int64           `json:"nbf"`
		Kind      string          `json:"kind"`
		JTI       string          `json:"jti"`
	}
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return Principal{}, ErrInvalidCredentials
	}
	if claims.Issuer != a.issuer || !audienceAllowed(claims.Audience, a.audience) {
		return Principal{}, ErrInvalidCredentials
	}
	now := a.now()
	if claims.ExpiresAt == 0 || now.After(time.Unix(claims.ExpiresAt, 0).Add(a.leeway)) {
		return Principal{}, ErrExpiredCredentials
	}
	if claims.NotBefore != 0 && now.Add(a.leeway).Before(time.Unix(claims.NotBefore, 0)) {
		return Principal{}, ErrInvalidCredentials
	}
	if claims.Subject == "" {
		return Principal{}, ErrInvalidCredentials
	}
	kind := Kind(claims.Kind)
	switch kind {
	case KindUser, KindService:
	case "":
		kind = KindUser
	default:
		return Principal{}, ErrInvalidCredentials
	}
	return Principal{ID: claims.Subject, Kind: kind, TokenID: claims.JTI}, nil
}

// NewToken 生成 HS256 测试/运维令牌；仅供集成与运维脚本使用。
func NewToken(secret []byte, issuer, subject string, kind Kind, expiresAt time.Time) (string, error) {
	return NewTokenWithAudience(secret, issuer, subject, kind, nil, expiresAt)
}

// NewTokenWithAudience 生成带 aud 声明的 HS256 测试/运维令牌。
func NewTokenWithAudience(secret []byte, issuer, subject string, kind Kind, audience []string, expiresAt time.Time) (string, error) {
	return newToken(secret, issuer, subject, kind, audience, "", expiresAt)
}

// NewSessionToken 生成绑定登录会话（jti）的 HS256 令牌。
func NewSessionToken(secret []byte, issuer, subject string, kind Kind, audience []string, sessionID string, expiresAt time.Time) (string, error) {
	return newToken(secret, issuer, subject, kind, audience, sessionID, expiresAt)
}

func newToken(secret []byte, issuer, subject string, kind Kind, audience []string, sessionID string, expiresAt time.Time) (string, error) {
	if len(secret) < 32 {
		return "", errors.New("auth: jwt secret must be at least 32 bytes")
	}
	encode := func(v any) (string, error) {
		raw, err := json.Marshal(v)
		if err != nil {
			return "", fmt.Errorf("auth: marshal token: %w", err)
		}
		return base64.RawURLEncoding.EncodeToString(raw), nil
	}
	header, err := encode(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	claims := map[string]any{"sub": subject, "iss": issuer, "kind": string(kind), "exp": expiresAt.Unix()}
	if len(audience) > 0 {
		claims["aud"] = audience
	}
	if sessionID != "" {
		claims["jti"] = sessionID
	}
	payload, err := encode(claims)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(header + "." + payload))
	return header + "." + payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
