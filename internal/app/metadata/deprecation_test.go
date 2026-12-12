package metadata

import (
	"context"
	"errors"
	"testing"

	"github.com/huzibaile/metaweave/internal/app/metadata/metadatatest"
	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
)

func lifecycleManifest(version string) *domain.Manifest {
	return &domain.Manifest{
		APIVersion:  domain.ManifestAPIVersion,
		Kind:        domain.ManifestKind,
		Namespace:   "sales",
		Name:        "Sales",
		PackageKind: domain.PackageKindIndustry,
		Version:     version,
		Resources: []domain.ManifestResource{{
			LogicalID: "order",
			Name:      "Order",
			Kind:      domain.ResourceKindEntity,
			Fields: []domain.ManifestField{
				{LogicalID: "amount", Name: "Amount", Type: domain.FieldTypeDecimal},
				{LogicalID: "note", Name: "Note", Type: domain.FieldTypeString},
			},
		}},
	}
}

func installVersion(t *testing.T, svc *Service, m *domain.Manifest) *domain.InstallRecord {
	t.Helper()
	rec, err := svc.InstallPackage(context.Background(), manifestJSON(t, m), "tester")
	if err != nil {
		t.Fatalf("install %s: %v", m.Version, err)
	}
	return rec
}

func findField(t *testing.T, repo *metadatatest.Repository, pkgID, resourceLogical, fieldLogical string) (*domain.Field, string) {
	t.Helper()
	resources, err := repo.ListResourcesByPackage(context.Background(), pkgID)
	if err != nil {
		t.Fatalf("list resources: %v", err)
	}
	for i := range resources {
		if resources[i].LogicalID != resourceLogical {
			continue
		}
		fields, err := repo.ListFieldsByResource(context.Background(), resources[i].ID)
		if err != nil {
			t.Fatalf("list fields: %v", err)
		}
		for _, f := range fields {
			if f.LogicalID == fieldLogical {
				return &f, resources[i].ID
			}
		}
		return nil, resources[i].ID
	}
	return nil, ""
}

func TestFieldRemovalRequiresDeprecationAndDeclaration(t *testing.T) {
	svc, repo := installSvc()
	ctx := context.Background()
	installVersion(t, svc, lifecycleManifest("1.0.0"))

	// 未弃用直接删除：拒绝。
	removed := lifecycleManifest("1.2.0")
	removed.Resources[0].Fields = removed.Resources[0].Fields[:1]
	removed.RemovedFields = []string{"order.note"}
	_, err := svc.InstallPackage(ctx, manifestJSON(t, removed), "tester")
	if !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("expected conflict for undeprecated removal, got %v", err)
	}

	// 先弃用。
	deprecated := lifecycleManifest("1.1.0")
	deprecated.DeprecatedFields = []string{"order.note"}
	installVersion(t, svc, deprecated)
	pkg, _ := repo.GetPackageByNamespace(ctx, "sales")
	field, _ := findField(t, repo, pkg.ID, "order", "note")
	if field == nil || !field.Deprecated {
		t.Fatalf("field should be marked deprecated: %+v", field)
	}

	// 有数据且未允许清理：拒绝。
	table := domain.PhysicalTableName("sales", "order")
	repo.FieldValues[table] = map[string]int64{"note": 2}
	if _, err := svc.InstallPackage(ctx, manifestJSON(t, removed), "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("expected data conflict, got %v", err)
	}

	// 允许清理：删除字段并清空数据。
	removed.PurgeRemovedData = true
	installVersion(t, svc, removed)
	if field, _ := findField(t, repo, pkg.ID, "order", "note"); field != nil {
		t.Fatalf("field should be removed: %+v", field)
	}
	if got := repo.FieldValues[table]["note"]; got != 0 {
		t.Fatalf("field values should be cleared, got %d", got)
	}
}

func TestFieldRemovalRequiresDeclaration(t *testing.T) {
	svc, _ := installSvc()
	ctx := context.Background()
	installVersion(t, svc, lifecycleManifest("1.0.0"))
	removed := lifecycleManifest("1.1.0")
	removed.Resources[0].Fields = removed.Resources[0].Fields[:1]
	if _, err := svc.InstallPackage(ctx, manifestJSON(t, removed), "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("expected undeclared removal conflict, got %v", err)
	}
}

