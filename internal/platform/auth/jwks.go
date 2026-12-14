package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	jwksMaxBody       = 1 << 20
	jwksMinRefreshGap = 10 * time.Second
)

// JWKSConfig 配置 OIDC/JWKS 认证器。
type JWKSConfig struct {
	URL      string
	Issuer   string
	Audience []string
	Client   *http.Client
}

// JWKSAuthenticator 验证 RS256/ES256 JWT，公钥来自 OIDC JWKS 端点。
type JWKSAuthenticator struct {
	url      string
	issuer   string
	audience []string
	client   *http.Client
	now      func() time.Time

	mu        sync.RWMutex
	keys      map[string]crypto.PublicKey
	lastFetch time.Time
}

// NewJWKSAuthenticator 创建认证器并立即拉取一次 JWKS。
func NewJWKSAuthenticator(ctx context.Context, cfg JWKSConfig) (*JWKSAuthenticator, error) {
	parsed, err := url.Parse(strings.TrimSpace(cfg.URL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("auth: jwks url must be an absolute http(s) URL")
	}
	issuer := strings.TrimSpace(cfg.Issuer)
	if issuer == "" {
		return nil, errors.New("auth: jwks issuer must not be empty")
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	a := &JWKSAuthenticator{url: parsed.String(), issuer: issuer, audience: cleanAudience(cfg.Audience), client: client, now: time.Now}
	if err := a.Refresh(ctx); err != nil {
		return nil, err
	}
	return a, nil
}

// Refresh 重新拉取并替换公钥集合。
func (a *JWKSAuthenticator) Refresh(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return fmt.Errorf("auth: build jwks request: %w", err)
	}
	response, err := a.client.Do(request)
	if err != nil {
		return fmt.Errorf("auth: fetch jwks: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("auth: fetch jwks: status %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, jwksMaxBody))
	if err != nil {
		return fmt.Errorf("auth: read jwks: %w", err)
	}
	keys, err := parseJWKS(body)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.keys = keys
	a.lastFetch = a.now()
	a.mu.Unlock()
	return nil
}

// Authenticate 校验 Bearer 令牌并返回主体。
func (a *JWKSAuthenticator) Authenticate(r *http.Request) (Principal, error) {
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

func (a *JWKSAuthenticator) verify(token string) (Principal, error) {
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
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return Principal{}, ErrInvalidCredentials
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Principal{}, ErrInvalidCredentials
	}
	key := a.lookup(header.Kid, header.Alg)
	if key == nil {
		return Principal{}, ErrInvalidCredentials
	}
	if err := verifySignature(header.Alg, key, []byte(parts[0]+"."+parts[1]), signature); err != nil {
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
	}
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return Principal{}, ErrInvalidCredentials
	}
	if claims.Issuer != a.issuer || claims.Subject == "" || !audienceAllowed(claims.Audience, a.audience) {
		return Principal{}, ErrInvalidCredentials
	}
	now := a.now()
	if claims.ExpiresAt == 0 || now.After(time.Unix(claims.ExpiresAt, 0).Add(30*time.Second)) {
		return Principal{}, ErrExpiredCredentials
	}
	if claims.NotBefore != 0 && now.Add(30*time.Second).Before(time.Unix(claims.NotBefore, 0)) {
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
	return Principal{ID: claims.Subject, Kind: kind}, nil
}

// lookup 返回匹配 kid 且算法兼容的公钥；未知 kid 时触发一次限频刷新，
// 以支持 IdP 密钥轮换。
func (a *JWKSAuthenticator) lookup(kid, alg string) crypto.PublicKey {
	if key := a.current(kid, alg); key != nil {
		return key
	}
	a.mu.RLock()
	last := a.lastFetch
	a.mu.RUnlock()
	if a.now().Sub(last) < jwksMinRefreshGap {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.Refresh(ctx); err != nil {
		return nil
	}
	return a.current(kid, alg)
}

func (a *JWKSAuthenticator) current(kid, alg string) crypto.PublicKey {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if kid != "" {
		key, ok := a.keys[kid]
		if ok && keySupports(key, alg) {
			return key
		}
		return nil
	}
	// 未携带 kid 时仅接受唯一匹配算法的公钥。
	var match crypto.PublicKey
	for _, key := range a.keys {
		if !keySupports(key, alg) {
			continue
		}
		if match != nil {
			return nil
		}
		match = key
	}
	return match
}

func keySupports(key crypto.PublicKey, alg string) bool {
	switch alg {
	case "RS256":
		_, ok := key.(*rsa.PublicKey)
		return ok
	case "ES256":
		_, ok := key.(*ecdsa.PublicKey)
		return ok
	default:
		return false
	}
}

func verifySignature(alg string, key crypto.PublicKey, signingInput, signature []byte) error {
	digest := sha256.Sum256(signingInput)
	switch alg {
	case "RS256":
		publicKey, ok := key.(*rsa.PublicKey)
		if !ok {
			return errors.New("auth: key is not RSA")
		}
		return rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], signature)
	case "ES256":
		publicKey, ok := key.(*ecdsa.PublicKey)
		if !ok {
			return errors.New("auth: key is not ECDSA")
		}
		if !ecdsa.VerifyASN1(publicKey, digest[:], signature) {
			return errors.New("auth: invalid ecdsa signature")
		}
		return nil
	default:
		return fmt.Errorf("auth: unsupported alg %q", alg)
	}
}

func parseJWKS(body []byte) (map[string]crypto.PublicKey, error) {
	var document struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			Alg string `json:"alg"`
			Use string `json:"use"`
			N   string `json:"n"`
			E   string `json:"e"`
			Crv string `json:"crv"`
			X   string `json:"x"`
			Y   string `json:"y"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(body, &document); err != nil {
		return nil, fmt.Errorf("auth: parse jwks: %w", err)
	}
	keys := make(map[string]crypto.PublicKey)
	for _, jwk := range document.Keys {
		if jwk.Use != "" && jwk.Use != "sig" {
			continue
		}
		switch jwk.Kty {
		case "RSA":
			n, err := base64.RawURLEncoding.DecodeString(jwk.N)
			if err != nil || len(n) == 0 {
				continue
			}
			e, err := base64.RawURLEncoding.DecodeString(jwk.E)
			if err != nil || len(e) == 0 || len(e) > 4 {
				continue
			}
			exponent := 0
			for _, b := range e {
				exponent = exponent<<8 | int(b)
			}
			if exponent < 3 {
				continue
			}
			keys[jwk.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exponent}
		case "EC":
			if jwk.Crv != "P-256" {
				continue
			}
			x, errX := base64.RawURLEncoding.DecodeString(jwk.X)
			y, errY := base64.RawURLEncoding.DecodeString(jwk.Y)
			if errX != nil || errY != nil || len(x) != 32 || len(y) != 32 {
				continue
			}
			raw := make([]byte, 0, 1+len(x)+len(y))
			raw = append(raw, 4) // SEC 1 未压缩点前缀。
			raw = append(raw, x...)
			raw = append(raw, y...)
			pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
			if err != nil {
				continue
			}
			keys[jwk.Kid] = pub
		}
	}
	if len(keys) == 0 {
		return nil, errors.New("auth: jwks contains no usable signing keys")
	}
	return keys, nil
}
