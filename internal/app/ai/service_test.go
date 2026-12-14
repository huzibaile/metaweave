package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/ai"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/domain/knowledge"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

type fakeRepository struct {
	actions     map[string]*domain.Definition
	byID        map[string]*domain.Definition
	invocations []*domain.Invocation
	byKey       map[string]*domain.Invocation
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		actions: map[string]*domain.Definition{},
		byID:    map[string]*domain.Definition{},
		byKey:   map[string]*domain.Invocation{},
	}
}

func (r *fakeRepository) CreateAction(_ context.Context, definition *domain.Definition) error {
	if _, ok := r.actions[definition.Name]; ok {
		return domain.ErrAlreadyExists
	}
	copied := *definition
	r.actions[definition.Name] = &copied
	r.byID[definition.ID] = &copied
	return nil
}

func (r *fakeRepository) GetActionByName(_ context.Context, name string) (*domain.Definition, error) {
	return r.actions[name], nil
}

func (r *fakeRepository) ListActions(_ context.Context, limit int) ([]domain.Definition, error) {
	var out []domain.Definition
	for _, action := range r.actions {
		out = append(out, *action)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (r *fakeRepository) CreateInvocation(_ context.Context, invocation *domain.Invocation) error {
	if invocation.IdempotencyKey != "" {
		key := invocation.ActionID + "/" + invocation.IdempotencyKey
		if _, ok := r.byKey[key]; ok {
			return domain.ErrIdempotencyConflict
		}
		r.byKey[key] = invocation
	}
	copied := *invocation
	r.invocations = append(r.invocations, &copied)
	return nil
}

func (r *fakeRepository) GetInvocationByID(_ context.Context, id string) (*domain.Invocation, error) {
	for _, invocation := range r.invocations {
		if invocation.ID == id {
			return invocation, nil
		}
	}
	return nil, nil
}

func (r *fakeRepository) GetInvocationByKey(_ context.Context, actionID, key string) (*domain.Invocation, error) {
	return r.byKey[actionID+"/"+key], nil
}

func (r *fakeRepository) CountInvocationsSince(_ context.Context, actionID string, since time.Time) (int, error) {
	count := 0
	for _, invocation := range r.invocations {
		if invocation.ActionID == actionID && !invocation.CreatedAt.Before(since) {
			count++
		}
	}
	return count, nil
}

type fakeGateway struct {
	calls    int
	response domain.CompletionResponse
	err      error
	sequence []func() (domain.CompletionResponse, error)
	request  domain.CompletionRequest
}

func (g *fakeGateway) Enabled() bool { return true }

func (g *fakeGateway) Complete(_ context.Context, request domain.CompletionRequest) (domain.CompletionResponse, error) {
	g.calls++
	g.request = request
	if len(g.sequence) > 0 {
		next := g.sequence[0]
		g.sequence = g.sequence[1:]
		return next()
	}
	return g.response, g.err
}

type fakePermission struct {
	decision domainperm.Decision
	err      error
	calls    int
}

func (p *fakePermission) Decide(_ context.Context, _, _, _ string) (domainperm.Decision, error) {
	p.calls++
	return p.decision, p.err
}

type fakeAudit struct {
	records []domainaudit.Record
}

func (a *fakeAudit) Write(_ context.Context, record domainaudit.Record) error {
	a.records = append(a.records, record)
	return nil
}

func newTestService(t *testing.T, repo *fakeRepository, gateway *fakeGateway) (*Service, *fakePermission, *fakeAudit) {
	t.Helper()
	permission := &fakePermission{decision: domainperm.Decision{Allowed: true}}
	audit := &fakeAudit{}
	service := NewService(repo, gateway, permission, audit, WithClock(func() time.Time {
		return time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	}))
	return service, permission, audit
}

const testResourceID = "22222222-2222-4222-8222-222222222222"

func testDefinition() domain.Definition {
	return domain.Definition{
		Name:               "ticket.classify",
		Description:        "工单分类",
		PromptVersion:      "v1",
		PromptTemplate:     "请对工单分类",
		Capability:         "classification",
		InputSchema:        map[string]any{"type": "object", "required": []any{"text"}, "properties": map[string]any{"text": map[string]any{"type": "string"}}},
		OutputSchema:       map[string]any{"type": "object", "required": []any{"label"}, "properties": map[string]any{"label": map[string]any{"type": "string"}}},
		Permission:         "ai.invoke",
		ResourceID:         testResourceID,
		DataClassification: domain.DataClassInternal,
		MaxContextTokens:   1024,
		TimeoutMillis:      5000,
		MaxRetries:         1,
		QuotaPerMinute:     10,
		Enabled:            true,
	}
}

func TestRegisterActionDefaultsAndValidation(t *testing.T) {
	repo := newFakeRepository()
	service, _, audit := newTestService(t, repo, &fakeGateway{})

	definition := testDefinition()
	registered, err := service.RegisterAction(context.Background(), definition, "admin")
	if err != nil {
		t.Fatalf("register action: %v", err)
	}
	if registered.ID == "" {
		t.Fatal("expected generated id")
	}
	if registered.ResourceID != testResourceID {
		t.Fatalf("expected resource id %s, got %q", testResourceID, registered.ResourceID)
	}
	if len(audit.records) != 1 || audit.records[0].Effect != domainaudit.EffectAllow {
		t.Fatalf("expected allow audit record, got %#v", audit.records)
	}

	invalid := testDefinition()
	invalid.Name = "BAD NAME"
	if _, err := service.RegisterAction(context.Background(), invalid, "admin"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected invalid input for bad name, got %v", err)
	}

	invalidSchema := testDefinition()
	invalidSchema.Name = "ticket.broken"
	invalidSchema.OutputSchema = map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"$ref": "#/x"}}}
	if _, err := service.RegisterAction(context.Background(), invalidSchema, "admin"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected invalid input for unsupported schema, got %v", err)
	}

	missingResource := testDefinition()
	missingResource.Name = "ticket.unbound"
	missingResource.ResourceID = ""
	if _, err := service.RegisterAction(context.Background(), missingResource, "admin"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected invalid input for missing resource, got %v", err)
	}

	invalidClass := testDefinition()
	invalidClass.Name = "ticket.secret"
	invalidClass.DataClassification = "secret"
	if _, err := service.RegisterAction(context.Background(), invalidClass, "admin"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected invalid input for unknown classification, got %v", err)
	}
}

