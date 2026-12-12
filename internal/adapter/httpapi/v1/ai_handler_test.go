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

type mockAIService struct {
	registered *domainai.Definition
	actions    []domainai.Definition
	invocation *domainai.Invocation
	invokeErr  error
	getErr     error
	invokeArgs struct {
		name           string
		idempotencyKey string
		principal      string
		input          map[string]any
		confirmed      bool
	}
}

func (m *mockAIService) RegisterAction(_ context.Context, definition domainai.Definition, _ string) (*domainai.Definition, error) {
	definition.ID = "ai-1"
	m.registered = &definition
	return &definition, nil
}

func (m *mockAIService) GetAction(_ context.Context, name string) (*domainai.Definition, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	return &domainai.Definition{ID: "ai-1", Name: name}, nil
}

func (m *mockAIService) ListActions(_ context.Context, _ int) ([]domainai.Definition, error) {
	return m.actions, nil
}

func (m *mockAIService) Invoke(_ context.Context, name, idempotencyKey, principalID string, input map[string]any, confirmed bool) (*domainai.Invocation, error) {
	m.invokeArgs.name = name
	m.invokeArgs.idempotencyKey = idempotencyKey
	m.invokeArgs.principal = principalID
	m.invokeArgs.input = input
	m.invokeArgs.confirmed = confirmed
	if m.invokeErr != nil {
		return nil, m.invokeErr
	}
	return m.invocation, nil
}

func (m *mockAIService) GetInvocation(_ context.Context, invocationID string) (*domainai.Invocation, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	return &domainai.Invocation{ID: invocationID}, nil
}

func TestRegisterAIActionAppliesDefaults(t *testing.T) {
	mock := &mockAIService{}
	handler := NewHandler(Services{AI: mock})
	body := `{
		"name":"ticket.classify",
		"promptVersion":"v1",
		"promptTemplate":"分类工单",
		"capability":"classification",
		"permission":"ai.invoke",
		"resourceId":"22222222-2222-4222-8222-222222222222",
		"inputSchema":{"type":"object"},
		"outputSchema":{"type":"object"}
	}`
	req := httptest.NewRequest(http.MethodPost, "/ai/actions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", testActorID)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if mock.registered == nil {
		t.Fatal("expected service invocation")
	}
	if !mock.registered.Enabled {
		t.Fatal("enabled must default to true")
	}
	if mock.registered.MaxRetries != 1 {
		t.Fatalf("maxRetries must default to 1, got %d", mock.registered.MaxRetries)
	}
	if mock.registered.ResourceID != "22222222-2222-4222-8222-222222222222" {
		t.Fatalf("unexpected resource id: %q", mock.registered.ResourceID)
	}
}

func TestRegisterAIActionRequiresActor(t *testing.T) {
	handler := NewHandler(Services{AI: &mockAIService{}})
	req := httptest.NewRequest(http.MethodPost, "/ai/actions", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestInvokeAIActionForwardsRequest(t *testing.T) {
	mock := &mockAIService{invocation: &domainai.Invocation{ID: "inv-1", Status: domainai.StatusSucceeded}}
	handler := NewHandler(Services{AI: mock})
	req := httptest.NewRequest(http.MethodPost, "/ai/actions/ticket.classify/invoke",
		strings.NewReader(`{"input":{"text":"无法上网"},"confirmed":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", testActorID)
	req.Header.Set("Idempotency-Key", "key-1")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if mock.invokeArgs.name != "ticket.classify" || mock.invokeArgs.idempotencyKey != "key-1" {
		t.Fatalf("unexpected invoke args: %#v", mock.invokeArgs)
	}
	if mock.invokeArgs.principal != testActorID || !mock.invokeArgs.confirmed {
		t.Fatalf("unexpected principal/confirmed: %#v", mock.invokeArgs)
	}
	var response domainai.Invocation
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.ID != "inv-1" {
		t.Fatalf("unexpected invocation id: %s", response.ID)
	}
}

func TestInvokeAIActionErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
	}{
		{"quota", domainai.ErrQuotaExceeded, http.StatusTooManyRequests},
		{"forbidden", domainai.ErrForbidden, http.StatusForbidden},
		{"confirmation", domainai.ErrConfirmationRequired, http.StatusConflict},
		{"output", domainai.ErrOutputInvalid, http.StatusBadGateway},
		{"missing", domainai.ErrNotFound, http.StatusNotFound},
		{"invalid input", domainai.ErrInvalidInput, http.StatusBadRequest},
		{"unavailable", domainai.ErrUnavailable, http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockAIService{invokeErr: tc.err}
			handler := NewHandler(Services{AI: mock})
			req := httptest.NewRequest(http.MethodPost, "/ai/actions/x/invoke",
				strings.NewReader(`{"input":{}}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Actor-ID", testActorID)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != tc.status {
				t.Fatalf("expected %d, got %d: %s", tc.status, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestAIActionHandlersWithoutService(t *testing.T) {
	handler := NewHandler(Services{})
	req := httptest.NewRequest(http.MethodGet, "/ai/actions", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rec.Code)
	}
}

func TestListAIActionsReturnsEmptyArray(t *testing.T) {
	handler := NewHandler(Services{AI: &mockAIService{}})
	req := httptest.NewRequest(http.MethodGet, "/ai/actions", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var response struct {
		Actions []domainai.Definition `json:"actions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if response.Actions == nil {
		t.Fatal("actions must be an empty array, not null")
	}
}

func TestGetAIInvocationNotFound(t *testing.T) {
	handler := NewHandler(Services{AI: &mockAIService{getErr: domainai.ErrInvocationNotFound}})
	req := httptest.NewRequest(http.MethodGet, "/ai/invocations/missing", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}
