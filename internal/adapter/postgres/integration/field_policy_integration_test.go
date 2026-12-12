//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"

	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

type integrationFieldAuthorizer struct {
	allowed map[string]bool
}

func (a *integrationFieldAuthorizer) Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error) {
	return domainperm.Decision{Allowed: a.allowed[action]}, nil
}

func TestFieldPoliciesPersistAndMask(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docRecordRepo := postgresdoc.NewRecordRepository(pool)
	auditService := auditsvc.NewService(auditRepo)
	metaService := appsvc.NewService(metaRepo, auditService, docsvc.NewSchemaApplier(pool, docSchemaRepo))
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)
	ctx := context.Background()

	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "fields", Name: "Field Policy", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("package: %v", err)
	}
	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID, LogicalID: "employee", Name: "employee", Kind: domainmeta.ResourceKindEntity, Label: "Employee",
	}, "admin")
	if err != nil {
		t.Fatalf("resource: %v", err)
	}
	fields := []domainmeta.Field{
		{ResourceID: res.ID, LogicalID: "title", Name: "title", Label: "Title", FieldType: domainmeta.FieldTypeString},
		{ResourceID: res.ID, LogicalID: "salary", Name: "salary", Label: "Salary", FieldType: domainmeta.FieldTypeDecimal, ReadPermission: "salary.read", WritePermission: "salary.write"},
		{ResourceID: res.ID, LogicalID: "bonus", Name: "bonus", Label: "Bonus", FieldType: domainmeta.FieldTypeFormula, Formula: "salary * 2"},
	}
	for _, f := range fields {
		if _, err := metaService.RegisterField(ctx, f, "admin"); err != nil {
			t.Fatalf("field %s: %v", f.LogicalID, err)
		}
	}
	if _, err := metaService.PublishPackage(ctx, pkg.ID, "1.0.0", "admin"); err != nil {
		t.Fatalf("publish: %v", err)
	}
	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil || table == nil {
		t.Fatalf("table: %v", err)
	}
	policy := map[string]domaindoc.ColumnMapping{}
	for _, col := range table.Columns {
		policy[col.FieldLogicalID] = col
	}
	if policy["salary"].ReadPermission != "salary.read" || policy["salary"].WritePermission != "salary.write" {
		t.Fatalf("field policy not persisted into column mapping: %+v", policy["salary"])
	}

	docService.SetFieldAuthorizer(&integrationFieldAuthorizer{allowed: map[string]bool{"salary.write": true}})
	actorCtx := domaindoc.WithPrincipal(ctx, "alice")
	rec, err := docService.Create(actorCtx, table, domaindoc.CreateInput{
		Data:  map[string]any{"title": "Engineer", "salary": 100},
		Actor: "alice",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if rec.Data["salary"] != nil || rec.Data["bonus"] != nil {
		t.Fatalf("expected write-only field to be masked, got %#v", rec.Data)
	}
	if rec.Data["title"] != "Engineer" {
		t.Fatalf("title = %#v", rec.Data["title"])
	}

	docService.SetFieldAuthorizer(&integrationFieldAuthorizer{allowed: map[string]bool{}})
	if _, err := docService.Create(actorCtx, table, domaindoc.CreateInput{
		Data:  map[string]any{"title": "Manager", "salary": 200},
		Actor: "alice",
	}); !errors.Is(err, docsvc.ErrFieldForbidden) {
		t.Fatalf("write denial = %v, want ErrFieldForbidden", err)
	}
}