func TestInvokeSuccessPersistsInvocationAndAudit(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{response: domain.CompletionResponse{
		Text:         `{"label":"network"}`,
		JSON:         map[string]any{"label": "network"},
		Provider:     "openai",
		Model:        "gpt-4o-mini",
		InputTokens:  20,
		OutputTokens: 5,
	}}
	service, permission, audit := newTestService(t, repo, gateway)
	if _, err := service.RegisterAction(context.Background(), testDefinition(), "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	invocation, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": "无法上网"}, false)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if invocation.Status != domain.StatusSucceeded {
		t.Fatalf("expected succeeded, got %s (%s)", invocation.Status, invocation.Error)
	}
	if invocation.Output["label"] != "network" {
		t.Fatalf("unexpected output: %#v", invocation.Output)
	}
	if permission.calls != 1 {
		t.Fatalf("expected one permission decision, got %d", permission.calls)
	}
	if len(repo.invocations) != 1 {
		t.Fatalf("expected one persisted invocation, got %d", len(repo.invocations))
	}
	if gateway.request.System == "" || gateway.request.ExpectJSON != true {
		t.Fatalf("unexpected gateway request: %#v", gateway.request)
	}
	if len(audit.records) != 2 || audit.records[1].Action != "ai.invoke" {
		t.Fatalf("expected invoke audit, got %#v", audit.records)
	}
}

func TestInvokeRejectsInvalidInputBeforeGateway(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{}
	service, _, _ := newTestService(t, repo, gateway)
	if _, err := service.RegisterAction(context.Background(), testDefinition(), "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	_, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": 42}, false)
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if gateway.calls != 0 {
		t.Fatalf("gateway must not be called, got %d calls", gateway.calls)
	}
	if len(repo.invocations) != 0 {
		t.Fatalf("failed validation must not persist invocation")
	}
}

