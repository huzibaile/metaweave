package document

import (
	"context"
	"errors"
	"testing"

	domain "github.com/huzibaile/metaweave/internal/domain/document"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

type stubFieldAuthorizer struct {
	allowed map[string]bool
	err     error
}

func (s *stubFieldAuthorizer) Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error) {
	if s.err != nil {
		return domainperm.Decision{}, s.err
	}
	return domainperm.Decision{Allowed: s.allowed[action]}, nil
}

func fieldPolicyTable() *domain.ResourceTable {
	return &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "title", ColumnName: "title", FieldType: "string"},
			{FieldLogicalID: "salary", ColumnName: "salary", FieldType: "number", ReadPermission: "salary.read", WritePermission: "salary.write"},
			{FieldLogicalID: "bonus", ColumnName: "bonus", FieldType: "number", Formula: "salary * 2"},
		},
	}
}

func newFieldPolicyService(t *testing.T, authorizer *stubFieldAuthorizer) (*Service, *fakeRecordRepository, *fakeAuditWriter) {
	t.Helper()
	repo := newFakeRecordRepository()
	auditWriter := &fakeAuditWriter{}
	svc := NewService(&fakeSchemaRepository{}, repo, auditWriter)
	svc.SetFieldAuthorizer(authorizer)
	return svc, repo, auditWriter
}

func TestFieldPolicyRejectsWriteWithoutPermission(t *testing.T) {
	authorizer := &stubFieldAuthorizer{allowed: map[string]bool{}}
	svc, _, auditWriter := newFieldPolicyService(t, authorizer)
	table := fieldPolicyTable()
	ctx := domain.WithPrincipal(context.Background(), "alice")

	_, err := svc.Create(ctx, table, domain.CreateInput{
		Data:  map[string]any{"title": "x", "salary": 10},
		Actor: "alice",
	})
	if !errors.Is(err, ErrFieldForbidden) {
		t.Fatalf("expected ErrFieldForbidden, got %v", err)
	}
	if len(auditWriter.records) != 1 || auditWriter.records[0].action != "field.write.denied" {
		t.Fatalf("expected denied audit, got %+v", auditWriter.records)
	}
}

func TestFieldPolicyMasksReadAndDependentFormula(t *testing.T) {
	authorizer := &stubFieldAuthorizer{allowed: map[string]bool{"salary.write": true}}
	svc, _, auditWriter := newFieldPolicyService(t, authorizer)
	table := fieldPolicyTable()
	ctx := domain.WithPrincipal(context.Background(), "alice")

	rec, err := svc.Create(ctx, table, domain.CreateInput{
		Data:  map[string]any{"title": "x", "salary": 10},
		Actor: "alice",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if value, exists := rec.Data["salary"]; !exists || value != nil {
		t.Fatalf("expected masked salary, got %#v (present=%v)", value, exists)
	}
	if value, exists := rec.Data["bonus"]; !exists || value != nil {
		t.Fatalf("expected masked dependent formula, got %#v (present=%v)", value, exists)
	}
	if rec.Data["title"] != "x" {
		t.Fatalf("expected title preserved, got %#v", rec.Data["title"])
	}

	got, err := svc.Get(ctx, table, rec.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Data["salary"] != nil || got.Data["bonus"] != nil {
		t.Fatalf("expected get to mask fields, got %#v", got.Data)
	}
	createAudit := auditWriter.records[0]
	if createAudit.action != "document.create" || createAudit.after["salary"] != nil || createAudit.after["bonus"] != nil {
		t.Fatalf("expected audit payload to be masked, got %+v", createAudit)
	}
}

func TestFieldPolicyAllowsConfiguredRead(t *testing.T) {
	authorizer := &stubFieldAuthorizer{allowed: map[string]bool{"salary.read": true, "salary.write": true}}
	svc, _, _ := newFieldPolicyService(t, authorizer)
	table := fieldPolicyTable()
	ctx := domain.WithPrincipal(context.Background(), "alice")

	rec, err := svc.Create(ctx, table, domain.CreateInput{
		Data:  map[string]any{"title": "x", "salary": 10},
		Actor: "alice",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if rec.Data["salary"] == nil || rec.Data["bonus"] == nil {
		t.Fatalf("expected readable fields, got %#v", rec.Data)
	}
}

func TestFieldPolicyDeniesAuthorizerError(t *testing.T) {
	authorizer := &stubFieldAuthorizer{err: errors.New("permission backend down")}
	svc, _, _ := newFieldPolicyService(t, authorizer)
	table := fieldPolicyTable()
	ctx := domain.WithPrincipal(context.Background(), "alice")

	_, err := svc.Create(ctx, table, domain.CreateInput{
		Data:  map[string]any{"title": "x", "salary": 10},
		Actor: "alice",
	})
	if !errors.Is(err, ErrFieldForbidden) {
		t.Fatalf("expected fail-closed denial, got %v", err)
	}
}

func TestFieldPolicyFiltersReadDenied(t *testing.T) {
	authorizer := &stubFieldAuthorizer{allowed: map[string]bool{}}
	svc, _, _ := newFieldPolicyService(t, authorizer)
	table := fieldPolicyTable()
	ctx := domain.WithPrincipal(context.Background(), "alice")

	_, err := svc.List(ctx, table, domain.ListQuery{Filters: map[string]string{"salary": "10"}})
	if !errors.Is(err, ErrFieldForbidden) {
		t.Fatalf("expected filtered list denial, got %v", err)
	}
}

// TestAggregateRejectsFieldDerivedFromHiddenField 验证聚合字段
// 经过公式依赖闭包：bonus 依赖无权读取的 salary 时必须拒绝。
func TestAggregateRejectsFieldDerivedFromHiddenField(t *testing.T) {
	authorizer := &stubFieldAuthorizer{allowed: map[string]bool{"salary.write": true}}
	svc, _, _ := newFieldPolicyService(t, authorizer)
	table := fieldPolicyTable()
	ctx := domain.WithPrincipal(context.Background(), "alice")

	_, err := svc.Aggregate(ctx, table, domain.AggregateQuery{Agg: "max", Field: "bonus"})
	if !errors.Is(err, ErrFieldForbidden) {
		t.Fatalf("expected ErrFieldForbidden for derived field, got %v", err)
	}
}

// TestListFilterRejectsDerivedHiddenField 验证过滤键同样不能
// 使用依赖受限字段的派生列。
func TestListFilterRejectsDerivedHiddenField(t *testing.T) {
	authorizer := &stubFieldAuthorizer{allowed: map[string]bool{"salary.write": true}}
	svc, _, _ := newFieldPolicyService(t, authorizer)
	table := fieldPolicyTable()
	ctx := domain.WithPrincipal(context.Background(), "alice")

	_, err := svc.List(ctx, table, domain.ListQuery{Filters: map[string]string{"bonus": "1"}})
	if !errors.Is(err, ErrFieldForbidden) {
		t.Fatalf("expected ErrFieldForbidden for derived filter, got %v", err)
	}
	if _, err := svc.List(ctx, table, domain.ListQuery{Filters: map[string]string{"title": "x"}}); err != nil {
		t.Fatalf("readable filter rejected: %v", err)
	}
}
