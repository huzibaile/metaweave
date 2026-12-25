package workflow

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	domain "github.com/huzibaile/metaweave/internal/domain/workflow"
)

type fakeRepo struct {
	defs       map[string]*domain.Definition
	instances  map[string]*domain.Instance
	histories  map[string][]domain.History
	idsByKey   map[string]string
	failUpdate bool
	created    int
	tasks      map[string]*domain.Task
	signoffs   map[string][]domain.Signoff
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		defs:      make(map[string]*domain.Definition),
		instances: make(map[string]*domain.Instance),
		histories: make(map[string][]domain.History),
		idsByKey:  make(map[string]string),
	}
}

func (f *fakeRepo) CreateDefinitionVersion(ctx context.Context, d *domain.Definition, previousID string) error {
	delete(f.defs, previousID)
	f.defs[d.ID] = d
	return nil
}

func (f *fakeRepo) CreateDefinition(ctx context.Context, d *domain.Definition) error {
	for _, existing := range f.defs {
		if existing.ResourceID == d.ResourceID && existing.LogicalID == d.LogicalID {
			return domain.ErrDefinitionExists
		}
	}
	f.defs[d.ID] = d
	return nil
}

func (f *fakeRepo) GetDefinition(ctx context.Context, id string) (*domain.Definition, error) {
	return f.defs[id], nil
}

func (f *fakeRepo) GetDefinitionByResourceLogical(ctx context.Context, resourceID, logicalID string) (*domain.Definition, error) {
	for _, existing := range f.defs {
		if existing.ResourceID == resourceID && existing.LogicalID == logicalID {
			return existing, nil
		}
	}
	return nil, nil
}

func (f *fakeRepo) ListDefinitionsByResource(ctx context.Context, resourceID string) ([]domain.Definition, error) {
	out := make([]domain.Definition, 0, 1)
	for _, existing := range f.defs {
		if existing.ResourceID == resourceID {
			out = append(out, *existing)
		}
	}
	return out, nil
}

func (f *fakeRepo) UpdateDefinition(ctx context.Context, d *domain.Definition) error {
	f.defs[d.ID] = d
	return nil
}

func (f *fakeRepo) CreateInstance(ctx context.Context, i *domain.Instance) error {
	for _, existing := range f.instances {
		if existing.WorkflowID == i.WorkflowID && existing.DocumentID == i.DocumentID {
			return domain.ErrInstanceExists
		}
	}
	f.created++
	f.instances[i.ID] = i
	return nil
}

func (f *fakeRepo) GetInstance(ctx context.Context, id string) (*domain.Instance, error) {
	return f.instances[id], nil
}

func (f *fakeRepo) GetInstanceByDocument(ctx context.Context, workflowID, documentID string) (*domain.Instance, error) {
	for _, i := range f.instances {
		if i.WorkflowID == workflowID && i.DocumentID == documentID {
			return i, nil
		}
	}
	return nil, nil
}

func (f *fakeRepo) ListInstancesByDocument(ctx context.Context, documentID string) ([]domain.Instance, error) {
	var out []domain.Instance
	for _, i := range f.instances {
		if i.DocumentID == documentID {
			out = append(out, *i)
		}
	}
	return out, nil
}

func (f *fakeRepo) SetInstanceDisposed(ctx context.Context, id string, version int, disposedAt *time.Time, reason string) error {
	i, ok := f.instances[id]
	if !ok || i.Version != version {
		return domain.ErrConcurrentUpdate
	}
	i.DisposedAt = disposedAt
	i.DisposeReason = reason
	i.Version++
	return nil
}

func (f *fakeRepo) UpdateInstanceState(ctx context.Context, id, fromState, toState string, version int, updatedAt time.Time) error {
	if f.failUpdate {
		return domain.ErrConcurrentUpdate
	}
	i, ok := f.instances[id]
	if !ok || i.Version != version || i.CurrentState != fromState {
		return domain.ErrConcurrentUpdate
	}
	// 成功更新后由服务镜像版本号，因为
	// SQL 适配器只在数据库中递增它。
	i.CurrentState = toState
	i.UpdatedAt = updatedAt
	return nil
}

