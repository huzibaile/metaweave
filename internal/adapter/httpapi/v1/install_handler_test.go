package v1

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

func installTestHandler(meta *mockMetadataService) http.Handler {
	return NewHandler(Services{Metadata: meta, Permission: &mockPermissionService{decision: testAllowDecision}})
}

func TestInstallPackageEndpoint(t *testing.T) {
	meta := &mockMetadataService{
		installRecord: &domainmeta.InstallRecord{
			ID:        "inst-1",
			PackageID: "pkg-1",
			Operation: domainmeta.InstallOpInstall,
			ToVersion: "0.1.0",
			Outcome:   domainmeta.InstallOutcomeSuccess,
			CreatedAt: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
		},
	}
	h := installTestHandler(meta)
	body := strings.NewReader(`{"apiVersion":"github.com/huzibaile/metaweave/v1alpha1","kind":"PackageManifest","namespace":"crm"}`)
	req := httptest.NewRequest(http.MethodPost, "/packages/install", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", testActorID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"operation":"install"`) {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

func TestInstallPackageEndpointRejectsNonJSON(t *testing.T) {
	h := installTestHandler(&mockMetadataService{})
	req := httptest.NewRequest(http.MethodPost, "/packages/install", strings.NewReader("{}"))
	req.Header.Set("X-Actor-ID", testActorID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestInstallPackageEndpointMapsErrors(t *testing.T) {
	cases := []struct {
		err      error
		wantCode int
		wantBody string
	}{
		{appsvc.ErrDependencyNotSatisfied, http.StatusConflict, "dependency_not_satisfied"},
		{appsvc.ErrInstallConflict, http.StatusConflict, "install_conflict"},
		{appsvc.ErrValidation, http.StatusBadRequest, "invalid_input"},
	}
	for _, tc := range cases {
		meta := &mockMetadataService{installErr: tc.err}
		h := installTestHandler(meta)
		req := httptest.NewRequest(http.MethodPost, "/packages/install", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Actor-ID", testActorID)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.wantCode {
			t.Errorf("%v: expected %d, got %d", tc.err, tc.wantCode, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), tc.wantBody) {
			t.Errorf("%v: expected body to contain %q, got %s", tc.err, tc.wantBody, rec.Body.String())
		}
	}
}

func TestDeactivateEndpointDisabledMapping(t *testing.T) {
	meta := &mockMetadataService{installErr: appsvc.ErrPackageDisabled}
	h := installTestHandler(meta)
	req := httptest.NewRequest(http.MethodPost, "/packages/crm/deactivate", nil)
	req.Header.Set("X-Actor-ID", testActorID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "package_disabled") {
		t.Fatalf("expected 409 package_disabled, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestListInstallationsEndpoint(t *testing.T) {
	meta := &mockMetadataService{
		installRecords: []domainmeta.InstallRecord{
			{ID: "inst-2", Operation: domainmeta.InstallOpUpgrade, Outcome: domainmeta.InstallOutcomeSuccess, CreatedAt: time.Now()},
			{ID: "inst-1", Operation: domainmeta.InstallOpInstall, Outcome: domainmeta.InstallOutcomeSuccess, CreatedAt: time.Now()},
		},
	}
	h := installTestHandler(meta)
	req := httptest.NewRequest(http.MethodGet, "/packages/crm/installations", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "inst-2") || !strings.Contains(rec.Body.String(), "inst-1") {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

func TestRollbackEndpointValidatesBody(t *testing.T) {
	meta := &mockMetadataService{installErr: errors.New("boom")}
	h := installTestHandler(meta)
	req := httptest.NewRequest(http.MethodPost, "/packages/crm/rollback", strings.NewReader(`{"revisionId":"rev-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", testActorID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
}
