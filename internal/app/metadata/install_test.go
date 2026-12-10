package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"metaweave/internal/app/metadata/metadatatest"
	domain "metaweave/internal/domain/metadata"
)

func manifestJSON(t *testing.T, m *domain.Manifest) []byte {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return raw
}

func installSvc() (*Service, *metadatatest.Repository) {
	repo := metadatatest.NewRepository()
	return NewService(repo, nil, nil), repo
}

// testManifest returns a valid manifest for the crm package depending on a
// pre-installed core package.
func testManifest() *domain.Manifest {
	return &domain.Manifest{
		APIVersion:  domain.ManifestAPIVersion,
		Kind:        domain.ManifestKind,
		Namespace:   "crm",
		Name:        "CRM Core",
		PackageKind: domain.PackageKindIndustry,
		Version:     "0.1.0",
		Dependencies: []domain.ManifestDependency{
			{Namespace: "core", Range: ">=0.1.0 <0.2.0"},
		},
		Resources: []domain.ManifestResource{
			{
				LogicalID: "customer",
				Name:      "Customer",
				Kind:      domain.ResourceKindEntity,
				Fields: []domain.ManifestField{
					{LogicalID: "name", Name: "Name", Type: domain.FieldTypeString, Required: true},
					{LogicalID: "owner_id", Name: "Owner", Type: domain.FieldTypeReference, Reference: "customer"},
				},
			},
		},
	}
}

func TestInstallPackageFresh(t *testing.T) {
	svc, repo := installSvc()
	installDependency(t, svc)
	rec, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester")
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if rec.Operation != domain.InstallOpInstall || rec.Outcome != domain.InstallOutcomeSuccess {
		t.Fatalf("unexpected record: %+v", rec)
	}
	pkg, _ := repo.GetPackageByNamespace(context.Background(), "crm")
	if pkg == nil || pkg.Version != "0.1.0" {
		t.Fatalf("package not stored: %+v", pkg)
	}
	resources, _ := repo.ListResourcesByPackage(context.Background(), pkg.ID)
	if len(resources) != 1 || resources[0].LogicalID != "customer" {
		t.Fatalf("resources not synced: %+v", resources)
	}
	fields, _ := repo.ListFieldsByResource(context.Background(), resources[0].ID)
	if len(fields) != 2 {
		t.Fatalf("fields not synced: %+v", fields)
	}
	var owner *domain.Field
	for i := range fields {
		if fields[i].LogicalID == "owner_id" {
			owner = &fields[i]
		}
	}
	if owner == nil || owner.ReferenceResourceID != resources[0].ID {
		t.Fatalf("same-package reference not resolved: %+v", fields)
	}
	pub, _ := repo.GetPublishedRevision(context.Background(), pkg.ID)
	if pub == nil || pub.Version != "0.1.0" || pub.RevisionID != rec.RevisionID {
		t.Fatalf("not published: %+v", pub)
	}
}

func TestInstallPackageDependencyMissing(t *testing.T) {
	svc, _ := installSvc()
	_, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester")
	if !errors.Is(err, ErrDependencyNotSatisfied) {
		t.Fatalf("want ErrDependencyNotSatisfied, got %v", err)
	}
}

func installDependency(t *testing.T, svc *Service) {
	t.Helper()
	dep := &domain.Manifest{
		APIVersion: domain.ManifestAPIVersion, Kind: domain.ManifestKind,
		Namespace: "core", Name: "Core", PackageKind: domain.PackageKindCommon, Version: "0.1.0",
	}
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, dep), "tester"); err != nil {
		t.Fatalf("install dependency: %v", err)
	}
}

func TestInstallPackageDependencyVersionRange(t *testing.T) {
	svc, _ := installSvc()
	installDependency(t, svc)

	m := testManifest()
	m.Dependencies[0].Range = ">=0.2.0 <0.3.0"
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, m), "tester"); !errors.Is(err, ErrDependencyNotSatisfied) {
		t.Fatalf("out-of-range dependency accepted: %v", err)
	}

	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester"); err != nil {
		t.Fatalf("in-range dependency rejected: %v", err)
	}
}

