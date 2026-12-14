package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type jwksServer struct {
	keys  map[string]crypto.PublicKey
	calls int
}

func (s *jwksServer) document(t *testing.T) []byte {
	t.Helper()
	type jwk struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		Use string `json:"use"`
		Alg string `json:"alg"`
		N   string `json:"n,omitempty"`
		E   string `json:"e,omitempty"`
		Crv string `json:"crv,omitempty"`
		X   string `json:"x,omitempty"`
		Y   string `json:"y,omitempty"`
	}
	var keys []jwk
	for kid, key := range s.keys {
		switch public := key.(type) {
		case *rsa.PublicKey:
			keys = append(keys, jwk{Kty: "RSA", Kid: kid, Use: "sig", Alg: "RS256",
				N: base64.RawURLEncoding.EncodeToString(public.N.Bytes()),
				E: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(public.E)).Bytes())})
		case *ecdsa.PublicKey:
			point, pointErr := public.Bytes()
			if pointErr != nil {
				t.Fatalf("encode P-256 public key: %v", pointErr)
			}
			if len(point) != 65 {
				t.Fatalf("unexpected P-256 point length %d", len(point))
			}
			keys = append(keys, jwk{Kty: "EC", Kid: kid, Use: "sig", Alg: "ES256", Crv: "P-256",
				X: base64.RawURLEncoding.EncodeToString(point[1:33]),
				Y: base64.RawURLEncoding.EncodeToString(point[33:])})
		}
	}
	raw, err := json.Marshal(map[string]any{"keys": keys})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (s *jwksServer) start(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(s.document(t))
	}))
	t.Cleanup(server.Close)
	return server
}

func signJWKSToken(t *testing.T, key any, kid, issuer, subject string, expiresAt time.Time, audience ...string) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid})
	claims := map[string]any{"sub": subject, "iss": issuer, "exp": expiresAt.Unix(), "kind": "user"}
	if len(audience) > 0 {
		claims["aud"] = audience
	}
	payload, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signingInput))
	var signature []byte
	var err error
	switch private := key.(type) {
	case *rsa.PrivateKey:
		signature, err = rsa.SignPKCS1v15(rand.Reader, private, crypto.SHA256, digest[:])
	case *ecdsa.PrivateKey:
		header, _ = json.Marshal(map[string]string{"alg": "ES256", "typ": "JWT", "kid": kid})
		signingInput = base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
		digest = sha256.Sum256([]byte(signingInput))
		signature, err = ecdsa.SignASN1(rand.Reader, private, digest[:])
	}
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func TestJWKSAuthenticateRS256AndES256(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	server := &jwksServer{keys: map[string]crypto.PublicKey{"rsa": &rsaKey.PublicKey, "ec": &ecKey.PublicKey}}
	endpoint := server.start(t)
	authenticator, err := NewJWKSAuthenticator(context.Background(), JWKSConfig{URL: endpoint.URL, Issuer: "https://idp.example"})
	if err != nil {
		t.Fatalf("new authenticator: %v", err)
	}
	for _, tc := range []struct {
		kid string
		key any
	}{
		{"rsa", rsaKey},
		{"ec", ecKey},
	} {
		token := signJWKSToken(t, tc.key, tc.kid, "https://idp.example", "user-1", time.Now().Add(time.Hour))
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		principal, err := authenticator.Authenticate(request)
		if err != nil {
			t.Fatalf("authenticate %s: %v", tc.kid, err)
		}
		if principal.ID != "user-1" || principal.Kind != KindUser {
			t.Fatalf("unexpected principal: %+v", principal)
		}
	}
}

func TestJWKSAudience(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	server := &jwksServer{keys: map[string]crypto.PublicKey{"rsa": &key.PublicKey}}
	endpoint := server.start(t)
	authenticator, err := NewJWKSAuthenticator(context.Background(), JWKSConfig{
		URL: endpoint.URL, Issuer: "https://idp.example", Audience: []string{"metaweave-api"},
	})
	if err != nil {
		t.Fatalf("new authenticator: %v", err)
	}
	valid := signJWKSToken(t, key, "rsa", "https://idp.example", "user-1", time.Now().Add(time.Hour), "other", "metaweave-api")
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer "+valid)
	if _, err := authenticator.Authenticate(request); err != nil {
		t.Fatalf("authenticate valid audience: %v", err)
	}
	for name, token := range map[string]string{
		"wrong audience":   signJWKSToken(t, key, "rsa", "https://idp.example", "user-1", time.Now().Add(time.Hour), "other"),
		"missing audience": signJWKSToken(t, key, "rsa", "https://idp.example", "user-1", time.Now().Add(time.Hour)),
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.Header.Set("Authorization", "Bearer "+token)
			if _, err := authenticator.Authenticate(request); !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("expected invalid credentials, got %v", err)
			}
		})
	}
}

func TestJWKSRejectsAndRefreshesRotation(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	server := &jwksServer{keys: map[string]crypto.PublicKey{"old": &key.PublicKey}}
	endpoint := server.start(t)
	authenticator, err := NewJWKSAuthenticator(context.Background(), JWKSConfig{URL: endpoint.URL, Issuer: "https://idp.example"})
	if err != nil {
		t.Fatalf("new authenticator: %v", err)
	}
	token := signJWKSToken(t, key, "old", "https://idp.example", "user-1", time.Now().Add(-time.Minute))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	if _, err := authenticator.Authenticate(request); err != ErrExpiredCredentials {
		t.Fatalf("expected expired credentials, got %v", err)
	}
	request = httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer "+signJWKSToken(t, key, "old", "https://other", "user-1", time.Now().Add(time.Hour)))
	if _, err := authenticator.Authenticate(request); err != ErrInvalidCredentials {
		t.Fatalf("expected invalid issuer, got %v", err)
	}

	rotated, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	server.keys = map[string]crypto.PublicKey{"new": &rotated.PublicKey}
	authenticator.now = func() time.Time { return time.Now().Add(11 * time.Second) }
	request = httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer "+signJWKSToken(t, rotated, "new", "https://idp.example", "user-2", time.Now().Add(time.Hour)))
	principal, err := authenticator.Authenticate(request)
	if err != nil {
		t.Fatalf("authenticate rotated key: %v", err)
	}
	if principal.ID != "user-2" {
		t.Fatalf("unexpected principal: %+v", principal)
	}
	if server.calls != 2 {
		t.Fatalf("expected one refresh on unknown kid, got %d calls", server.calls)
	}
}

func TestNewJWKSAuthenticatorRejectsUnavailableEndpoint(t *testing.T) {
	_, err := NewJWKSAuthenticator(context.Background(), JWKSConfig{URL: "http://127.0.0.1:1/jwks", Issuer: "https://idp.example"})
	if err == nil {
		t.Fatal("expected error for unavailable endpoint")
	}
}