func TestInvokePermissionDeniedAndConfirmation(t *testing.T) {
	repo := newFakeRepository()
	service, permission, audit := newTestService(t, repo, &fakeGateway{})
	definition := testDefinition()
	definition.RequiresConfirmation = true
	if _, err := service.RegisterAction(context.Background(), definition, "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	permission.decision = domainperm.Decision{Allowed: false, Reason: "no grant"}
	if _, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": "x"}, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if audit.records[len(audit.records)-1].Effect != domainaudit.EffectDeny {
		t.Fatalf("expected deny audit")
	}

	permission.decision = domainperm.Decision{Allowed: true}
	if _, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": "x"}, false); !errors.Is(err, domain.ErrConfirmationRequired) {
		t.Fatalf("expected confirmation required, got %v", err)
	}
}

func TestInvokeQuotaEnforced(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{response: domain.CompletionResponse{Text: `{"label":"a"}`, JSON: map[string]any{"label": "a"}}}
	service, _, _ := newTestService(t, repo, gateway)
	definition := testDefinition()
	definition.QuotaPerMinute = 1
	if _, err := service.RegisterAction(context.Background(), definition, "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	if _, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": "x"}, false); err != nil {
		t.Fatalf("first invoke: %v", err)
	}
	_, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": "y"}, false)
	if !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("expected quota exceeded, got %v", err)
	}
	if gateway.calls != 1 {
		t.Fatalf("quota hit must not call gateway, got %d", gateway.calls)
	}
}

func TestInvokeIdempotencyReplaysExistingInvocation(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{response: domain.CompletionResponse{Text: `{"label":"a"}`, JSON: map[string]any{"label": "a"}}}
	service, _, _ := newTestService(t, repo, gateway)
	if _, err := service.RegisterAction(context.Background(), testDefinition(), "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	first, err := service.Invoke(context.Background(), "ticket.classify", "key-1", "user-1", map[string]any{"text": "x"}, false)
	if err != nil {
		t.Fatalf("first invoke: %v", err)
	}
	second, err := service.Invoke(context.Background(), "ticket.classify", "key-1", "user-1", map[string]any{"text": "x"}, false)
	if err != nil {
		t.Fatalf("second invoke: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected replayed invocation %s, got %s", first.ID, second.ID)
	}
	if gateway.calls != 1 {
		t.Fatalf("expected one model call, got %d", gateway.calls)
	}
}

func TestInvokeDegradedOnUnavailable(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{err: domain.ErrUnavailable}
	service, _, audit := newTestService(t, repo, gateway)
	if _, err := service.RegisterAction(context.Background(), testDefinition(), "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	invocation, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": "x"}, false)
	if err != nil {
		t.Fatalf("degraded invoke must not error: %v", err)
	}
	if invocation.Status != domain.StatusDegraded || !invocation.Degraded {
		t.Fatalf("expected degraded invocation, got %#v", invocation)
	}
	if len(repo.invocations) != 1 {
		t.Fatalf("expected degraded invocation to persist")
	}
	if audit.records[len(audit.records)-1].Effect != domainaudit.EffectError {
		t.Fatalf("expected error audit")
	}
}

func TestInvokeClassificationDeniedIsForbidden(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{err: domain.ErrClassificationDenied}
	service, _, _ := newTestService(t, repo, gateway)
	if _, err := service.RegisterAction(context.Background(), testDefinition(), "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	_, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": "x"}, false)
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if len(repo.invocations) != 1 || repo.invocations[0].Status != domain.StatusDenied {
		t.Fatalf("expected denied invocation persisted, got %#v", repo.invocations)
	}
}

func TestInvokeRepairsInvalidOutputOnce(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{sequence: []func() (domain.CompletionResponse, error){
		func() (domain.CompletionResponse, error) {
			return domain.CompletionResponse{Text: `{"label": 1}`, JSON: map[string]any{"label": 1}}, nil
		},
		func() (domain.CompletionResponse, error) {
			return domain.CompletionResponse{Text: `{"label": "ok"}`, JSON: map[string]any{"label": "ok"}}, nil
		},
	}}
	service, _, _ := newTestService(t, repo, gateway)
	if _, err := service.RegisterAction(context.Background(), testDefinition(), "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	invocation, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": "x"}, false)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if invocation.Status != domain.StatusSucceeded || gateway.calls != 2 {
		t.Fatalf("expected repaired success after 2 calls, got status=%s calls=%d", invocation.Status, gateway.calls)
	}
}