func (f *fakeRepo) AppendHistory(ctx context.Context, h *domain.History, key string) error {
	if key != "" {
		if _, ok := f.idsByKey[h.InstanceID+"\x00"+key]; ok {
			return domain.ErrDuplicateTransition
		}
		f.idsByKey[h.InstanceID+"\x00"+key] = h.ID
	}
	f.histories[h.InstanceID] = append(f.histories[h.InstanceID], *h)
	return nil
}

func (f *fakeRepo) GetHistoryByKey(ctx context.Context, instanceID, key string) (*domain.History, error) {
	if key == "" {
		return nil, nil
	}
	id, ok := f.idsByKey[instanceID+"\x00"+key]
	if !ok {
		return nil, nil
	}
	for _, h := range f.histories[instanceID] {
		if h.ID == id {
			copied := h
			return &copied, nil
		}
	}
	return nil, nil
}

func (f *fakeRepo) ListHistory(ctx context.Context, instanceID string) ([]domain.History, error) {
	return f.histories[instanceID], nil
}

type fakeDecider struct {
	allow map[string]bool
}

func (f *fakeDecider) Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error) {
	return domainperm.Decision{Allowed: f.allow[action], Action: action, ResourceID: resourceID}, nil
}

type fakeAudit struct {
	events []audit.Record
	err    error
}

func (f *fakeAudit) Write(ctx context.Context, record audit.Record) error {
	if f.err != nil {
		return f.err
	}
	f.events = append(f.events, record)
	return nil
}

func testDefinition() domain.Definition {
	return domain.Definition{
		ResourceID:   "res-1",
		LogicalID:    "article",
		Name:         "Article approval",
		InitialState: "draft",
		States: []domain.State{
			{Code: "draft", Name: "Draft"},
			{Code: "review", Name: "In review"},
			{Code: "approved", Name: "Approved", Final: true},
		},
		Transitions: []domain.Transition{
			{Action: "submit", From: "draft", To: "review", Permission: "article.submit"},
			{Action: "approve", From: "review", To: "approved", Permission: "article.approve"},
		},
	}
}

func newTestService(t *testing.T) (*Service, *fakeRepo, *fakeDecider, *fakeAudit) {
	t.Helper()
	repo := newFakeRepo()
	decider := &fakeDecider{allow: map[string]bool{"article.submit": true, "article.approve": true}}
	auditWriter := &fakeAudit{}
	return NewService(repo, decider, auditWriter), repo, decider, auditWriter
}

func TestRegisterDefinitionRejectsInvalid(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	cases := map[string]func(*domain.Definition){
		"missing initial state": func(d *domain.Definition) { d.InitialState = "nope" },
		"unknown transition target": func(d *domain.Definition) {
			d.Transitions[0].To = "ghost"
		},
		"duplicate transition": func(d *domain.Definition) {
			d.Transitions = append(d.Transitions, d.Transitions[0])
		},
		"final state leaves": func(d *domain.Definition) {
			d.Transitions = append(d.Transitions, domain.Transition{Action: "reopen", From: "approved", To: "draft"})
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			def := testDefinition()
			mutate(&def)
			if _, err := svc.RegisterDefinition(context.Background(), def, "admin"); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}
		})
	}
}

func TestRegisterDefinitionStoresAndAudits(t *testing.T) {
	svc, repo, _, auditWriter := newTestService(t)
	def, err := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if def.ID == "" || def.CreatedAt.IsZero() {
		t.Fatalf("expected generated id and timestamp, got %+v", def)
	}
	if repo.defs[def.ID] == nil {
		t.Fatal("definition not stored")
	}
	if len(auditWriter.events) != 1 || auditWriter.events[0].Action != "workflow.register" {
		t.Fatalf("unexpected audit events: %+v", auditWriter.events)
	}
	// 重复注册同一逻辑工作流会被仓储拒绝。
	if _, err := svc.RegisterDefinition(context.Background(), testDefinition(), "admin"); !errors.Is(err, domain.ErrDefinitionExists) {
		t.Fatalf("expected ErrDefinitionExists, got %v", err)
	}
}

