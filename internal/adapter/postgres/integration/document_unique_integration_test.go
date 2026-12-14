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
)

func TestDocumentUniqueAndIndexedFields(t *testing.T) {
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

	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "uniq", Name: "Unique Test", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("package: %v", err)
	}
	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID, LogicalID: "ticket", Name: "ticket", Kind: domainmeta.ResourceKindEntity, Label: "Ticket",
	}, "admin")
	if err != nil {
		t.Fatalf("resource: %v", err)
	}
	fields := []domainmeta.Field{
		{ResourceID: res.ID, LogicalID: "code", Name: "code", Label: "Code", FieldType: domainmeta.FieldTypeString, Unique: true},
		{ResourceID: res.ID, LogicalID: "seq", Name: "seq", Label: "Seq", FieldType: domainmeta.FieldTypeInteger, Unique: true},
		{ResourceID: res.ID, LogicalID: "category", Name: "category", Label: "Category", FieldType: domainmeta.FieldTypeString, Indexed: true},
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

	create := func(code string, seq int64) (*domaindoc.Record, error) {
		return docService.Create(ctx, table, domaindoc.CreateInput{
			Data:  map[string]any{"code": code, "seq": seq, "category": "a"},
			Actor: "admin",
		})
	}

	first, err := create("A-1", 1)
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	if _, err := create("A-1", 2); !errors.Is(err, docsvc.ErrDuplicateValue) {
		t.Fatalf("duplicate string err = %v, want ErrDuplicateValue", err)
	}
	second, err := create("A-2", 2)
	if err != nil {
		t.Fatalf("second create: %v", err)
	}
	if _, err := create("A-3", 2); !errors.Is(err, docsvc.ErrDuplicateValue) {
		t.Fatalf("duplicate integer err = %v, want ErrDuplicateValue", err)
	}

	// 软删除后值可以复用。
	if err := docService.Delete(ctx, table, first.ID, "admin"); err != nil {
		t.Fatalf("delete first: %v", err)
	}
	if _, err := create("A-1", 3); err != nil {
		t.Fatalf("create after delete: %v", err)
	}
	// 恢复与现存记录冲突时返回重复错误。
	if _, err := docService.Restore(ctx, table, first.ID, first.Version+1, "admin"); !errors.Is(err, docsvc.ErrDuplicateValue) {
		t.Fatalf("restore conflict err = %v, want ErrDuplicateValue", err)
	}
	_ = second

	var uniqueIndexes, plainIndexes int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE tablename = $1 AND indexname LIKE 'uq_mw_%'`, table.TableName).Scan(&uniqueIndexes); err != nil {
		t.Fatalf("count unique indexes: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE tablename = $1 AND indexname LIKE 'ix_mw_%'`, table.TableName).Scan(&plainIndexes); err != nil {
		t.Fatalf("count indexes: %v", err)
	}
	if uniqueIndexes != 2 || plainIndexes != 1 {
		t.Fatalf("indexes unique=%d plain=%d, want 2/1", uniqueIndexes, plainIndexes)
	}
}
