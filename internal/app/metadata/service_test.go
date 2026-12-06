package metadata

import (
	"context"
	"testing"
	"time"

	"metaweave/internal/app/audit/audittest"
	"metaweave/internal/app/metadata/metadatatest"
	domain "metaweave/internal/domain/metadata"
)

func TestRegisterPackage(t *testing.T) {
	repo := metadatatest.NewRepository()
	auditRepo := audittest.NewRepository()
	svc := NewService(repo, auditRepo, nil)

	pkg, err := svc.RegisterPackage(context.Background(), domain.Package{
		Namespace: "core",
		Name:      "Core Kernel",
		Kind:      domain.PackageKindKernel,
	}, "tester")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	if pkg.ID == "" {
		t.Fatal("package id was not assigned")
	}
	if len(auditRepo.Records) != 1 {
		t.Fatalf("expected 1 audit record, got %d", len(auditRepo.Records))
	}
}

func TestRegisterPackageRequiresNamespace(t *testing.T) {
	repo := metadatatest.NewRepository()
	svc := NewService(repo, nil, nil)

	_, err := svc.RegisterPackage(context.Background(), domain.Package{Name: "No Namespace"}, "tester")
	if err == nil {
		t.Fatal("expected validation error")
	}
}

func TestPublishAndReadSchema(t *testing.T) {
	repo := metadatatest.NewRepository()
	auditRepo := audittest.NewRepository()
	svc := NewService(repo, auditRepo, nil)
	ctx := context.Background()

	pkg, err := svc.RegisterPackage(ctx, domain.Package{Namespace: "hr", Name: "HR", Kind: domain.PackageKindIndustry}, "tester")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	res, err := svc.RegisterResource(ctx, domain.Resource{
		PackageID:   pkg.ID,
		LogicalID:   "employee",
		Name:        "employee",
		Kind:        domain.ResourceKindEntity,
		Label:       "Employee",
		PluralLabel: "Employees",
	}, "tester")
	if err != nil {
		t.Fatalf("register resource: %v", err)
	}
	_, err = svc.RegisterField(ctx, domain.Field{
		ResourceID: res.ID,
		LogicalID:  "name",
		Name:       "name",
		Label:      "Name",
		FieldType:  domain.FieldTypeString,
		Required:   true,
	}, "tester")
	if err != nil {
		t.Fatalf("register field: %v", err)
	}

	_, err = svc.GetPublishedResourceSchema(ctx, "hr", "employee")
	if err != ErrNotPublished {
		t.Fatalf("expected not published, got %v", err)
	}

	_, err = svc.PublishPackage(ctx, pkg.ID, "1.0.0", "tester")
	if err != nil {
		t.Fatalf("publish package: %v", err)
	}

	schema, err := svc.GetPublishedResourceSchema(ctx, "hr", "employee")
	if err != nil {
		t.Fatalf("get published schema: %v", err)
	}
	if schema.Name != "employee" {
		t.Fatalf("unexpected resource name: %q", schema.Name)
	}
	if len(schema.Fields) != 1 {
		t.Fatalf("expected 1 field, got %d", len(schema.Fields))
	}
	if schema.Fields[0].Name != "name" {
		t.Fatalf("unexpected field name: %q", schema.Fields[0].Name)
	}
}

func TestPublishRejectsDuplicateFieldLogicalIDs(t *testing.T) {
	repo := metadatatest.NewRepository()
	svc := NewService(repo, nil, nil)
	ctx := context.Background()

	pkg, _ := svc.RegisterPackage(ctx, domain.Package{Namespace: "dup", Name: "Dup", Kind: domain.PackageKindIndustry}, "tester")
	res, _ := svc.RegisterResource(ctx, domain.Resource{PackageID: pkg.ID, LogicalID: "r", Name: "r", Kind: domain.ResourceKindEntity, Label: "R"}, "tester")
	svc.RegisterField(ctx, domain.Field{ResourceID: res.ID, LogicalID: "f", Name: "f", Label: "F", FieldType: domain.FieldTypeString}, "tester")
	svc.RegisterField(ctx, domain.Field{ResourceID: res.ID, LogicalID: "f", Name: "f2", Label: "F2", FieldType: domain.FieldTypeString}, "tester")

	_, err := svc.PublishPackage(ctx, pkg.ID, "1.0.0", "tester")
	if err == nil {
		t.Fatal("expected validation error for duplicate field logical ids")
	}
}

func TestServiceUsesProvidedClock(t *testing.T) {
	repo := metadatatest.NewRepository()
	svc := NewService(repo, nil, nil)
	fixed := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return fixed }

	pkg, err := svc.RegisterPackage(context.Background(), domain.Package{Namespace: "clock", Name: "Clock", Kind: domain.PackageKindKernel}, "tester")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	if !pkg.CreatedAt.Equal(fixed) {
		t.Fatalf("expected createdAt %v, got %v", fixed, pkg.CreatedAt)
	}
}