func TestStartIsIdempotent(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	def, err := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	first, err := svc.Start(context.Background(), def.ID, "doc-1", "admin")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if first.CurrentState != "draft" || first.Version != 1 {
		t.Fatalf("unexpected initial instance: %+v", first)
	}
	second, err := svc.Start(context.Background(), def.ID, "doc-1", "admin")
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if second.ID != first.ID || repo.created != 1 {
		t.Fatalf("expected the same instance, got %+v (created=%d)", second, repo.created)
	}
}

func TestStartBindsDefinitionVersion(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	registered, err := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	if err != nil {
		t.Fatalf("register definition: %v", err)
	}
	if registered.Version != 1 {
		t.Fatalf("first version = %d, want 1", registered.Version)
	}
	inst, err := svc.Start(context.Background(), registered.ID, "doc-1", "admin")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if inst.WorkflowVersion != 1 {
		t.Fatalf("instance workflowVersion = %d, want 1", inst.WorkflowVersion)
	}
	if got := repo.instances[inst.ID].WorkflowVersion; got != 1 {
		t.Fatalf("persisted workflowVersion = %d, want 1", got)
	}
}

func TestTransitionAppliesAndRecordsHistory(t *testing.T) {
	svc, _, _, auditWriter := newTestService(t)
	def, _ := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	inst, _ := svc.Start(context.Background(), def.ID, "doc-1", "admin")

	updated, history, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", "key-1")
	if err != nil {
		t.Fatalf("transition: %v", err)
	}
	if updated.CurrentState != "review" || updated.Version != 2 {
		t.Fatalf("unexpected instance after transition: %+v", updated)
	}
	if history.FromState != "draft" || history.ToState != "review" {
		t.Fatalf("unexpected history: %+v", history)
	}
	var sawTransitionAudit bool
	for _, e := range auditWriter.events {
		if e.Action == "workflow.transition" {
			sawTransitionAudit = true
		}
	}
	if !sawTransitionAudit {
		t.Fatal("expected workflow.transition audit event")
	}

	items, err := svc.History(context.Background(), inst.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("history: %v %+v", err, items)
	}
}

func TestTransitionRejectsIllegalAction(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	def, _ := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	inst, _ := svc.Start(context.Background(), def.ID, "doc-1", "admin")

	if _, _, err := svc.Transition(context.Background(), inst.ID, "approve", "admin", ""); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition, got %v", err)
	}
	if _, _, err := svc.Transition(context.Background(), inst.ID, "unknown", "admin", ""); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition, got %v", err)
	}
}

func TestTransitionRejectsFinalState(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	def, _ := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	inst, _ := svc.Start(context.Background(), def.ID, "doc-1", "admin")
	if _, _, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", ""); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, _, err := svc.Transition(context.Background(), inst.ID, "approve", "admin", ""); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if _, _, err := svc.Transition(context.Background(), inst.ID, "approve", "admin", ""); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("expected final state rejection, got %v", err)
	}
}

func TestTransitionForbiddenDoesNotChangeState(t *testing.T) {
	svc, repo, decider, _ := newTestService(t)
	def, _ := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	inst, _ := svc.Start(context.Background(), def.ID, "doc-1", "admin")
	decider.allow["article.submit"] = false

	if _, _, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
	if repo.instances[inst.ID].CurrentState != "draft" {
		t.Fatal("state changed despite forbidden transition")
	}
}

