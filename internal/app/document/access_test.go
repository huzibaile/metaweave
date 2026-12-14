package document

import (
	"context"
	"errors"
	"testing"

	domain "github.com/huzibaile/metaweave/internal/domain/document"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

type fakeAccessResolver struct {
	configured bool
	decision   domainperm.Decision
	primaryOrg string
	decisions  int
}

func (f *fakeAccessResolver) Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error) {
	f.decisions++
	return f.decision, nil
}

func (f *fakeAccessResolver) HasGrantsForResource(ctx context.Context, principalID, resourceID string) (bool, error) {
	return f.configured, nil
}

func (f *fakeAccessResolver) PrimaryOrgID(ctx context.Context, principalID string) (string, error) {
	return f.primaryOrg, nil
}

func accessTable() *domain.ResourceTable {
	return &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "title", ColumnName: "title", FieldType: "string"},
		},
	}
}

func TestVisibleScopeMatrix(t *testing.T) {
	rec := &domain.Record{CreatedBy: "alice", OrgUnitID: "org-2"}
	cases := []struct {
		name     string
		decision *domainperm.Decision
		actor    string
		want     bool
	}{
		{name: "all", decision: &domainperm.Decision{DataScope: domainperm.DataScopeAll}, actor: "bob", want: true},
		{name: "self-owner", decision: &domainperm.Decision{DataScope: domainperm.DataScopeSelf}, actor: "alice", want: true},
		{name: "self-other", decision: &domainperm.Decision{DataScope: domainperm.DataScopeSelf}, actor: "bob", want: false},
		{name: "org-match", decision: &domainperm.Decision{DataScope: domainperm.DataScopeOrg, ScopeOrgIDs: []string{"org-1", "org-2"}}, actor: "bob", want: true},
		{name: "org-miss", decision: &domainperm.Decision{DataScope: domainperm.DataScopeOrg, ScopeOrgIDs: []string{"org-3"}}, actor: "bob", want: false},
		{name: "org-empty", decision: &domainperm.Decision{DataScope: domainperm.DataScopeOrgSubtree}, actor: "bob", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := visible(tc.decision, rec, tc.actor); got != tc.want {
				t.Fatalf("visible = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCreateAttributesPrimaryOrg(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	svc.SetAccessResolver(&fakeAccessResolver{primaryOrg: "org-1"})
	rec, err := svc.Create(context.Background(), accessTable(), domain.CreateInput{Data: map[string]any{"title": "x"}, Actor: "alice"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if rec.OrgUnitID != "org-1" {
		t.Fatalf("orgUnitId = %q", rec.OrgUnitID)
	}
}

func TestGetEnforcesSelfScope(t *testing.T) {
	repo := newFakeRecordRepository()
	repo.records["doc-1"] = &domain.Record{ID: "doc-1", CreatedBy: "alice", Data: map[string]any{"title": "x"}}
	svc := NewService(&fakeSchemaRepository{}, repo)
	svc.SetAccessResolver(&fakeAccessResolver{
		configured: true,
		decision:   domainperm.Decision{Allowed: true, DataScope: domainperm.DataScopeSelf},
	})
	ctx := domain.WithPrincipal(context.Background(), "bob")
	if _, err := svc.Get(ctx, accessTable(), "doc-1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
}

func TestListPushesScopeDown(t *testing.T) {
	repo := newFakeRecordRepository()
	svc := NewService(&fakeSchemaRepository{}, repo)
	svc.SetAccessResolver(&fakeAccessResolver{
		configured: true,
		decision:   domainperm.Decision{Allowed: true, DataScope: domainperm.DataScopeOrgSubtree, ScopeOrgIDs: []string{"org-1", "org-2"}},
	})
	ctx := domain.WithPrincipal(context.Background(), "alice")
	if _, err := svc.List(ctx, accessTable(), domain.ListQuery{Limit: 10}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.lastListOptions == nil || len(repo.lastListOptions.OrgUnitIDs) != 2 {
		t.Fatalf("scope not pushed down: %+v", repo.lastListOptions)
	}
}

func TestListDeniedWhenActionNotGranted(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	svc.SetAccessResolver(&fakeAccessResolver{configured: true, decision: domainperm.Decision{Allowed: false}})
	ctx := domain.WithPrincipal(context.Background(), "alice")
	if _, err := svc.List(ctx, accessTable(), domain.ListQuery{Limit: 10}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
}

func TestBatchRejectsOutOfScopeItemAtomically(t *testing.T) {
	repo := newFakeRecordRepository()
	repo.records["doc-1"] = &domain.Record{ID: "doc-1", CreatedBy: "alice", Data: map[string]any{"title": "x"}, DocStatus: domain.DocStatusDraft}
	repo.records["doc-2"] = &domain.Record{ID: "doc-2", CreatedBy: "bob", Data: map[string]any{"title": "y"}, DocStatus: domain.DocStatusDraft}
	svc := NewService(&fakeSchemaRepository{}, repo)
	svc.SetAccessResolver(&fakeAccessResolver{
		configured: true,
		decision:   domainperm.Decision{Allowed: true, DataScope: domainperm.DataScopeSelf},
	})
	ctx := domain.WithPrincipal(context.Background(), "alice")
	_, err := svc.Batch(ctx, accessTable(), "delete", []domain.BatchItem{{ID: "doc-1"}, {ID: "doc-2"}}, "alice")
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
	if repo.records["doc-1"].IsDeleted() || repo.records["doc-2"].IsDeleted() {
		t.Fatal("no item should be deleted when preflight rejects the batch")
	}
}

func TestAccessResolutionFailureIsForbidden(t *testing.T) {
	resolver := &errorAccessResolver{}
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	svc.SetAccessResolver(resolver)
	ctx := domain.WithPrincipal(context.Background(), "alice")
	if _, err := svc.List(ctx, accessTable(), domain.ListQuery{Limit: 10}); err == nil {
		t.Fatal("expected resolver error")
	}
}

type errorAccessResolver struct{}

func (e *errorAccessResolver) Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error) {
	return domainperm.Decision{}, errors.New("resolver unavailable")
}

func (e *errorAccessResolver) HasGrantsForResource(ctx context.Context, principalID, resourceID string) (bool, error) {
	return true, nil
}

func (e *errorAccessResolver) PrimaryOrgID(ctx context.Context, principalID string) (string, error) {
	return "", nil
}

func TestBatchReusesAccessDecision(t *testing.T) {
	repo := newFakeRecordRepository()
	for _, id := range []string{"doc-1", "doc-2", "doc-3"} {
		repo.records[id] = &domain.Record{ID: id, CreatedBy: "alice", Data: map[string]any{"title": id}, DocStatus: domain.DocStatusDraft}
	}
	svc := NewService(&fakeSchemaRepository{}, repo)
	resolver := &fakeAccessResolver{configured: true, decision: domainperm.Decision{Allowed: true, DataScope: domainperm.DataScopeAll}}
	svc.SetAccessResolver(resolver)
	ctx := domain.WithPrincipal(context.Background(), "alice")
	if _, err := svc.Batch(ctx, accessTable(), "delete", []domain.BatchItem{{ID: "doc-1"}, {ID: "doc-2"}, {ID: "doc-3"}}, "alice"); err != nil {
		t.Fatalf("batch: %v", err)
	}
	// 预检(delete)、逐条读取(read)各一次，且不随条目数增长。
	if resolver.decisions != 2 {
		t.Fatalf("decisions = %d, want 2 for the whole batch", resolver.decisions)
	}
}
