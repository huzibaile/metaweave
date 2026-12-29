package action

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/action"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

type fakeRepo struct {
	actions            map[string]*domain.Action
	executions         map[string]*domain.Execution
	events             []domain.Event
	createExecutionErr error
	swept              int
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		actions:    map[string]*domain.Action{},
		executions: map[string]*domain.Execution{},
	}
}

func (r *fakeRepo) CreateAction(ctx context.Context, a *domain.Action) error {
	r.actions[a.Name] = a
	return nil
}

func (r *fakeRepo) GetActionByName(ctx context.Context, name string) (*domain.Action, error) {
	return r.actions[name], nil
}

// ListActions 按名称排序返回全部动作；resourceID 非空时按资源过滤。
func (r *fakeRepo) ListActions(ctx context.Context, resourceID string) ([]domain.Action, error) {
	names := make([]string, 0, len(r.actions))
	for name := range r.actions {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]domain.Action, 0, len(names))
	for _, name := range names {
		a := r.actions[name]
		if a == nil {
			continue
		}
		if resourceID != "" && a.ResourceID != resourceID {
			continue
		}
		out = append(out, *a)
	}
	return out, nil
}

func (r *fakeRepo) CreateExecution(ctx context.Context, e *domain.Execution) error {
	if r.createExecutionErr != nil {
		return r.createExecutionErr
	}
	if e.IdempotencyKey != "" {
		key := e.ActionID + "|" + e.IdempotencyKey
		if _, ok := r.executions[key]; ok {
			return domain.ErrIdempotencyConflict
		}
	}
	cp := *e
	r.executions[e.ActionID+"|"+e.IdempotencyKey] = &cp
	return nil
}

func (r *fakeRepo) GetExecutionByKey(ctx context.Context, actionID, idempotencyKey string) (*domain.Execution, error) {
	return r.executions[actionID+"|"+idempotencyKey], nil
}

func (r *fakeRepo) CompleteExecution(ctx context.Context, e *domain.Execution) error {
	r.executions[e.ActionID+"|"+e.IdempotencyKey] = e
	return nil
}

func (r *fakeRepo) AppendEvent(ctx context.Context, e *domain.Event) error {
	r.events = append(r.events, *e)
	return nil
}