func TestTransitionIdempotentReplay(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	def, _ := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	inst, _ := svc.Start(context.Background(), def.ID, "doc-1", "admin")

	first, history, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", "replay-key")
	if err != nil {
		t.Fatalf("first transition: %v", err)
	}
	second, replayHistory, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", "replay-key")
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if first.CurrentState != "review" || first.Version != 2 {
		t.Fatalf("unexpected instance after transition: %+v", first)
	}
	if second.CurrentState != "review" || second.Version != 2 {
		t.Fatalf("replay changed instance: %+v", second)
	}
	if replayHistory.ID != history.ID {
		t.Fatalf("expected the original history, got %+v", replayHistory)
	}
	if len(repo.histories[inst.ID]) != 1 {
		t.Fatalf("expected one history row, got %d", len(repo.histories[inst.ID]))
	}
}

func TestTransitionConcurrentUpdate(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	def, _ := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	inst, _ := svc.Start(context.Background(), def.ID, "doc-1", "admin")
	repo.failUpdate = true

	if _, _, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", ""); !errors.Is(err, domain.ErrConcurrentUpdate) {
		t.Fatalf("expected ErrConcurrentUpdate, got %v", err)
	}
}

func TestAuditFailureAbortsTransition(t *testing.T) {
	svc, _, _, auditWriter := newTestService(t)
	def, _ := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	inst, _ := svc.Start(context.Background(), def.ID, "doc-1", "admin")
	auditWriter.err = errors.New("audit store unavailable")

	if _, _, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", ""); err == nil {
		t.Fatal("expected transition to fail when audit is unavailable")
	}
}

func TestHistoryMissingInstance(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	if _, err := svc.History(context.Background(), "missing"); !errors.Is(err, domain.ErrInstanceNotFound) {
		t.Fatalf("expected ErrInstanceNotFound, got %v", err)
	}
}

func TestDisposeDocumentBlocksAndRestoreReopens(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	ctx := context.Background()
	def := testDefinition()
	registered, err := svc.RegisterDefinition(ctx, def, "admin")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	inst, err := svc.Start(ctx, registered.ID, "doc-1", "admin")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := svc.DisposeDocument(ctx, "doc-1", "admin", "document deleted"); err != nil {
		t.Fatalf("dispose: %v", err)
	}
	if err := svc.DisposeDocument(ctx, "doc-1", "admin", "document deleted"); err != nil {
		t.Fatalf("idempotent dispose: %v", err)
	}
	if repo.instances[inst.ID].DisposedAt == nil {
		t.Fatal("instance not disposed")
	}
	if _, _, err := svc.Transition(ctx, inst.ID, "submit", "reviewer", ""); !errors.Is(err, domain.ErrInstanceDisposed) {
		t.Fatalf("transition error = %v, want ErrInstanceDisposed", err)
	}
	if err := svc.RestoreDocument(ctx, "doc-1", "admin"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if repo.instances[inst.ID].DisposedAt != nil {
		t.Fatal("instance still disposed")
	}
	if _, _, err := svc.Transition(ctx, inst.ID, "submit", "reviewer", ""); err != nil {
		t.Fatalf("transition after restore: %v", err)
	}
	disposeHistory := 0
	for _, h := range repo.histories[inst.ID] {
		if h.Action == "dispose" {
			disposeHistory++
		}
	}
	if disposeHistory != 1 {
		t.Fatalf("dispose history = %d, want 1", disposeHistory)
	}
}

type fakeDocumentAccess struct {
	err   error
	calls int
}

func (f *fakeDocumentAccess) AuthorizeDocument(ctx context.Context, resourceID, documentID, action, principalID string) error {
	f.calls++
	return f.err
}

func TestStartChecksDocumentDataScope(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	def, _ := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	access := &fakeDocumentAccess{err: errors.New("out of scope")}
	svc.SetDocumentAccess(access)
	if _, err := svc.Start(context.Background(), def.ID, "doc-1", "admin"); err == nil {
		t.Fatal("expected document access error")
	}
	if access.calls != 1 {
		t.Fatalf("calls = %d", access.calls)
	}
}

func TestTransitionChecksDocumentDataScope(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	def, _ := svc.RegisterDefinition(context.Background(), testDefinition(), "admin")
	inst, _ := svc.Start(context.Background(), def.ID, "doc-1", "admin")
	access := &fakeDocumentAccess{err: errors.New("out of scope")}
	svc.SetDocumentAccess(access)
	if _, _, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", ""); err == nil {
		t.Fatal("expected document access error")
	}
	if access.calls != 1 {
		t.Fatalf("calls = %d", access.calls)
	}
}

