package v1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appswf "github.com/huzibaile/metaweave/internal/app/workflow"
	domainwf "github.com/huzibaile/metaweave/internal/domain/workflow"
)

const testActorID = "11111111-1111-1111-1111-111111111111"

type mockWorkflowService struct {
	def       *domainwf.Definition
	instance  *domainwf.Instance
	history   *domainwf.History
	items     []domainwf.History
	err       error
	lastActor string
	lastKey   string
	tasks     []domainwf.Task
	escalated int
}

func (m *mockWorkflowService) RegisterDefinition(ctx context.Context, def domainwf.Definition, actor string) (*domainwf.Definition, error) {
	m.lastActor = actor
	if m.err != nil {
		return nil, m.err
	}
	if m.def != nil {
		return m.def, nil
	}
	return &def, nil
}

func (m *mockWorkflowService) Start(ctx context.Context, workflowID, documentID, actor string) (*domainwf.Instance, error) {
	m.lastActor = actor
	return m.instance, m.err
}

func (m *mockWorkflowService) Transition(ctx context.Context, instanceID, action, actor, idempotencyKey string) (*domainwf.Instance, *domainwf.History, error) {
	m.lastActor = actor
	m.lastKey = idempotencyKey
	return m.instance, m.history, m.err
}

func (m *mockWorkflowService) GetInstance(ctx context.Context, instanceID string) (*domainwf.Instance, error) {
	return m.instance, m.err
}

func (m *mockWorkflowService) History(ctx context.Context, instanceID string) ([]domainwf.History, error) {
	return m.items, m.err
}

func (m *mockWorkflowService) ListMyTasks(ctx context.Context, principalID string, limit int) ([]domainwf.Task, error) {
	m.lastActor = principalID
	return m.tasks, m.err
}

func (m *mockWorkflowService) EscalateOverdue(ctx context.Context, limit int) (int, error) {
	return m.escalated, m.err
}

func (m *mockWorkflowService) ListDefinitionsByResource(ctx context.Context, resourceID string) ([]domainwf.Definition, error) {
	if m.err != nil {
		return nil, m.err
	}
	if m.def == nil {
		return nil, nil
	}
	return []domainwf.Definition{*m.def}, nil
}

func newWorkflowTestHandler(svc *mockWorkflowService) http.Handler {
	return NewHandler(Services{
		Metadata:   &mockMetadataService{},
		Permission: &mockPermissionService{},
		Actions:    &mockActionService{},
		Workflows:  svc,
	})
}

func TestRegisterWorkflowEndpoint(t *testing.T) {
	svc := &mockWorkflowService{def: &domainwf.Definition{ID: "wf-1", LogicalID: "article", InitialState: "draft"}}
	handler := newWorkflowTestHandler(svc)

	body := `{
		"resourceId":"res-1",
		"logicalId":"article",
		"name":"Article approval",
		"initialState":"draft",
		"states":[{"code":"draft","name":"Draft"},{"code":"review","name":"In review"},{"code":"approved","name":"Approved","final":true}],
		"transitions":[{"action":"submit","from":"draft","to":"review","permission":"article.submit"}]
	}`
	req := httptest.NewRequest(http.MethodPost, "/workflows", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", "admin")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	if svc.lastActor != "admin" {
		t.Fatalf("expected actor admin, got %q", svc.lastActor)
	}
}

func TestTransitionWorkflowEndpoint(t *testing.T) {
	svc := &mockWorkflowService{
		instance: &domainwf.Instance{ID: "inst-1", CurrentState: "review", Version: 2},
		history:  &domainwf.History{ID: "h-1", Action: "approve"},
	}
	handler := newWorkflowTestHandler(svc)

	req := httptest.NewRequest(http.MethodPost, "/workflows/instances/inst-1/transitions", strings.NewReader(`{"action":"approve"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "key-1")
	req.Header.Set("X-Actor-ID", testActorID)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	if svc.lastKey != "key-1" {
		t.Fatalf("expected idempotency key forwarded, got %q", svc.lastKey)
	}
	if !strings.Contains(rr.Body.String(), `"currentState":"review"`) {
		t.Fatalf("unexpected body: %s", rr.Body.String())
	}
}

func TestTransitionWorkflowErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code int
	}{
		{"invalid transition", domainwf.ErrInvalidTransition, http.StatusConflict},
		{"concurrent update", domainwf.ErrConcurrentUpdate, http.StatusConflict},
		{"forbidden", appswf.ErrForbidden, http.StatusForbidden},
		{"not found", domainwf.ErrInstanceNotFound, http.StatusNotFound},
		{"not signer", domainwf.ErrNotSigner, http.StatusForbidden},
		{"already signed", domainwf.ErrAlreadySigned, http.StatusConflict},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := newWorkflowTestHandler(&mockWorkflowService{err: tc.err})
			req := httptest.NewRequest(http.MethodPost, "/workflows/instances/inst-1/transitions", strings.NewReader(`{"action":"approve"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Actor-ID", testActorID)
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code != tc.code {
				t.Fatalf("expected %d, got %d: %s", tc.code, rr.Code, rr.Body.String())
			}
		})
	}
}

func TestTransitionWorkflowRequiresActor(t *testing.T) {
	handler := newWorkflowTestHandler(&mockWorkflowService{})
	req := httptest.NewRequest(http.MethodPost, "/workflows/instances/inst-1/transitions", strings.NewReader(`{"action":"approve"}`))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "invalid_actor") {
		t.Fatalf("unexpected body: %s", rr.Body.String())
	}
}

func TestStartWorkflowRequiresActor(t *testing.T) {
	handler := newWorkflowTestHandler(&mockWorkflowService{instance: &domainwf.Instance{ID: "inst-1"}})
	req := httptest.NewRequest(http.MethodPost, "/workflows/wf-1/instances", strings.NewReader(`{"documentId":"doc-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", "not-a-uuid")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
}

func TestListWorkflowTasksEndpoint(t *testing.T) {
	svc := &mockWorkflowService{tasks: []domainwf.Task{{ID: "task-1", State: "review"}}}
	handler := newWorkflowTestHandler(svc)
	req := httptest.NewRequest(http.MethodGet, "/workflow-tasks", nil)
	req.Header.Set("X-Actor-ID", testActorID)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if svc.lastActor != testActorID {
		t.Fatalf("actor = %q", svc.lastActor)
	}
	if !strings.Contains(rec.Body.String(), "task-1") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestEscalateWorkflowTasksRequiresOperationsToken(t *testing.T) {
	svc := &mockWorkflowService{escalated: 2}
	handler := NewHandler(Services{
		Metadata:   &mockMetadataService{},
		Permission: &mockPermissionService{},
		Actions:    &mockActionService{},
		Workflows:  svc,
	})
	req := httptest.NewRequest(http.MethodPost, "/workflow-tasks/escalate", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}

	handler = NewHandler(Services{
		Metadata:   &mockMetadataService{},
		Permission: &mockPermissionService{},
		Actions:    &mockActionService{},
		Workflows:  svc,
	}, WithOperationsToken("ops-test"))
	req = httptest.NewRequest(http.MethodPost, "/workflow-tasks/escalate", nil)
	req.Header.Set("X-Operations-Token", "ops-test")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}