func (r *fakeRepo) ListUnpublished(ctx context.Context, limit int) ([]domain.Event, error) {
	var out []domain.Event
	for _, e := range r.events {
		if e.PublishedAt == nil && e.DeadLetteredAt == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

func (r *fakeRepo) ClaimUnpublished(ctx context.Context, limit int, worker string, lease time.Duration, maxAttempts int) ([]domain.Event, error) {
	var out []domain.Event
	for _, e := range r.events {
		if e.PublishedAt == nil && e.DeadLetteredAt == nil && e.Attempts < maxAttempts && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

func (r *fakeRepo) MarkPublished(ctx context.Context, id, worker string, at time.Time) error {
	for i := range r.events {
		if r.events[i].ID == id {
			r.events[i].PublishedAt = &at
		}
	}
	return nil
}

func (r *fakeRepo) MarkAttempt(ctx context.Context, id, worker string) error {
	for i := range r.events {
		if r.events[i].ID == id {
			r.events[i].Attempts++
		}
	}
	return nil
}

func (r *fakeRepo) SweepDeadLettered(ctx context.Context, maxAttempts int) (int, error) {
	now := time.Now()
	count := 0
	for i := range r.events {
		if r.events[i].PublishedAt == nil && r.events[i].DeadLetteredAt == nil && r.events[i].Attempts >= maxAttempts {
			r.events[i].DeadLetteredAt = &now
			count++
		}
	}
	r.swept += count
	return count, nil
}

func (r *fakeRepo) ListDeadLettered(ctx context.Context, limit int) ([]domain.Event, error) {
	var out []domain.Event
	for _, e := range r.events {
		if e.DeadLetteredAt != nil && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

func (r *fakeRepo) ReplayDeadLettered(ctx context.Context, id string) (bool, error) {
	for i := range r.events {
		if r.events[i].ID == id && r.events[i].DeadLetteredAt != nil && r.events[i].PublishedAt == nil {
			r.events[i].DeadLetteredAt = nil
			r.events[i].Attempts = 0
			return true, nil
		}
	}
	return false, nil
}

type fakePermission struct{ allowed bool }

func (f *fakePermission) Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error) {
	return domainperm.Decision{Allowed: f.allowed}, nil
}

type fakeDocuments struct {
	created int
	updated int
	deleted int
	err     error
	block   bool
}

func (f *fakeDocuments) Create(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.CreateInput) (*domaindoc.Record, error) {
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.err != nil {
		return nil, f.err
	}
	f.created++
	return &domaindoc.Record{ID: "rec-1", Version: 1, Data: input.Data}, nil
}

func (f *fakeDocuments) Update(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.UpdateInput) (*domaindoc.Record, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.updated++
	return &domaindoc.Record{ID: input.ID, Version: input.Version + 1, Data: input.Data}, nil
}

func (f *fakeDocuments) Delete(ctx context.Context, table *domaindoc.ResourceTable, id, actor string) error {
	if f.err != nil {
		return f.err
	}
	f.deleted++
	return nil
}

type fakeSchema struct{ table *domaindoc.ResourceTable }

func (f *fakeSchema) GetTable(ctx context.Context, resourceID, revisionID string) (*domaindoc.ResourceTable, error) {
	return f.table, nil
}
func (f *fakeSchema) CreateTable(ctx context.Context, table *domaindoc.ResourceTable) error {
	return nil
}
func (f *fakeSchema) CreateColumn(ctx context.Context, column *domaindoc.TableColumn) error {
	return nil
}
func (f *fakeSchema) ListColumns(ctx context.Context, resourceTableID string) ([]domaindoc.TableColumn, error) {
	return nil, nil
}

func (f *fakeSchema) CreateTableRelation(ctx context.Context, relation *domaindoc.TableRelation) error {
	return nil
}

func (f *fakeSchema) ListParentTables(ctx context.Context, childTableName string) ([]domaindoc.ResourceTable, error) {
	return nil, nil
}

func (f *fakeSchema) ListReferencesTo(ctx context.Context, targetResourceID string) ([]domaindoc.ReferenceColumn, error) {
	return nil, nil
}

type fakeAudit struct{ records []domainaudit.Record }

func (f *fakeAudit) Write(ctx context.Context, record domainaudit.Record) error {
	f.records = append(f.records, record)
	return nil
}

func TestExecuteTimesOutBlockedAction(t *testing.T) {
	repo := newFakeRepo()
	seedAction(t, repo, domain.KindDocumentCreate)
	audit := &fakeAudit{}
	docs := &fakeDocuments{block: true}
	svc := NewService(repo, nil, &fakePermission{allowed: true}, docs, &fakeSchema{table: &domaindoc.ResourceTable{ID: "tbl-1", TableName: "mw_doc_x"}}, audit, WithTimeout(20*time.Millisecond))
	svc.runInTx = func(ctx context.Context, fn func(ctx context.Context) error) error { return fn(ctx) }

	_, err := svc.Execute(context.Background(), "article.create", "", "user-1", map[string]any{"data": map[string]any{"title": "x"}})
	if !errors.Is(err, ErrActionTimeout) {
		t.Fatalf("expected ErrActionTimeout, got %v", err)
	}
	if len(repo.events) != 0 {
		t.Fatalf("timed-out action must not enqueue outbox events, got %d", len(repo.events))
	}
	if len(audit.records) == 0 || audit.records[len(audit.records)-1].Effect != "timeout" {
		t.Fatalf("expected timeout audit record, got %+v", audit.records)
	}
}

func newTestService(repo *fakeRepo, perm *fakePermission, docs *fakeDocuments, audit *fakeAudit) *Service {
	s := NewService(repo, nil, perm, docs, &fakeSchema{table: &domaindoc.ResourceTable{ID: "tbl-1", TableName: "mw_doc_x"}}, audit)
	s.runInTx = func(ctx context.Context, fn func(ctx context.Context) error) error { return fn(ctx) }
	return s
}

func seedAction(t *testing.T, repo *fakeRepo, kind domain.Kind) {
	t.Helper()
	a := &domain.Action{
		ID:         "action-1",
		Name:       "article.create",
		Kind:       kind,
		ResourceID: "res-1",
		Permission: "create",
		Enabled:    true,
	}
	repo.actions[a.Name] = a
}

func TestExecuteForbidden(t *testing.T) {
	repo := newFakeRepo()
	seedAction(t, repo, domain.KindDocumentCreate)
	perm := &fakePermission{allowed: false}
	docs := &fakeDocuments{}
	audit := &fakeAudit{}
	svc := newTestService(repo, perm, docs, audit)

	_, err := svc.Execute(context.Background(), "article.create", "key-1", "user-1", map[string]any{"data": map[string]any{"title": "x"}})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
	if docs.created != 0 {
		t.Fatalf("expected no document created, got %d", docs.created)
	}
	if len(repo.events) != 0 {
		t.Fatalf("expected no outbox events, got %d", len(repo.events))
	}
	if len(audit.records) != 1 || audit.records[0].Effect != "deny" {
		t.Fatalf("expected one deny audit record, got %+v", audit.records)
	}
}

func TestExecuteCreateSuccess(t *testing.T) {
	repo := newFakeRepo()
	seedAction(t, repo, domain.KindDocumentCreate)
	perm := &fakePermission{allowed: true}
	docs := &fakeDocuments{}
	audit := &fakeAudit{}
	svc := newTestService(repo, perm, docs, audit)

	exec, err := svc.Execute(context.Background(), "article.create", "key-1", "user-1", map[string]any{"data": map[string]any{"title": "x"}})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if exec.Status != domain.StatusSucceeded {
		t.Fatalf("expected succeeded, got %s", exec.Status)
	}
	if docs.created != 1 {
		t.Fatalf("expected 1 document created, got %d", docs.created)
	}
	if len(repo.events) != 1 {
		t.Fatalf("expected 1 outbox event, got %d", len(repo.events))
	}
	if repo.events[0].EventType != "document.create.completed" {
		t.Fatalf("unexpected event type %q", repo.events[0].EventType)
	}
}

func TestExecuteIdempotentReplay(t *testing.T) {
	repo := newFakeRepo()
	seedAction(t, repo, domain.KindDocumentCreate)
	perm := &fakePermission{allowed: true}
	docs := &fakeDocuments{}
	svc := newTestService(repo, perm, docs, &fakeAudit{})

	first, err := svc.Execute(context.Background(), "article.create", "key-1", "user-1", map[string]any{"data": map[string]any{"title": "x"}})
	if err != nil {
		t.Fatalf("first execute: %v", err)
	}
	second, err := svc.Execute(context.Background(), "article.create", "key-1", "user-1", map[string]any{"data": map[string]any{"title": "x"}})
	if err != nil {
		t.Fatalf("second execute: %v", err)
	}
	if docs.created != 1 {
		t.Fatalf("expected idempotent replay to create once, got %d", docs.created)
	}
	if len(repo.events) != 1 {
		t.Fatalf("expected one outbox event, got %d", len(repo.events))
	}
	if first.ID != second.ID {
		t.Fatalf("expected same execution, got %s and %s", first.ID, second.ID)
	}
}

func TestExecuteDispatchFailureLeavesNoEvent(t *testing.T) {
	repo := newFakeRepo()
	seedAction(t, repo, domain.KindDocumentCreate)
	perm := &fakePermission{allowed: true}
	docs := &fakeDocuments{err: errors.New("boom")}
	svc := newTestService(repo, perm, docs, &fakeAudit{})

	_, err := svc.Execute(context.Background(), "article.create", "key-1", "user-1", map[string]any{"data": map[string]any{"title": "x"}})
	if err == nil {
		t.Fatal("expected error")
	}
	if len(repo.events) != 0 {
		t.Fatalf("expected no outbox event on failure, got %d", len(repo.events))
	}
}

func TestExecuteActionNotFound(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo, &fakePermission{allowed: true}, &fakeDocuments{}, &fakeAudit{})
	_, err := svc.Execute(context.Background(), "missing", "key-1", "user-1", nil)
	if !errors.Is(err, ErrActionNotFound) {
		t.Fatalf("expected ErrActionNotFound, got %v", err)
	}
}

func TestRegisterActionRejectsUnknownKind(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo, &fakePermission{allowed: true}, &fakeDocuments{}, &fakeAudit{})
	_, err := svc.RegisterAction(context.Background(), domain.Action{
		Name:       "article.bad",
		Kind:       domain.Kind("nonsense"),
		ResourceID: "res-1",
		Permission: "create",
	}, "admin")
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestRelayPollOncePublishesAndRetries(t *testing.T) {
	repo := newFakeRepo()
	repo.events = append(repo.events,
		domain.Event{ID: "e1", EventType: "a"},
		domain.Event{ID: "e2", EventType: "b"},
	)
	handler := EventHandlerFunc(func(ctx context.Context, event domain.Event) error {
		if event.ID == "e2" {
			return errors.New("delivery failed")
		}
		return nil
	})
	relay := NewRelay(repo, handler)

	published, err := relay.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if published != 1 {
		t.Fatalf("expected 1 published, got %d", published)
	}
	if repo.events[0].PublishedAt == nil {
		t.Fatal("expected e1 published")
	}
	if repo.events[1].PublishedAt != nil {
		t.Fatal("expected e2 still unpublished")
	}
	if repo.events[1].Attempts != 1 {
		t.Fatalf("expected e2 attempts 1, got %d", repo.events[1].Attempts)
	}
}