func TestInvokeFailsWhenOutputStillInvalid(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{response: domain.CompletionResponse{Text: `{"label": 1}`, JSON: map[string]any{"label": 1}}}
	service, _, _ := newTestService(t, repo, gateway)
	if _, err := service.RegisterAction(context.Background(), testDefinition(), "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	invocation, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": "x"}, false)
	if !errors.Is(err, domain.ErrOutputInvalid) {
		t.Fatalf("expected output invalid, got %v", err)
	}
	if invocation == nil || invocation.Status != domain.StatusFailed {
		t.Fatalf("expected failed invocation, got %#v", invocation)
	}
}

func TestInvokeRejectsDisabledAndMissingAction(t *testing.T) {
	repo := newFakeRepository()
	service, _, _ := newTestService(t, repo, &fakeGateway{})
	definition := testDefinition()
	definition.Enabled = false
	if _, err := service.RegisterAction(context.Background(), definition, "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	if _, err := service.Invoke(context.Background(), "ticket.classify", "", "user-1", map[string]any{"text": "x"}, false); !errors.Is(err, domain.ErrDisabled) {
		t.Fatalf("expected disabled, got %v", err)
	}
	if _, err := service.Invoke(context.Background(), "missing", "", "user-1", map[string]any{"text": "x"}, false); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

type fakeRetriever struct {
	passages  []knowledge.Passage
	err       error
	principal string
	resource  string
	query     string
	calls     int
}

func (r *fakeRetriever) Retrieve(_ context.Context, principalID, resourceID, query string, _ int) ([]knowledge.Passage, error) {
	r.calls++
	r.principal, r.resource, r.query = principalID, resourceID, query
	return r.passages, r.err
}

func TestInvokeInjectsKnowledgeContextAndCitations(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{response: domain.CompletionResponse{JSON: map[string]any{"label": "硬件"}, Provider: "p", Model: "m"}}
	permission := &fakePermission{decision: domainperm.Decision{Allowed: true}}
	retriever := &fakeRetriever{passages: []knowledge.Passage{{DocumentID: "doc-1", Content: "打印机卡纸请检查纸盒", Score: 0.9}}}
	service := NewService(repo, gateway, permission, &fakeAudit{}, WithRetriever(retriever))
	definition := testDefinition()
	definition.Tools = []string{"knowledge"}
	if _, err := service.RegisterAction(context.Background(), definition, "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}

	invocation, err := service.Invoke(context.Background(), definition.Name, "key-1", "alice", map[string]any{"text": "打印机"}, false)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if retriever.calls != 1 || retriever.principal != "alice" || retriever.resource != testResourceID {
		t.Fatalf("unexpected retriever call: %+v", retriever)
	}
	if !strings.Contains(gateway.request.System, "打印机卡纸请检查纸盒") {
		t.Fatalf("knowledge not injected into system prompt: %s", gateway.request.System)
	}
	if len(invocation.Citations) != 1 || invocation.Citations[0] != "doc-1" {
		t.Fatalf("unexpected citations: %+v", invocation.Citations)
	}
}

func TestInvokeStopsWhenKnowledgeRetrievalForbidden(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{response: domain.CompletionResponse{JSON: map[string]any{"label": "x"}}}
	permission := &fakePermission{decision: domainperm.Decision{Allowed: true}}
	retriever := &fakeRetriever{err: knowledge.ErrForbidden}
	service := NewService(repo, gateway, permission, &fakeAudit{}, WithRetriever(retriever))
	definition := testDefinition()
	definition.Tools = []string{"knowledge"}
	if _, err := service.RegisterAction(context.Background(), definition, "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := service.Invoke(context.Background(), definition.Name, "", "alice", map[string]any{"text": "x"}, false); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if gateway.calls != 0 {
		t.Fatal("gateway must not be called when retrieval is forbidden")
	}
}

func TestRegisterActionRejectsUnknownTool(t *testing.T) {
	service, _, _ := newTestService(t, newFakeRepository(), &fakeGateway{})
	definition := testDefinition()
	definition.Tools = []string{"shell"}
	if _, err := service.RegisterAction(context.Background(), definition, "admin"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected invalid input, got %v", err)
	}
}
