//go:build integration

package integration

import (
	"context"
	"fmt"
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

func lifecycleManifest(version string, fields []domainmeta.ManifestField) domainmeta.Manifest {
	return domainmeta.Manifest{
		APIVersion:  domainmeta.ManifestAPIVersion,
		Kind:        domainmeta.ManifestKind,
		Namespace:   "lc",
		Name:        "Lifecycle",
		PackageKind: domainmeta.PackageKindIndustry,
		Version:     version,
		Resources: []domainmeta.ManifestResource{{
			LogicalID: "ticket",
			Name:      "Ticket",
			Kind:      domainmeta.ResourceKindEntity,
			Fields:    fields,
		}},
	}
}

func TestPackageFieldRemovalAndRollback(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	metaService := appsvc.NewService(metaRepo, auditService, docsvc.NewSchemaApplier(pool, docSchemaRepo))
	docService := docsvc.NewService(docSchemaRepo, postgresdoc.NewRecordRepository(pool), auditService)
	ctx := context.Background()

	fields := []domainmeta.ManifestField{
		{LogicalID: "code", Name: "Code", Type: domainmeta.FieldTypeString, Required: true},
		{LogicalID: "note", Name: "Note", Type: domainmeta.FieldTypeString},
	}
	if _, err := metaService.InstallPackage(ctx, marshalManifest(t, lifecycleManifest("1.0.0", fields)), "admin"); err != nil {
		t.Fatalf("install v1: %v", err)
	}
	pkg, err := metaRepo.GetPackageByNamespace(ctx, "lc")
	if err != nil || pkg == nil {
		t.Fatalf("package: %v %v", pkg, err)
	}
	resources, err := metaRepo.ListResourcesByPackage(ctx, pkg.ID)
	if err != nil || len(resources) != 1 {
		t.Fatalf("resources: %+v %v", resources, err)
	}
	table, err := docSchemaRepo.GetTable(ctx, resources[0].ID, "")
	if err != nil || table == nil {
		t.Fatalf("table: %v %v", table, err)
	}
	if _, err := docService.Create(ctx, table, domaindoc.CreateInput{
		Data: map[string]any{"code": "T-1", "note": "keep me"}, Actor: "admin",
	}); err != nil {
		t.Fatalf("create document: %v", err)
	}

	// 先弃用 note。
	deprecated := lifecycleManifest("1.1.0", fields)
	deprecated.DeprecatedFields = []string{"ticket.note"}
	deprecatedRec, err := metaService.InstallPackage(ctx, marshalManifest(t, deprecated), "admin")
	if err != nil {
		t.Fatalf("deprecate: %v", err)
	}

	// 删除有数据的字段且不允许清理：拒绝。
	withoutNote := lifecycleManifest("1.2.0", fields[:1])
	withoutNote.RemovedFields = []string{"ticket.note"}
	if _, err := metaService.InstallPackage(ctx, marshalManifest(t, withoutNote), "admin"); err == nil {
		t.Fatal("expected conflict for field with data")
	}

	// 显式清理后升级成功，JSONB 键被移除。
	withoutNote.PurgeRemovedData = true
	if _, err := metaService.InstallPackage(ctx, marshalManifest(t, withoutNote), "admin"); err != nil {
		t.Fatalf("purge removal: %v", err)
	}
	var present bool
	if err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT data ? 'note' FROM %q LIMIT 1`, table.TableName)).Scan(&present); err != nil {
		t.Fatalf("check data: %v", err)
	}
	if present {
		t.Fatal("removed field key should be cleared")
	}
	fieldsAfter, err := metaRepo.ListFieldsByResource(ctx, resources[0].ID)
	if err != nil || len(fieldsAfter) != 1 {
		t.Fatalf("fields after removal: %+v %v", fieldsAfter, err)
	}

	// 回滚恢复被删除字段的元数据。
	if _, err := metaService.RollbackPackage(ctx, "lc", deprecatedRec.RevisionID, "admin"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	fieldsAfter, err = metaRepo.ListFieldsByResource(ctx, resources[0].ID)
	if err != nil || len(fieldsAfter) != 2 {
		t.Fatalf("fields after rollback: %+v %v", fieldsAfter, err)
	}
	if table, err := docSchemaRepo.GetTable(ctx, resources[0].ID, deprecatedRec.RevisionID); err != nil || table == nil || len(table.Columns) != 2 {
		t.Fatalf("rollback should restore column mappings: %+v %v", table, err)
	}
}

func TestPackageResourceRemovalAndRollback(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	metaService := appsvc.NewService(metaRepo, auditService, docsvc.NewSchemaApplier(pool, docSchemaRepo))
	ctx := context.Background()

	fields := []domainmeta.ManifestField{{LogicalID: "code", Name: "Code", Type: domainmeta.FieldTypeString}}
	m := lifecycleManifest("1.0.0", fields)
	m.Namespace = "lcr"
	if _, err := metaService.InstallPackage(ctx, marshalManifest(t, m), "admin"); err != nil {
		t.Fatalf("install: %v", err)
	}
	deprecated := m
	deprecated.Version = "1.1.0"
	deprecated.DeprecatedResources = []string{"ticket"}
	deprecatedRec, err := metaService.InstallPackage(ctx, marshalManifest(t, deprecated), "admin")
	if err != nil {
		t.Fatalf("deprecate: %v", err)
	}
	removed := domainmeta.Manifest{
		APIVersion: domainmeta.ManifestAPIVersion, Kind: domainmeta.ManifestKind,
		Namespace: "lcr", Name: "Lifecycle", PackageKind: domainmeta.PackageKindIndustry,
		Version: "1.2.0", RemovedResources: []string{"ticket"},
	}
	if _, err := metaService.InstallPackage(ctx, marshalManifest(t, removed), "admin"); err != nil {
		t.Fatalf("remove resource: %v", err)
	}
	pkg, _ := metaRepo.GetPackageByNamespace(ctx, "lcr")
	resources, err := metaRepo.ListResourcesByPackage(ctx, pkg.ID)
	if err != nil || len(resources) != 0 {
		t.Fatalf("resource should be removed: %+v %v", resources, err)
	}

	if _, err := metaService.RollbackPackage(ctx, "lcr", deprecatedRec.RevisionID, "admin"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	resources, err = metaRepo.ListResourcesByPackage(ctx, pkg.ID)
	if err != nil || len(resources) != 1 || resources[0].LogicalID != "ticket" {
		t.Fatalf("rollback should restore resource: %+v %v", resources, err)
	}
	fieldsAfter, err := metaRepo.ListFieldsByResource(ctx, resources[0].ID)
	if err != nil || len(fieldsAfter) != 1 {
		t.Fatalf("rollback should restore fields: %+v %v", fieldsAfter, err)
	}
	if table, err := docSchemaRepo.GetTable(ctx, resources[0].ID, deprecatedRec.RevisionID); err != nil || table == nil {
		t.Fatalf("rollback should restore physical mapping: %+v %v", table, err)
	}
}