func (f *fakeRepo) CreateTask(ctx context.Context, t *domain.Task) error {
	if f.tasks == nil {
		f.tasks = map[string]*domain.Task{}
	}
	key := t.InstanceID + "\x00" + t.State
	if _, ok := f.tasks[key]; ok {
		return domain.ErrTaskRequired
	}
	f.tasks[key] = t
	return nil
}

func (f *fakeRepo) GetTask(ctx context.Context, instanceID, state string) (*domain.Task, error) {
	if f.tasks == nil {
		return nil, nil
	}
	return f.tasks[instanceID+"\x00"+state], nil
}

func (f *fakeRepo) ListOpenTasks(ctx context.Context, limit int) ([]domain.Task, error) {
	out := make([]domain.Task, 0, len(f.tasks))
	for _, t := range f.tasks {
		out = append(out, *t)
	}
	return out, nil
}

func (f *fakeRepo) EscalateTask(ctx context.Context, id, permission string, at time.Time) error {
	for _, t := range f.tasks {
		if t.ID == id {
			t.RequiredPermission = permission
			t.EscalatedAt = &at
			return nil
		}
	}
	return domain.ErrTaskNotFound
}

func (f *fakeRepo) CompleteTask(ctx context.Context, instanceID, state string) error {
	delete(f.tasks, instanceID+"\x00"+state)
	return nil
}

func taskDefinition() domain.Definition {
	def := testDefinition()
	def.States[1].AssigneePermission = "article.review"
	def.States[1].TimeoutMinutes = 1
	def.States[1].EscalatePermission = "article.escalated"
	return def
}

func TestTaskAssignedAndCompletedOnTransition(t *testing.T) {
	repo := newFakeRepo()
	decider := &fakeDecider{allow: map[string]bool{
		"article.submit": true, "article.review": true, "article.approve": true, "article.escalated": true,
	}}
	svc := NewService(repo, decider, &fakeAudit{})
	def, err := svc.RegisterDefinition(context.Background(), taskDefinition(), "admin")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	inst, err := svc.Start(context.Background(), def.ID, "doc-1", "admin")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if len(repo.tasks) != 0 {
		t.Fatalf("initial state must not create a task: %+v", repo.tasks)
	}
	if _, _, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", ""); err != nil {
		t.Fatalf("submit: %v", err)
	}
	task, err := repo.GetTask(context.Background(), inst.ID, "review")
	if err != nil || task == nil {
		t.Fatalf("task not created: %v", err)
	}
	if task.RequiredPermission != "article.review" || task.DueAt == nil {
		t.Fatalf("unexpected task: %+v", task)
	}
	if _, _, err := svc.Transition(context.Background(), inst.ID, "approve", "admin", ""); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if len(repo.tasks) != 0 {
		t.Fatalf("task must be removed after leaving state: %+v", repo.tasks)
	}
}

func TestTransitionRequiresOpenTask(t *testing.T) {
	repo := newFakeRepo()
	decider := &fakeDecider{allow: map[string]bool{"article.submit": true, "article.approve": true}}
	svc := NewService(repo, decider, &fakeAudit{})
	def, err := svc.RegisterDefinition(context.Background(), taskDefinition(), "admin")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	inst, err := svc.Start(context.Background(), def.ID, "doc-1", "admin")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, _, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", ""); err != nil {
		t.Fatalf("submit: %v", err)
	}
	delete(repo.tasks, inst.ID+"\x00review")
	if _, _, err := svc.Transition(context.Background(), inst.ID, "approve", "admin", ""); !errors.Is(err, domain.ErrTaskRequired) {
		t.Fatalf("want ErrTaskRequired, got %v", err)
	}
}

