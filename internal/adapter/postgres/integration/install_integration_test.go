//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	postgresaudit "metaweave/internal/adapter/postgres/audit"
	postgresdoc "metaweave/internal/adapter/postgres/document"
	postgresmeta "metaweave/internal/adapter/postgres/metadata"
	auditsvc "metaweave/internal/app/audit"
	docsvc "metaweave/internal/app/document"
	appsvc "metaweave/internal/app/metadata"
	domainmeta "metaweave/internal/domain/metadata"
)

// TestPackageInstallLifecycle exercises the S4-001 manifest installation flow
// against a real PostgreSQL instance: install, deactivate, reactivate,
// expand-only upgrade, rollback, and the install journal.
func TestPackageInstallLifecycle(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	schemaApplier := docsvc.NewSchemaApplier(pool, postgresdoc.NewSchemaRepository(pool))
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier)

	ctx := context.Background()

	// Install the "core" dependency package first.
	coreManifest := domainmeta.Manifest{
		Namespace:   "core",
		Name:        "Core",
		PackageKind: domainmeta.PackageKindIndustry,
		Version:     "0.1.0",
	}
	if _, err := metaService.InstallPackage(ctx, marshalManifest(t, coreManifest), "admin"); err != nil {
		t.Fatalf("install core: %v", err)
	}

	// Install "crm" with a dependency on core.
	crm := crmInstallManifest("0.1.0", nil)
	rec, err := metaService.InstallPackage(ctx, marshalManifest(t, crm), "admin")
	if err != nil {
		t.Fatalf("install crm: %v", err)
	}
	if rec.Operation != domainmeta.InstallOpInstall || rec.Outcome != domainmeta.InstallOutcomeSuccess {
		t.Fatalf("unexpected install record: %+v", rec)
	}

	schema, err := metaService.GetPublishedResourceSchema(ctx, "crm", "account")
	if err != nil {
		t.Fatalf("get published schema: %v", err)
	}
	if len(schema.Fields) != 2 {
		t.Fatalf("expected 2 fields, got %+v", schema.Fields)
	}

	// Deactivation must close the runtime schema resolution.
	if _, err := metaService.DeactivatePackage(ctx, "crm", "admin"); err != nil {
		t.Fatalf("deactivate crm: %v", err)
	}
	if _, err := metaService.GetPublishedResourceSchema(ctx, "crm", "account"); !errors.Is(err, appsvc.ErrPackageDisabled) {
		t.Fatalf("expected ErrPackageDisabled, got %v", err)
	}
	if _, err := metaService.ReactivatePackage(ctx, "crm", "admin"); err != nil {
		t.Fatalf("reactivate crm: %v", err)
	}
	if _, err := metaService.GetPublishedResourceSchema(ctx, "crm", "account"); err != nil {
		t.Fatalf("schema after reactivate: %v", err)
	}

	// Expand-only upgrade: append one field.
	extra := []domainmeta.ManifestField{{
		LogicalID: "industry",
		Name:      "industry",
		Label:     "Industry",
		Type:      domainmeta.FieldTypeString,
	}}
	upgradeRec, err := metaService.InstallPackage(ctx, marshalManifest(t, crmInstallManifest("0.2.0", extra)), "admin")
	if err != nil {
		t.Fatalf("upgrade crm: %v", err)
	}
	if upgradeRec.Operation != domainmeta.InstallOpUpgrade || upgradeRec.FromVersion != "0.1.0" {
		t.Fatalf("unexpected upgrade record: %+v", upgradeRec)
	}
	schema, err = metaService.GetPublishedResourceSchema(ctx, "crm", "account")
	if err != nil {
		t.Fatalf("get schema after upgrade: %v", err)
	}
	if len(schema.Fields) != 3 {
		t.Fatalf("expected 3 fields after upgrade, got %+v", schema.Fields)
	}

	// Rollback to the first published revision restores the prior schema.
	// The install journal entry carries the revision it published.
	if rec.RevisionID == "" {
		t.Fatalf("install record missing revision id: %+v", rec)
	}
	rollbackRec, err := metaService.RollbackPackage(ctx, "crm", rec.RevisionID, "admin")
	if err != nil {
		t.Fatalf("rollback crm: %v", err)
	}
	if rollbackRec.Operation != domainmeta.InstallOpRollback {
		t.Fatalf("unexpected rollback record: %+v", rollbackRec)
	}
	schema, err = metaService.GetPublishedResourceSchema(ctx, "crm", "account")
	if err != nil {
		t.Fatalf("get schema after rollback: %v", err)
	}
	if len(schema.Fields) != 2 {
		t.Fatalf("expected 2 fields after rollback, got %+v", schema.Fields)
	}

	// Journal: install core, install crm, deactivate, reactivate, upgrade, rollback.
	records, err := metaService.ListInstallRecords(ctx, "crm")
	if err != nil {
		t.Fatalf("list install records: %v", err)
	}
	if len(records) != 5 {
		t.Fatalf("expected 5 crm install records, got %d", len(records))
	}
	if records[0].Operation != domainmeta.InstallOpRollback {
		t.Fatalf("expected newest record to be rollback, got %s", records[0].Operation)
	}
}

func crmInstallManifest(version string, extra []domainmeta.ManifestField) domainmeta.Manifest {
	fields := []domainmeta.ManifestField{
		{LogicalID: "name", Name: "name", Label: "Name", Type: domainmeta.FieldTypeString, Required: true},
		{LogicalID: "owner_id", Name: "owner_id", Label: "Owner", Type: domainmeta.FieldTypeReference, Reference: "account"},
	}
	fields = append(fields, extra...)
	return domainmeta.Manifest{
		Namespace:   "crm",
		Name:        "CRM",
		PackageKind: domainmeta.PackageKindIndustry,
		Version:     version,
		Dependencies: []domainmeta.ManifestDependency{
			{Namespace: "core", Range: ">=0.1.0 <0.2.0"},
		},
		Resources: []domainmeta.ManifestResource{{
			LogicalID:   "account",
			Name:        "account",
			Kind:        domainmeta.ResourceKindEntity,
			Label:       "Account",
			PluralLabel: "Accounts",
			Fields:      fields,
		}},
	}
}

func marshalManifest(t *testing.T, m domainmeta.Manifest) []byte {
	t.Helper()
	m.APIVersion = domainmeta.ManifestAPIVersion
	m.Kind = domainmeta.ManifestKind
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return raw
}