func TestResourceRemovalRequiresNoDocumentsAndRestoresOnRollback(t *testing.T) {
	svc, repo := installSvc()
	ctx := context.Background()
	installVersion(t, svc, lifecycleManifest("1.0.0"))

	deprecated := lifecycleManifest("1.1.0")
	deprecated.DeprecatedResources = []string{"order"}
	deprecatedRev := installVersion(t, svc, deprecated)

	removed := &domain.Manifest{
		APIVersion:       domain.ManifestAPIVersion,
		Kind:             domain.ManifestKind,
		Namespace:        "sales",
		Name:             "Sales",
		PackageKind:      domain.PackageKindIndustry,
		Version:          "1.2.0",
		RemovedResources: []string{"order"},
	}
	pkg, _ := repo.GetPackageByNamespace(ctx, "sales")
	table := domain.PhysicalTableName("sales", "order")
	repo.DocumentCounts[table] = 1
	if _, err := svc.InstallPackage(ctx, manifestJSON(t, removed), "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("expected document conflict, got %v", err)
	}

	repo.DocumentCounts[table] = 0
	installVersion(t, svc, removed)
	resources, _ := repo.ListResourcesByPackage(ctx, pkg.ID)
	if len(resources) != 0 {
		t.Fatalf("resource should be removed: %+v", resources)
	}

	if _, err := svc.RollbackPackage(ctx, "sales", deprecatedRev.RevisionID, "tester"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	resources, _ = repo.ListResourcesByPackage(ctx, pkg.ID)
	if len(resources) != 1 || resources[0].LogicalID != "order" {
		t.Fatalf("rollback should restore resource: %+v", resources)
	}
	if len(resources) > 0 {
		fields, _ := repo.ListFieldsByResource(ctx, resources[0].ID)
		if len(fields) != 2 {
			t.Fatalf("rollback should restore fields: %+v", fields)
		}
	}
}

func TestManifestLifecycleValidation(t *testing.T) {
	base := lifecycleManifest("1.0.0")
	base.RemovedFields = []string{"order.note"}
	base.Resources[0].Fields = base.Resources[0].Fields[:1]
	if err := base.Validate(); err != nil {
		t.Fatalf("valid removed field rejected: %v", err)
	}
	base.DeprecatedFields = []string{"order.note"}
	if err := base.Validate(); err == nil {
		t.Fatal("expected deprecated+removed conflict")
	}
	bad := lifecycleManifest("1.0.0")
	bad.RemovedFields = []string{"order"}
	if err := bad.Validate(); err == nil {
		t.Fatal("expected malformed removed field error")
	}
	bad = lifecycleManifest("1.0.0")
	bad.DeprecatedResources = []string{"nope"}
	if err := bad.Validate(); err == nil {
		t.Fatal("expected unknown deprecated resource error")
	}
}

func TestResourceRemovalBlockedByActions(t *testing.T) {
	svc, repo := installSvc()
	ctx := context.Background()
	installVersion(t, svc, lifecycleManifest("1.0.0"))

	pkg, _ := repo.GetPackageByNamespace(ctx, "sales")
	resources, _ := repo.ListResourcesByPackage(ctx, pkg.ID)
	if len(resources) != 1 {
		t.Fatalf("resources = %+v", resources)
	}
	repo.ActionCounts[resources[0].ID] = 2

	deprecated := lifecycleManifest("1.1.0")
	deprecated.DeprecatedResources = []string{"order"}
	if _, err := svc.InstallPackage(ctx, manifestJSON(t, deprecated), "tester"); err != nil {
		t.Fatalf("deprecate: %v", err)
	}
	removed := &domain.Manifest{
		APIVersion: domain.ManifestAPIVersion, Kind: domain.ManifestKind,
		Namespace: "sales", Name: "Sales", PackageKind: domain.PackageKindIndustry,
		Version: "1.2.0", RemovedResources: []string{"order"},
	}
	if _, err := svc.InstallPackage(ctx, manifestJSON(t, removed), "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("expected action conflict, got %v", err)
	}
	repo.ActionCounts[resources[0].ID] = 0
	installVersion(t, svc, removed)
	if res, _ := repo.GetResourceByLogicalID(ctx, pkg.ID, "order"); res != nil {
		t.Fatalf("resource should be removed: %+v", res)
	}
}
