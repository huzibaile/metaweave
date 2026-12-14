package v1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	retentionsvc "github.com/huzibaile/metaweave/internal/app/retention"
	"github.com/huzibaile/metaweave/internal/domain/retention"
)

type mockRetentionService struct {
	report retention.Report
	err    error
	calls  int
}

func (m *mockRetentionService) Run(context.Context) (retention.Report, error) {
	m.calls++
	return m.report, m.err
}

func (m *mockRetentionService) Policy() retention.Policy {
	return retention.Policy{AuditDays: 30}
}

func TestRunRetentionEndpoint(t *testing.T) {
	svc := &mockRetentionService{report: retention.Report{AuditDeleted: 2, OutboxDeleted: 1}}
	handler := NewHandler(Services{Retention: svc}, WithOperationsToken(testOperationsToken))

	req := httptest.NewRequest(http.MethodPost, "/retention/run", nil)
	req.Header.Set("Authorization", "Bearer "+testOperationsToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var report retention.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if report.Total() != 3 || svc.calls != 1 {
		t.Fatalf("report=%+v calls=%d", report, svc.calls)
	}
}

func TestRunRetentionDisabled(t *testing.T) {
	handler := NewHandler(Services{Retention: &mockRetentionService{err: retentionsvc.ErrDisabled}}, WithOperationsToken(testOperationsToken))
	req := httptest.NewRequest(http.MethodPost, "/retention/run", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestRunRetentionStoreFailure(t *testing.T) {
	handler := NewHandler(Services{Retention: &mockRetentionService{err: errors.New("db down")}}, WithOperationsToken(testOperationsToken))
	req := httptest.NewRequest(http.MethodPost, "/retention/run", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
}

const testOperationsToken = "ops-secret-token-123"

// TestOperationsEndpointsRequireToken 验证默认配置下（未设置令牌）
// 运维接口 fail-closed，且错误令牌被拒绝。
func TestOperationsEndpointsRequireToken(t *testing.T) {
	svc := &mockRetentionService{report: retention.Report{}}
	handler := NewHandler(Services{Retention: svc})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/retention/run", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("disabled ops endpoint status = %d", rec.Code)
	}
	if svc.calls != 0 {
		t.Fatal("retention ran without operations token")
	}

	guarded := NewHandler(Services{Retention: svc}, WithOperationsToken(testOperationsToken))
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/retention/run", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	guarded.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || svc.calls != 0 {
		t.Fatalf("wrong token accepted: status=%d calls=%d", rec.Code, svc.calls)
	}
}
