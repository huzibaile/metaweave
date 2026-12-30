package v1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	"github.com/huzibaile/metaweave/internal/platform/auth"
)

const handlerTestSecret = "0123456789abcdef0123456789abcdef"

func authenticatedHandler(t *testing.T, metadata MetadataService) http.Handler {
	t.Helper()
	authenticator, err := auth.NewJWTAuthenticator(auth.JWTConfig{Secret: []byte(handlerTestSecret), Issuer: "metaweave-test"})
	if err != nil {
		t.Fatalf("new authenticator: %v", err)
	}
	return NewHandler(Services{Metadata: metadata, Permission: &mockPermissionService{decision: domainperm.Decision{Allowed: true, Effect: domainperm.EffectAllow}}}, WithAuthenticator(authenticator))
}

func TestHandlerUsesTokenSubjectNotActorHeader(t *testing.T) {
	metadata := &mockMetadataService{}
	handler := authenticatedHandler(t, metadata)
	token, err := auth.NewToken([]byte(handlerTestSecret), "metaweave-test", "11111111-1111-4111-8111-111111111111", auth.KindUser, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("new token: %v", err)
	}

	req := httptest.NewRequest("POST", "/packages", strings.NewReader(`{"namespace":"demo","name":"Demo","kind":"industry"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Actor-ID", "99999999-9999-4999-8999-999999999999")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if metadata.lastActor != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("expected token subject, got %q", metadata.lastActor)
	}
}

func TestHandlerRejectsUnauthenticatedRequests(t *testing.T) {
	metadata := &mockMetadataService{}
	handler := authenticatedHandler(t, metadata)
	valid, err := auth.NewToken([]byte(handlerTestSecret), "metaweave-test", "11111111-1111-4111-8111-111111111111", auth.KindUser, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	expired, err := auth.NewToken([]byte(handlerTestSecret), "metaweave-test", "11111111-1111-4111-8111-111111111111", auth.KindUser, time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatalf("new token: %v", err)
	}

	cases := []struct {
		name          string
		authorization string
	}{
		{"no credentials", ""},
		{"actor header only", ""},
		{"malformed bearer", "Bearer not-a-jwt"},
		{"expired", "Bearer " + expired},
		{"valid token wrong scheme", "Basic " + valid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/packages", strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Actor-ID", "99999999-9999-4999-8999-999999999999")
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d", rec.Code)
			}
			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != "unauthorized" {
				t.Fatalf("unexpected body: %s", rec.Body.String())
			}
		})
	}
	if len(metadata.packages) != 0 {
		t.Fatalf("expected no handler work, got %d packages", len(metadata.packages))
	}
}
