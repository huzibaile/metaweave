package v1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/platform/auth"
)

type recordingOpsAudit struct {
	records []domainaudit.Record
}

func (a *recordingOpsAudit) Write(_ context.Context, record domainaudit.Record) error {
	a.records = append(a.records, record)
	return nil
}

func authEnabledOpsHandler(t *testing.T, services Services) http.Handler {
	t.Helper()
	authenticator, err := auth.NewJWTAuthenticator(auth.JWTConfig{Secret: []byte(handlerTestSecret), Issuer: "metaweave-test"})
	if err != nil {
		t.Fatalf("new authenticator: %v", err)
	}
	return NewHandler(services, WithAuthenticator(authenticator), WithOperationsToken(testOperationsToken))
}

func userJWT(t *testing.T) string {
	t.Helper()
	token, err := auth.NewToken([]byte(handlerTestSecret), "metaweave-test", "11111111-1111-4111-8111-111111111111", auth.KindUser, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	return token
}

// 运维路由必须在全局用户 JWT 中间件之前分发：独立运维令牌可直接访问，
// 未配置/缺失/错误令牌返回 403 而不是 401，普通业务接口不接受运维令牌。
func TestOperationsRoutesUseIndependentCredentialsWithAuthenticator(t *testing.T) {
	audit := &recordingOpsAudit{}
	services := Services{
		AIOps:     &mockAIOpsService{jobs: []domainai.AsyncJob{}},
		Workflows: &mockWorkflowService{escalated: 2},
		Retention: &mockRetentionService{},
		Actions:   &mockActionService{},
		OpsAudit:  audit,
	}
	handler := authEnabledOpsHandler(t, services)
	routes := []struct {
		method string
		path   string
		body   string
		status int
	}{
		{http.MethodGet, "/ai/jobs", "", http.StatusOK},
		{http.MethodPost, "/ai/eval-runs", `{"suite":"s","capability":"c","version":"v","total":2,"passed":1,"failed":1}`, http.StatusCreated},
		{http.MethodGet, "/ai/eval-runs", "", http.StatusOK},
		{http.MethodGet, "/ai/eval-dashboard", "", http.StatusOK},
		{http.MethodPost, "/workflow-tasks/escalate", "", http.StatusOK},
		{http.MethodPost, "/retention/run", "", http.StatusOK},
		{http.MethodGet, "/outbox", "", http.StatusOK},
		{http.MethodGet, "/outbox/dead-letter", "", http.StatusOK},
		{http.MethodPost, "/outbox/dead-letter/evt-1/replay", "", http.StatusNoContent},
	}
	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			req := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Operations-Token", testOperationsToken)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != route.status {
				t.Fatalf("with ops token: status=%d want %d body=%s", rec.Code, route.status, rec.Body.String())
			}

			req = httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+userJWT(t))
			rec = httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"operations_forbidden"`) {
				t.Fatalf("user JWT only: status=%d body=%s", rec.Code, rec.Body.String())
			}

			req = httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
			req.Header.Set("Content-Type", "application/json")
			rec = httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"operations_forbidden"`) {
				t.Fatalf("missing token: status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}

	// 同时携带用户 JWT 与显式运维令牌仍可访问。
	req := httptest.NewRequest(http.MethodGet, "/ai/jobs", nil)
	req.Header.Set("Authorization", "Bearer "+userJWT(t))
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dual credentials: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 仅带运维令牌访问普通业务路由必须被用户认证中间件拒绝为 401。
	req = httptest.NewRequest(http.MethodGet, "/ai/jobs/job-1", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	req.Header.Set("Authorization", "Bearer "+testOperationsToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("ops token on business route: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestOperationsAuditUsesServicePrincipalNotActorHeader(t *testing.T) {
	audit := &recordingOpsAudit{}
	handler := authEnabledOpsHandler(t, Services{AIOps: &mockAIOpsService{}, OpsAudit: audit})
	req := httptest.NewRequest(http.MethodPost, "/ai/eval-runs", strings.NewReader(`{"suite":"s","capability":"c","version":"v","total":2,"passed":1,"failed":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Operations-Token", testOperationsToken)
	req.Header.Set("X-Actor-ID", "99999999-9999-4999-8999-999999999999")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(audit.records) != 2 {
		t.Fatalf("expected requested+completed audits, got %+v", audit.records)
	}
	for _, record := range audit.records {
		if record.PrincipalID != operationsPrincipalID {
			t.Fatalf("audit principal=%q want %q", record.PrincipalID, operationsPrincipalID)
		}
	}
}

func TestOperationsDisabledWithAuthenticatorReturns403(t *testing.T) {
	authenticator, err := auth.NewJWTAuthenticator(auth.JWTConfig{Secret: []byte(handlerTestSecret), Issuer: "metaweave-test"})
	if err != nil {
		t.Fatalf("new authenticator: %v", err)
	}
	handler := NewHandler(Services{Retention: &mockRetentionService{}}, WithAuthenticator(authenticator))
	req := httptest.NewRequest(http.MethodPost, "/retention/run", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"operations_disabled"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
