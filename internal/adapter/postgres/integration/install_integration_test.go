//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

// TestPackageInstallLifecycle 针对真实 PostgreSQL 实例演练 S4-001 清单安装流程：
// 安装、停用、重新启用、仅扩展式升级、回滚以及安装日志。
func TestPackageInstallLifecycle(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	schemaApplier := docsvc.NewSchemaApplier(pool, postgresdoc.NewSchemaRepository(pool))
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier)

	ctx := context.Background()

	// 先安装 "core" 依赖包。
	coreManifest := domainmeta.Manifest{
		Namespace:   "core",
		Name:        "Core",
		PackageKind: domainmeta.PackageKindIndustry,
		Version:     "0.1.0",
	}
	if _, err := metaService.InstallPackage(ctx, marshalManifest(t, coreManifest), "admin"); err != nil {
		t.Fatalf("install core: %v", err)
	}

	// 安装依赖 core 的 "crm"。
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

	// 停用必须关闭运行时 schema 解析。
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

	// 仅扩展式升级：追加一个字段。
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

	// 回滚到首个已发布修订版本可恢复此前的 schema。
	// 安装日志条目携带它当时发布的修订版本。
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

	// 日志：安装 core、安装 crm、停用、重新启用、升级、回滚。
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