func TestInstallPackageUpgradeRules(t *testing.T) {
	svc, repo := installSvc()
	installDependency(t, svc)
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester"); err != nil {
		t.Fatalf("install: %v", err)
	}

	base := testManifest()
	base.Version = "0.2.0"
	base.Dependencies = nil

	// Downgrade rejected. (Same-version idempotency has its own test.)
	downgrade := testManifest()
	downgrade.Version = "0.0.9"
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, downgrade), "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("downgrade accepted: %v", err)
	}
	// Kind change rejected.
	kindChange := testManifest()
	kindChange.Version = "0.2.0"
	kindChange.PackageKind = domain.PackageKindCommon
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, kindChange), "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("kind change accepted: %v", err)
	}
	// Field removal rejected.
	removeField := testManifest()
	removeField.Version = "0.2.0"
	removeField.Resources[0].Fields = removeField.Resources[0].Fields[:1]
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, removeField), "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("field removal accepted: %v", err)
	}
	// Type change rejected.
	typeChange := testManifest()
	typeChange.Version = "0.2.0"
	typeChange.Resources[0].Fields[0].Type = domain.FieldTypeText
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, typeChange), "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("type change accepted: %v", err)
	}
	// Required tightening rejected.
	tighten := testManifest()
	tighten.Version = "0.2.0"
	tighten.Resources[0].Fields[1].Required = true
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, tighten), "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("required tightening accepted: %v", err)
	}

	// Expand-only upgrade succeeds and journals an upgrade record.
	upgrade := testManifest()
	upgrade.Version = "0.2.0"
	upgrade.Resources[0].Fields = append(upgrade.Resources[0].Fields,
		domain.ManifestField{LogicalID: "email", Name: "Email", Type: domain.FieldTypeString})
	rec, err := svc.InstallPackage(context.Background(), manifestJSON(t, upgrade), "tester")
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if rec.Operation != domain.InstallOpUpgrade || rec.FromVersion != "0.1.0" || rec.ToVersion != "0.2.0" {
		t.Fatalf("unexpected upgrade record: %+v", rec)
	}
	pkg, _ := repo.GetPackageByNamespace(context.Background(), "crm")
	if pkg.Version != "0.2.0" {
		t.Fatalf("package version not updated: %+v", pkg)
	}
}

func TestInstallPackageFailedUpgradeJournaled(t *testing.T) {
	svc, _ := installSvc()
	installDependency(t, svc)
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester"); err != nil {
		t.Fatalf("install: %v", err)
	}

	bad := testManifest()
	bad.Version = "0.2.0"
	bad.Resources[0].Fields = append(bad.Resources[0].Fields,
		domain.ManifestField{LogicalID: "bad_ref", Name: "Bad", Type: domain.FieldTypeReference, Reference: "nonexistent"})
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, bad), "tester"); err == nil {
		t.Fatal("upgrade with unknown reference target succeeded")
	}

	records, err := svc.ListInstallRecords(context.Background(), "crm")
	if err != nil {
		t.Fatalf("list records: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("want 2 journal entries, got %d", len(records))
	}
	if records[0].Outcome != domain.InstallOutcomeFailed || records[0].Operation != domain.InstallOpUpgrade {
		t.Fatalf("failed upgrade not journaled first: %+v", records[0])
	}
	if records[1].Outcome != domain.InstallOutcomeSuccess {
		t.Fatalf("install entry missing: %+v", records[1])
	}
}

func TestDeactivateReactivate(t *testing.T) {
	svc, repo := installSvc()
	installDependency(t, svc)
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester"); err != nil {
		t.Fatalf("install: %v", err)
	}

	if _, err := svc.DeactivatePackage(context.Background(), "crm", "tester"); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	pkg, _ := repo.GetPackageByNamespace(context.Background(), "crm")
	if pkg.DisabledAt == nil {
		t.Fatal("package not marked disabled")
	}
	if _, err := svc.GetPublishedResourceSchema(context.Background(), "crm", "customer"); !errors.Is(err, ErrPackageDisabled) {
		t.Fatalf("runtime access not blocked: %v", err)
	}
	if _, err := svc.DeactivatePackage(context.Background(), "crm", "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("double deactivate accepted: %v", err)
	}

	// A disabled dependency blocks new installs that require it.
	blocked := testManifest()
	blocked.Namespace = "sales"
	blocked.Dependencies = []domain.ManifestDependency{{Namespace: "crm", Range: ">=0.1.0 <0.2.0"}}
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, blocked), "tester"); !errors.Is(err, ErrDependencyNotSatisfied) {
		t.Fatalf("install over disabled dependency accepted: %v", err)
	}

	if _, err := svc.ReactivatePackage(context.Background(), "crm", "tester"); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	pkg, _ = repo.GetPackageByNamespace(context.Background(), "crm")
	if pkg.DisabledAt != nil {
		t.Fatal("package still disabled after reactivation")
	}
	if _, err := svc.GetPublishedResourceSchema(context.Background(), "crm", "customer"); err != nil {
		t.Fatalf("runtime access not restored: %v", err)
	}
}

