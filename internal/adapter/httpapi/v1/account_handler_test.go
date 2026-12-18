package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appaccount "github.com/huzibaile/metaweave/internal/app/account"
	"github.com/huzibaile/metaweave/internal/platform/auth"
)

type fakeAccountService struct {
	loginResult *appaccount.LoginResult
	loginErr    error
	lastUser    string
	loggedOut   []string
}

func (f *fakeAccountService) Login(_ context.Context, username, password, _ string) (*appaccount.LoginResult, error) {
	f.lastUser = username
	if f.loginErr != nil {
		return nil, f.loginErr
	}
	return f.loginResult, nil
}

func (f *fakeAccountService) Logout(_ context.Context, sessionID string) error {
	f.loggedOut = append(f.loggedOut, sessionID)
	return nil
}

func newAccountHandler(t *testing.T, accounts AccountService) http.Handler {
	t.Helper()
	authenticator, err := auth.NewJWTAuthenticator(auth.JWTConfig{Secret: []byte(handlerTestSecret), Issuer: "metaweave-test"})
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(Services{Accounts: accounts}, WithAuthenticator(authenticator))
}

func TestLoginEndpointIsAnonymousAndReturnsToken(t *testing.T) {
	accounts := &fakeAccountService{loginResult: &appaccount.LoginResult{
		Token: "issued", ExpiresAt: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), PrincipalID: "p1", Username: "alice",
	}}
	handler := newAccountHandler(t, accounts)

	req := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"username":"alice","password":"correct-horse-battery"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("login without bearer must succeed, got %d: %s", rec.Code, rec.Body.String())
	}
	var got appaccount.LoginResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Token != "issued" || got.Username != "alice" || got.PrincipalID != "p1" {
		t.Fatalf("unexpected login response: %+v", got)
	}
	if accounts.lastUser != "alice" {
		t.Fatalf("login must reach account service, got %q", accounts.lastUser)
	}
}

func TestLoginEndpointErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		code int
		body string
	}{
		{appaccount.ErrInvalidCredentials, http.StatusUnauthorized, "invalid_credentials"},
		{appaccount.ErrLocked, http.StatusTooManyRequests, "account_locked"},
		{appaccount.ErrDisabled, http.StatusForbidden, "account_disabled"},
	}
	for _, tc := range cases {
		handler := newAccountHandler(t, &fakeAccountService{loginErr: tc.err})
		req := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"username":"alice","password":"x"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.body) {
			t.Fatalf("want %d %s, got %d: %s", tc.code, tc.body, rec.Code, rec.Body.String())
		}
	}
}

func TestLogoutRevokesSessionFromTokenJTI(t *testing.T) {
	accounts := &fakeAccountService{}
	handler := newAccountHandler(t, accounts)
	token, err := auth.NewSessionToken([]byte(handlerTestSecret), "metaweave-test", "11111111-1111-4111-8111-111111111111", auth.KindUser, nil, "session-123", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(accounts.loggedOut) != 1 || accounts.loggedOut[0] != "session-123" {
		t.Fatalf("logout must use jti as session id, got %v", accounts.loggedOut)
	}
}

func TestLogoutRequiresAuthentication(t *testing.T) {
	handler := newAccountHandler(t, &fakeAccountService{})
	req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", rec.Code)
	}
}

func TestLogoutWithPreIssuedTokenIsNoOp(t *testing.T) {
	accounts := &fakeAccountService{}
	handler := newAccountHandler(t, accounts)
	token, err := auth.NewToken([]byte(handlerTestSecret), "metaweave-test", "11111111-1111-4111-8111-111111111111", auth.KindUser, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(accounts.loggedOut) != 0 {
		t.Fatalf("pre-issued token has no session to revoke: %v", accounts.loggedOut)
	}
}

type fakeSessionVerifier struct{ valid bool }

func (f fakeSessionVerifier) VerifyPrincipal(context.Context, string, string) (bool, error) {
	return f.valid, nil
}

func TestSessionCheckingAuthenticatorRejectsRevokedSession(t *testing.T) {
	base := &fakeAccountService{loginResult: &appaccount.LoginResult{Token: "t", Username: "alice", PrincipalID: "p1"}}
	for _, valid := range []bool{true, false} {
		authenticator, err := auth.NewJWTAuthenticator(auth.JWTConfig{Secret: []byte(handlerTestSecret), Issuer: "metaweave-test"})
		if err != nil {
			t.Fatal(err)
		}
		handler := NewHandler(Services{Accounts: base}, WithAuthenticator(auth.NewSessionCheckingAuthenticator(authenticator, fakeSessionVerifier{valid: valid})))
		req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
		token, _ := auth.NewSessionToken([]byte(handlerTestSecret), "metaweave-test", "11111111-1111-4111-8111-111111111111", auth.KindUser, nil, "s1", time.Now().Add(time.Hour))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if valid && rec.Code != http.StatusNoContent {
			t.Fatalf("valid session should pass: %d: %s", rec.Code, rec.Body.String())
		}
		if !valid && rec.Code != http.StatusUnauthorized {
			t.Fatalf("revoked session should get 401, got %d", rec.Code)
		}
	}
}
