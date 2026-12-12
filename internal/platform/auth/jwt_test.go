package auth

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func testAuthenticator(t *testing.T) *JWTAuthenticator {
	t.Helper()
	a, err := NewJWTAuthenticator(JWTConfig{Secret: []byte(testSecret), Issuer: "metaweave-test"})
	if err != nil {
		t.Fatalf("new authenticator: %v", err)
	}
	return a
}

func TestAuthenticateValidUserAndService(t *testing.T) {
	a := testAuthenticator(t)
	for _, tc := range []struct {
		kind Kind
		id   string
	}{
		{KindUser, "11111111-1111-4111-8111-111111111111"},
		{KindService, "22222222-2222-4222-8222-222222222222"},
	} {
		token, err := NewToken([]byte(testSecret), "metaweave-test", tc.id, tc.kind, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatalf("new token: %v", err)
		}
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		principal, err := a.Authenticate(req)
		if err != nil {
			t.Fatalf("authenticate %s: %v", tc.kind, err)
		}
		if principal.ID != tc.id || principal.Kind != tc.kind {
			t.Fatalf("unexpected principal: %+v", principal)
		}
	}
}

func TestAuthenticateRejects(t *testing.T) {
	a := testAuthenticator(t)
	valid, err := NewToken([]byte(testSecret), "metaweave-test", "11111111-1111-4111-8111-111111111111", KindUser, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	expired, err := NewToken([]byte(testSecret), "metaweave-test", "11111111-1111-4111-8111-111111111111", KindUser, time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	wrongIssuer, err := NewToken([]byte(testSecret), "other", "11111111-1111-4111-8111-111111111111", KindUser, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	validWrongSignature, err := NewToken([]byte("another-secret-0123456789abcdef0000"), "metaweave-test", "11111111-1111-4111-8111-111111111111", KindUser, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("new token: %v", err)
	}

	cases := []struct {
		name   string
		header string
		want   error
	}{
		{"missing header", "", ErrMissingCredentials},
		{"wrong scheme", "Basic " + valid, ErrInvalidCredentials},
		{"opaque token", "Bearer abc", ErrInvalidCredentials},
		{"tampered payload", "Bearer " + tamperPayload(valid), ErrInvalidCredentials},
		{"expired", "Bearer " + expired, ErrExpiredCredentials},
		{"wrong issuer", "Bearer " + wrongIssuer, ErrInvalidCredentials},
		{"wrong signature", "Bearer " + validWrongSignature, ErrInvalidCredentials},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			if _, err := a.Authenticate(req); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestNewJWTAuthenticatorRequiresStrongSecret(t *testing.T) {
	if _, err := NewJWTAuthenticator(JWTConfig{Secret: []byte("short")}); err == nil {
		t.Fatal("expected short secret to be rejected")
	}
}

func tamperPayload(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return token
	}
	parts[1] = parts[1] + "x"
	return strings.Join(parts, ".")
}
