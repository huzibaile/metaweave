package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
)

type mockAIDesignService struct {
	draft        *domainai.DesignDraft
	generateErr  error
	decideErr    error
	applyErr     error
	lastActor    string
	lastApprove  bool
	lastComment  string
	lastHash     string
	appliedActor string
}

func (m *mockAIDesignService) GenerateDraft(_ context.Context, namespace, prompt, actor string) (*domainai.DesignDraft, error) {
	m.lastActor = actor
	if m.generateErr != nil {
		return nil, m.generateErr
	}
	if m.draft != nil {
		return m.draft, nil
	}
	return &domainai.DesignDraft{ID: "draft-1", Namespace: namespace, Prompt: prompt, Status: domainai.DesignDraftPending}, nil
}

func (m *mockAIDesignService) GetDraft(context.Context, string) (*domainai.DesignDraft, error) {
	if m.generateErr != nil {
		return nil, m.generateErr
	}
	if m.draft == nil {
		return nil, domainai.ErrDesignNotFound
	}
	return m.draft, nil
}

func (m *mockAIDesignService) DecideDraft(_ context.Context, _ string, actor string, approve bool, comment, hash string) (*domainai.DesignDraft, error) {
	m.lastActor, m.lastApprove, m.lastComment, m.lastHash = actor, approve, comment, hash
	if m.decideErr != nil {
		return nil, m.decideErr
	}
	return &domainai.DesignDraft{ID: "draft-1", Status: domainai.DesignDraftApproved}, nil
}

func (m *mockAIDesignService) ApplyDraft(_ context.Context, _ string, actor string) (*domainai.DesignDraft, error) {
	m.appliedActor = actor
	if m.applyErr != nil {
		return nil, m.applyErr
	}
	return &domainai.DesignDraft{ID: "draft-1", Status: domainai.DesignDraftApplied}, nil
}

const testActor = "11111111-1111-4111-8111-111111111111"

func designRequest(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/ai/design-drafts", strings.NewReader(body))
	request.Header.Set("X-Actor-ID", testActor)
	recorder := httptest.NewRecorder()
	return recorder
}

func TestCreateDesignDraft(t *testing.T) {
	mock := &mockAIDesignService{}
	handler := NewHandler(Services{AIDesign: mock})
	req := httptest.NewRequest(http.MethodPost, "/ai/design-drafts", strings.NewReader(`{"namespace":"demo","prompt":"build an invoice app"}`))
	req.Header.Set("X-Actor-ID", testActor)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body)
	}
	if mock.lastActor != testActor {
		t.Fatalf("actor = %q", mock.lastActor)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["id"] != "draft-1" || body["status"] != "pending" {
		t.Fatalf("body = %v", body)
	}
}

func TestCreateDesignDraftValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code int
	}{
		{"invalid input", domainai.ErrInvalidInput, http.StatusBadRequest},
		{"no route", domainai.ErrNoRoute, http.StatusServiceUnavailable},
		{"timeout", domainai.ErrTimeout, http.StatusGatewayTimeout},
		{"unavailable", domainai.ErrUnavailable, http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := NewHandler(Services{AIDesign: &mockAIDesignService{generateErr: tc.err}})
			req := httptest.NewRequest(http.MethodPost, "/ai/design-drafts", strings.NewReader(`{"namespace":"demo","prompt":"p"}`))
			req.Header.Set("X-Actor-ID", testActor)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.code {
				t.Fatalf("status = %d, want %d body=%s", rec.Code, tc.code, rec.Body)
			}
		})
	}
}

func TestCreateDesignDraftRequiresActor(t *testing.T) {
	handler := NewHandler(Services{AIDesign: &mockAIDesignService{}})
	req := httptest.NewRequest(http.MethodPost, "/ai/design-drafts", strings.NewReader(`{"namespace":"demo","prompt":"p"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestDecideDesignDraftMapsFourEyesConflict(t *testing.T) {
	mock := &mockAIDesignService{decideErr: domainai.ErrDesignForbidden}
	handler := NewHandler(Services{AIDesign: mock})
	req := httptest.NewRequest(http.MethodPost, "/ai/design-drafts/draft-1/decision",
		strings.NewReader(`{"approve":true,"comment":"ok","proposalHash":"abc"}`))
	req.Header.Set("X-Actor-ID", testActor)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body)
	}
	if mock.lastActor != testActor || !mock.lastApprove || mock.lastHash != "abc" {
		t.Fatalf("args = %+v", mock)
	}
}

func TestApplyDesignDraftConflict(t *testing.T) {
	handler := NewHandler(Services{AIDesign: &mockAIDesignService{applyErr: domainai.ErrDesignConflict}})
	req := httptest.NewRequest(http.MethodPost, "/ai/design-drafts/draft-1/apply", nil)
	req.Header.Set("X-Actor-ID", testActor)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body)
	}
}

func TestGetDesignDraftNotFound(t *testing.T) {
	handler := NewHandler(Services{AIDesign: &mockAIDesignService{}})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ai/design-drafts/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestDesignDraftUnavailableWithoutService(t *testing.T) {
	handler := NewHandler(Services{})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ai/design-drafts/x", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestDecideDesignDraftRequiresApproveFlag(t *testing.T) {
	handler := NewHandler(Services{AIDesign: &mockAIDesignService{}})
	req := httptest.NewRequest(http.MethodPost, "/ai/design-drafts/draft-1/decision", strings.NewReader(`{"comment":"ok"}`))
	req.Header.Set("X-Actor-ID", testActor)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body)
	}
}