func TestEscalateOverdueTaskChangesPermission(t *testing.T) {
	repo := newFakeRepo()
	decider := &fakeDecider{allow: map[string]bool{"article.submit": true}}
	svc := NewService(repo, decider, &fakeAudit{})
	def, err := svc.RegisterDefinition(context.Background(), taskDefinition(), "admin")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	inst, err := svc.Start(context.Background(), def.ID, "doc-1", "admin")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, _, err := svc.Transition(context.Background(), inst.ID, "submit", "admin", ""); err != nil {
		t.Fatalf("submit: %v", err)
	}
	task := repo.tasks[inst.ID+"\x00review"]
	past := time.Now().Add(-time.Minute)
	task.DueAt = &past

	count, err := svc.EscalateOverdue(context.Background(), 10)
	if err != nil || count != 1 {
		t.Fatalf("escalate = %d, %v", count, err)
	}
	if task.RequiredPermission != "article.escalated" || task.EscalatedAt == nil {
		t.Fatalf("task not escalated: %+v", task)
	}
	if count, err := svc.EscalateOverdue(context.Background(), 10); err != nil || count != 0 {
		t.Fatalf("second escalation = %d, %v", count, err)
	}
}

func (f *fakeRepo) AppendSignoff(ctx context.Context, signoff *domain.Signoff) error {
	if f.signoffs == nil {
		f.signoffs = map[string][]domain.Signoff{}
	}
	for _, existing := range f.signoffs[signoff.TaskID] {
		if existing.SignerID == signoff.SignerID {
			return domain.ErrAlreadySigned
		}
	}
	f.signoffs[signoff.TaskID] = append(f.signoffs[signoff.TaskID], *signoff)
	return nil
}

func (f *fakeRepo) ListSignoffs(ctx context.Context, taskID string) ([]domain.Signoff, error) {
	return append([]domain.Signoff(nil), f.signoffs[taskID]...), nil
}

func countersignDefinition() domain.Definition {
	def := testDefinition()
	def.States[1].AssigneePermission = "article.review"
	def.States[1].SignMode = "all"
	def.States[1].Signers = []string{"alice", "bob"}
	def.States = append(def.States, domain.State{Code: "rejected", Name: "Rejected", Final: true})
	def.Transitions = append(def.Transitions,
		domain.Transition{Action: "reject", From: "review", To: "rejected", Permission: "article.approve", Veto: true},
	)
	return def
}