func TestRollbackPackage(t *testing.T) {
	svc, repo := installSvc()
	installDependency(t, svc)
	recV1, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester")
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	upgrade := testManifest()
	upgrade.Version = "0.2.0"
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, upgrade), "tester"); err != nil {
		t.Fatalf("upgrade: %v", err)
	}

	rec, err := svc.RollbackPackage(context.Background(), "crm", recV1.RevisionID, "tester")
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rec.Operation != domain.InstallOpRollback || rec.FromVersion != "0.2.0" || rec.ToVersion != "0.1.0" {
		t.Fatalf("unexpected rollback record: %+v", rec)
	}
	pkg, _ := repo.GetPackageByNamespace(context.Background(), "crm")
	if pkg.Version != "0.1.0" {
		t.Fatalf("package version not rolled back: %+v", pkg)
	}
	pub, _ := repo.GetPublishedRevision(context.Background(), pkg.ID)
	if pub.RevisionID != recV1.RevisionID {
		t.Fatalf("publish pointer not restored: %+v", pub)
	}
	// Rolling back again to the same revision is a no-op conflict.
	if _, err := svc.RollbackPackage(context.Background(), "crm", recV1.RevisionID, "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("rollback to current revision accepted: %v", err)
	}
}

func TestInstallPackageSameVersionIdempotent(t *testing.T) {
	svc, repo := installSvc()
	installDependency(t, svc)

	rec, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester")
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	revisionsBefore := len(repo.Revisions)

	// Same version, identical manifest: idempotent no-op success.
	again, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester")
	if err != nil {
		t.Fatalf("idempotent reinstall rejected: %v", err)
	}
	if again.Outcome != domain.InstallOutcomeSuccess || again.RevisionID != rec.RevisionID {
		t.Fatalf("unexpected no-op record: %+v", again)
	}
	if len(repo.Revisions) != revisionsBefore {
		t.Fatalf("no-op reinstall created a new revision")
	}

	// Same version, different content: conflict, journaled as failed.
	changed := testManifest()
	changed.Resources[0].Fields[0].Label = "Renamed"
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, changed), "tester"); !errors.Is(err, ErrInstallConflict) {
		t.Fatalf("same version different content accepted: %v", err)
	}
	records, err := svc.ListInstallRecords(context.Background(), "crm")
	if err != nil || len(records) != 3 {
		t.Fatalf("expected 3 journal entries, got %d (%v)", len(records), err)
	}
	if records[0].Outcome != domain.InstallOutcomeFailed {
		t.Fatalf("conflicting reinstall not journaled as failed: %+v", records[0])
	}
}

func TestInstallPackageFailureJournaledAndRetryable(t *testing.T) {
	svc, repo := installSvc()

	// Missing dependency on a first install: journaled against the draft row.
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester"); !errors.Is(err, ErrDependencyNotSatisfied) {
		t.Fatalf("missing dependency accepted: %v", err)
	}
	records, err := svc.ListInstallRecords(context.Background(), "crm")
	if err != nil || len(records) != 1 || records[0].Outcome != domain.InstallOutcomeFailed {
		t.Fatalf("dependency failure not journaled: %+v (%v)", records, err)
	}
	pkg, err := repo.GetPackageByNamespace(context.Background(), "crm")
	if err != nil || pkg == nil || pkg.Version != "" {
		t.Fatalf("draft package row missing or prematurely versioned: %+v", pkg)
	}

	// Retrying with the dependency in place succeeds on the same row.
	installDependency(t, svc)
	rec, err := svc.InstallPackage(context.Background(), manifestJSON(t, testManifest()), "tester")
	if err != nil {
		t.Fatalf("retry after failed install: %v", err)
	}
	if rec.PackageID != pkg.ID || rec.Operation != domain.InstallOpInstall {
		t.Fatalf("retry did not reuse the draft row: %+v", rec)
	}
}
