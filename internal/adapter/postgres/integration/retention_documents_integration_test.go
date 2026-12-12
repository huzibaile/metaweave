//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	postgresretention "github.com/huzibaile/metaweave/internal/adapter/postgres/retention"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

func TestRetentionStoreDeletesOnlyExpiredSoftDeletedDocuments(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	ctx := context.Background()

	metaRepo := postgresmeta.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	metaService := appsvc.NewService(metaRepo, auditService, docsvc.NewSchemaApplier(pool, docSchemaRepo))

	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "retdoc", Name: "Retention Docs", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("package: %v", err)
	}
	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID, LogicalID: "note", Name: "note", Kind: domainmeta.ResourceKindEntity, Label: "Note",
	}, "admin")
	if err != nil {
		t.Fatalf("resource: %v", err)
	}
	if _, err := metaService.RegisterField(ctx, domainmeta.Field{
		ResourceID: res.ID, LogicalID: "title", Name: "title", Label: "Title", FieldType: domainmeta.FieldTypeString,
	}, "admin"); err != nil {
		t.Fatalf("field: %v", err)
	}
	if _, err := metaService.PublishPackage(ctx, pkg.ID, "1.0.0", "admin"); err != nil {
		t.Fatalf("publish: %v", err)
	}
	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil || table == nil {
		t.Fatalf("table: %v", err)
	}

	old := time.Now().Add(-48 * time.Hour)
	recent := time.Now().Add(-time.Hour)
	insert := func(deletedAt *time.Time) {
		t.Helper()
		query := "INSERT INTO " + pgx.Identifier{table.TableName}.Sanitize() +
			` (resource_id, data, deleted_at) VALUES ($1, '{"title":"x"}'::jsonb, $2)`
		if _, err := pool.Exec(ctx, query, res.ID, deletedAt); err != nil {
			t.Fatalf("insert document: %v", err)
		}
	}
	insert(&old)
	insert(&old)
	insert(&recent)
	insert(nil)

	store := postgresretention.NewStore(pool)
	deleted, err := store.DeleteDocumentsBefore(ctx, time.Now().Add(-24*time.Hour), 100)
	if err != nil {
		t.Fatalf("delete documents: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}
	count := func(where string) int {
		t.Helper()
		var got int
		query := "SELECT count(*) FROM " + pgx.Identifier{table.TableName}.Sanitize() + " WHERE " + where
		if err := pool.QueryRow(ctx, query).Scan(&got); err != nil {
			t.Fatalf("count: %v", err)
		}
		return got
	}
	if got := count("deleted_at IS NOT NULL"); got != 1 {
		t.Fatalf("remaining deleted = %d, want 1 (recent only)", got)
	}
	if got := count("deleted_at IS NULL"); got != 1 {
		t.Fatalf("active documents = %d, want 1", got)
	}
}