func TestCountersignRequiresAllSignersAndIsIdempotent(t *testing.T) {
	repo := newFakeRepo()
	decider := &fakeDecider{allow: map[string]bool{"article.submit": true, "article.review": true, "article.approve": true}}
	auditWriter := &fakeAudit{}
	svc := NewService(repo, decider, auditWriter)
	ctx := context.Background()
	def, err := svc.RegisterDefinition(ctx, countersignDefinition(), "admin")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	inst, err := svc.Start(ctx, def.ID, "doc-1", "admin")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, _, err := svc.Transition(ctx, inst.ID, "submit", "admin", ""); err != nil {
		t.Fatalf("submit: %v", err)
	}

	// 非指定会签人无权签署。
	if _, _, err := svc.Transition(ctx, inst.ID, "approve", "mallory", ""); !errors.Is(err, domain.ErrNotSigner) {
		t.Fatalf("non signer error = %v, want ErrNotSigner", err)
	}
	// 第一位会签人通过后仍在原状态，任务保留；本次会签记录在历史中。
	afterFirst, hist, err := svc.Transition(ctx, inst.ID, "approve", "alice", "a-1")
	if err != nil || hist == nil || hist.FromState != "review" || hist.ToState != "review" {
		t.Fatalf("first signoff: inst=%+v hist=%+v err=%v", afterFirst, hist, err)
	}
	if afterFirst.CurrentState != "review" {
		t.Fatalf("state advanced early: %s", afterFirst.CurrentState)
	}
	task, _ := repo.GetTask(ctx, inst.ID, "review")
	if task == nil || len(task.Signers) != 2 || task.SignMode != "all" {
		t.Fatalf("countersign task fields missing: %+v", task)
	}
	// 同一人重复签返回冲突。
	if _, _, err := svc.Transition(ctx, inst.ID, "approve", "alice", "a-2"); !errors.Is(err, domain.ErrAlreadySigned) {
		t.Fatalf("duplicate signoff error = %v", err)
	}
	// 同一幂等键重放返回原结果且不重复记签。
	if replay, replayHist, err := svc.Transition(ctx, inst.ID, "approve", "alice", "a-1"); err != nil || replayHist == nil || replayHist.ID != hist.ID || replay.CurrentState != "review" {
		t.Fatalf("idempotent replay: %v", err)
	}
	if signoffs, _ := repo.ListSignoffs(ctx, task.ID); len(signoffs) != 1 {
		t.Fatalf("replay must not duplicate signoff: %+v", signoffs)
	}
	// 最后一位会签人通过后推进到终态。
	afterSecond, hist, err := svc.Transition(ctx, inst.ID, "approve", "bob", "b-1")
	if err != nil || hist == nil {
		t.Fatalf("last signoff: hist=%+v err=%v", hist, err)
	}
	if afterSecond.CurrentState != "approved" || hist.FromState != "review" || hist.ToState != "approved" {
		t.Fatalf("unexpected final: %+v %+v", afterSecond, hist)
	}
	if task, _ := repo.GetTask(ctx, inst.ID, "review"); task != nil {
		t.Fatal("countersign task must be removed after completion")
	}
	var signoffAudits int
	for _, e := range auditWriter.events {
		if e.Action == "workflow.task.signoff" {
			signoffAudits++
		}
	}
	if signoffAudits != 2 {
		t.Fatalf("signoff audits = %d, want 2", signoffAudits)
	}
}

func TestCountersignVetoTerminatesAndInvalidDefinitionRejected(t *testing.T) {
	repo := newFakeRepo()
	decider := &fakeDecider{allow: map[string]bool{"article.submit": true, "article.review": true, "article.approve": true}}
	svc := NewService(repo, decider, &fakeAudit{})
	ctx := context.Background()
	bad := countersignDefinition()
	bad.States[1].Signers = []string{"alice", "alice"}
	if _, err := svc.RegisterDefinition(ctx, bad, "admin"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("duplicate signers error = %v", err)
	}
	bad = countersignDefinition()
	bad.States[1].Signers = nil
	if _, err := svc.RegisterDefinition(ctx, bad, "admin"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("missing signers error = %v", err)
	}
	bad = countersignDefinition()
	bad.States[1].SignMode = "parallel"
	if _, err := svc.RegisterDefinition(ctx, bad, "admin"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unknown sign mode error = %v", err)
	}
	bad = countersignDefinition()
	bad.States[0].SignMode = "single"
	bad.States[0].Signers = nil
	bad.Transitions[len(bad.Transitions)-1].From = "draft"
	bad.Transitions[len(bad.Transitions)-1].To = "rejected"
	if _, err := svc.RegisterDefinition(ctx, bad, "admin"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("veto outside countersign error = %v", err)
	}
	def, err := svc.RegisterDefinition(ctx, countersignDefinition(), "admin")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	inst, _ := svc.Start(ctx, def.ID, "doc-1", "admin")
	if _, _, err := svc.Transition(ctx, inst.ID, "submit", "admin", ""); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, hist, err := svc.Transition(ctx, inst.ID, "approve", "alice", "a"); err != nil || hist == nil || hist.FromState != "review" || hist.ToState != "review" {
		t.Fatalf("first signoff: %v %v", hist, err)
	}
	vetoed, hist, err := svc.Transition(ctx, inst.ID, "reject", "bob", "veto-1")
	if err != nil || hist == nil || vetoed.CurrentState != "rejected" {
		t.Fatalf("veto: inst=%+v hist=%+v err=%v", vetoed, hist, err)
	}
	if task, _ := repo.GetTask(ctx, inst.ID, "review"); task != nil {
		t.Fatal("veto must clear open task")
	}
}
