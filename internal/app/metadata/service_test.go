package metadata

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/huzibaile/metaweave/internal/app/audit/audittest"
	"github.com/huzibaile/metaweave/internal/app/metadata/metadatatest"
	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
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

func TestRegisterPackageRejectsUnsafeNamespace(t *testing.T) {
	svc := NewService(metadatatest.NewRepository(), audittest.NewRepository(), nil)
	_, err := svc.RegisterPackage(context.Background(), domain.Package{
		Namespace: `crm"; DROP TABLE mw_package; --`,
		Name:      "CRM",
	}, "tester")
	if err == nil {
		t.Fatal("expected invalid identifier error")
	}
}

func TestRegisterFieldValidatesFormula(t *testing.T) {
	repo := metadatatest.NewRepository()
	svc := NewService(repo, audittest.NewRepository(), nil)
	pkg, _ := svc.RegisterPackage(context.Background(), domain.Package{Namespace: "sales", Name: "Sales", Kind: domain.PackageKindIndustry}, "tester")
	res, _ := svc.RegisterResource(context.Background(), domain.Resource{PackageID: pkg.ID, LogicalID: "order", Name: "Order", Kind: domain.ResourceKindEntity}, "tester")

	if _, err := svc.RegisterField(context.Background(), domain.Field{
		ResourceID: res.ID, LogicalID: "total", Name: "Total", FieldType: domain.FieldTypeFormula,
	}, "tester"); err == nil {
		t.Fatal("expected formula field without expression to fail")
	}
	if _, err := svc.RegisterField(context.Background(), domain.Field{
		ResourceID: res.ID, LogicalID: "amount", Name: "Amount", FieldType: domain.FieldTypeDecimal, Formula: "1 + 1",
	}, "tester"); err == nil {
		t.Fatal("expected non-formula field with expression to fail")
	}
	if _, err := svc.RegisterField(context.Background(), domain.Field{
		ResourceID: res.ID, LogicalID: "total", Name: "Total", FieldType: domain.FieldTypeFormula, Formula: "amount * 2",
	}, "tester"); err != nil {
		t.Fatalf("valid formula field: %v", err)
	}
	if _, err := svc.RegisterField(context.Background(), domain.Field{
		ResourceID: res.ID, LogicalID: "secret", Name: "Secret", FieldType: domain.FieldTypeString, ReadPermission: "bad permission",
	}, "tester"); err == nil {
		t.Fatal("expected invalid read permission to fail")
	}
	if _, err := svc.RegisterField(context.Background(), domain.Field{
		ResourceID: res.ID, LogicalID: "secret", Name: "Secret", FieldType: domain.FieldTypeString, WritePermission: "secret.write",
	}, "tester"); err != nil {
		t.Fatalf("valid write permission: %v", err)
	}
}

func TestValidateForPublishRejectsUnknownFormulaRef(t *testing.T) {
	pkg := &domain.PublishedPackage{
		Fields: []domain.Field{
			{ResourceID: "r1", LogicalID: "total", FieldType: domain.FieldTypeFormula, Formula: "missing * 2"},
			{ResourceID: "r1", LogicalID: "amount", FieldType: domain.FieldTypeDecimal},
		},
	}
	if err := validateForPublish(pkg); err == nil {
		t.Fatal("expected unknown reference to fail")
	}
}

func TestValidateForPublishRejectsCycle(t *testing.T) {
	pkg := &domain.PublishedPackage{
		Fields: []domain.Field{
			{ResourceID: "r1", LogicalID: "a", FieldType: domain.FieldTypeFormula, Formula: "b + 1"},
			{ResourceID: "r1", LogicalID: "b", FieldType: domain.FieldTypeFormula, Formula: "a + 1"},
		},
	}
	if err := validateForPublish(pkg); err == nil {
		t.Fatal("expected cycle to fail")
	}
}

func TestValidateForPublishAcceptsAcyclicFormulas(t *testing.T) {
	pkg := &domain.PublishedPackage{
		Fields: []domain.Field{
			{ResourceID: "r1", LogicalID: "a", FieldType: domain.FieldTypeInteger},
			{ResourceID: "r1", LogicalID: "b", FieldType: domain.FieldTypeFormula, Formula: "a + 1"},
			{ResourceID: "r1", LogicalID: "c", FieldType: domain.FieldTypeFormula, Formula: "b * 2"},
		},
	}
	if err := validateForPublish(pkg); err != nil {
		t.Fatalf("expected valid formulas: %v", err)
	}
}

func TestFieldToMapExposesDefaultValue(t *testing.T) {
	mapped := fieldToMap(domain.Field{LogicalID: "qty", FieldType: domain.FieldTypeInteger, DefaultValue: "5"})
	if mapped["defaultValue"] != "5" {
		t.Fatalf("defaultValue = %#v", mapped["defaultValue"])
	}
}

func TestValidateForPublishRejectsFormulaIndexes(t *testing.T) {
	pkg := &domain.PublishedPackage{
		Fields: []domain.Field{
			{ResourceID: "r1", LogicalID: "amount", FieldType: domain.FieldTypeDecimal},
			{ResourceID: "r1", LogicalID: "total", FieldType: domain.FieldTypeFormula, Formula: "amount * 2", Unique: true},
		},
	}
	if err := validateForPublish(pkg); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "cannot be unique or indexed") {
		t.Fatalf("err = %v, want formula index validation", err)
	}
}

func TestValidateForPublishRejectsRelationFieldCollision(t *testing.T) {
	pkg := &domain.PublishedPackage{
		Resources: []domain.Resource{{ID: "r1", LogicalID: "order"}},
		Fields:    []domain.Field{{ResourceID: "r1", LogicalID: "lines", FieldType: domain.FieldTypeString}},
		Relations: []domain.Relation{{Name: "lines", SourceResourceID: "r1", TargetResourceID: "r2"}},
	}
	if err := validateForPublish(pkg); !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "collides") {
		t.Fatalf("err = %v, want relation collision validation", err)
	}
}
