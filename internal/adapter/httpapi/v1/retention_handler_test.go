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
	handler := NewHandler(Services{Retention: svc})

	req := httptest.NewRequest(http.MethodPost, "/retention/run", nil)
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
	handler := NewHandler(Services{Retention: &mockRetentionService{err: retentionsvc.ErrDisabled}})
	req := httptest.NewRequest(http.MethodPost, "/retention/run", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestRunRetentionStoreFailure(t *testing.T) {
	handler := NewHandler(Services{Retention: &mockRetentionService{err: errors.New("db down")}})
	req := httptest.NewRequest(http.MethodPost, "/retention/run", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
}
