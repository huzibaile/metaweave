package metadata

import (
	"strings"
	"testing"
)

func validManifest() *Manifest {
	return &Manifest{
		APIVersion:  ManifestAPIVersion,
		Kind:        ManifestKind,
		Namespace:   "crm",
		Name:        "CRM Core",
		PackageKind: PackageKindIndustry,
		Version:     "0.1.0",
		Dependencies: []ManifestDependency{
			{Namespace: "core", Range: ">=0.1.0 <0.2.0"},
		},
		Resources: []ManifestResource{
			{
				LogicalID: "customer",
				Name:      "Customer",
				Kind:      ResourceKindEntity,
				Fields: []ManifestField{
					{LogicalID: "name", Name: "Name", Type: FieldTypeString, Required: true},
					{LogicalID: "owner_id", Name: "Owner", Type: FieldTypeReference, Reference: "user"},
				},
			},
		},
		Relations: []ManifestRelation{
			{Name: "customer_owner", Source: "customer", Target: "customer", Kind: "self"},
		},
	}
}

func TestManifestValidateValid(t *testing.T) {
	if err := validManifest().Validate(); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
}

func TestManifestValidateEnvelope(t *testing.T) {
	m := validManifest()
	m.APIVersion = "v2"
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "apiVersion") {
		t.Fatalf("expected apiVersion error, got %v", err)
	}
	m = validManifest()
	m.Kind = "Widget"
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "kind") {
		t.Fatalf("expected kind error, got %v", err)
	}
}

func TestManifestValidateIdentity(t *testing.T) {
	m := validManifest()
	m.Namespace = "Bad-NS"
	if err := m.Validate(); err == nil {
		t.Fatal("invalid namespace accepted")
	}
	m = validManifest()
	m.Version = "1.2"
	if err := m.Validate(); err == nil {
		t.Fatal("invalid version accepted")
	}
	m = validManifest()
	m.PackageKind = PackageKindKernel
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "kernel") {
		t.Fatalf("kernel manifest must be rejected, got %v", err)
	}
	m = validManifest()
	m.PackageKind = PackageKindCustomerExtension
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "x_") {
		t.Fatalf("customer_extension without x_ prefix must be rejected, got %v", err)
	}
	m = validManifest()
	m.PackageKind = PackageKindCustomerExtension
	m.Namespace = "x_acme"
	if err := m.Validate(); err != nil {
		t.Fatalf("customer_extension with x_ prefix rejected: %v", err)
	}
}

func TestManifestValidateDependencies(t *testing.T) {
	m := validManifest()
	m.Dependencies = append(m.Dependencies, ManifestDependency{Namespace: "core", Range: "<1.0.0"})
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate dependency") {
		t.Fatalf("duplicate dependency accepted: %v", err)
	}
	m = validManifest()
	m.Dependencies = []ManifestDependency{{Namespace: "crm", Range: ">=0.1.0 <1.0.0"}}
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "itself") {
		t.Fatalf("self dependency accepted: %v", err)
	}
	m = validManifest()
	m.Dependencies = []ManifestDependency{{Namespace: "core", Range: ">=0.1.0"}}
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "upper bound") {
		t.Fatalf("range without upper bound accepted: %v", err)
	}
}

func TestManifestValidateResourcesAndFields(t *testing.T) {
	m := validManifest()
	dup := m.Resources[0]
	m.Resources = append(m.Resources, dup)
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate resource") {
		t.Fatalf("duplicate resource accepted: %v", err)
	}

	m = validManifest()
	m.Resources[0].Fields = append(m.Resources[0].Fields, m.Resources[0].Fields[0])
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate field") {
		t.Fatalf("duplicate field accepted: %v", err)
	}

	m = validManifest()
	m.Resources[0].Fields[1].Reference = ""
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "reference") {
		t.Fatalf("reference field without target accepted: %v", err)
	}

	m = validManifest()
	m.Resources[0].Fields[0].Formula = "1 + 1"
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "only formula") {
		t.Fatalf("non-formula field with expression accepted: %v", err)
	}

	m = validManifest()
	m.Resources[0].Fields = append(m.Resources[0].Fields,
		ManifestField{LogicalID: "total", Name: "Total", Type: FieldTypeFormula})
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "require an expression") {
		t.Fatalf("formula field without expression accepted: %v", err)
	}
}

func TestManifestValidateRelations(t *testing.T) {
	m := validManifest()
	m.Relations[0].Target = "missing"
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "not a resource") {
		t.Fatalf("relation to unknown resource accepted: %v", err)
	}
	m = validManifest()
	m.Relations = append(m.Relations, m.Relations[0])
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate relation") {
		t.Fatalf("duplicate relation name accepted: %v", err)
	}
}

func TestManifestValidateSeeds(t *testing.T) {
	seeded := func() *Manifest {
		m := validManifest()
		m.Seeds = &ManifestSeeds{
			Roles: []ManifestRole{{Key: "manager", Name: "CRM Manager"}},
			Grants: []ManifestGrant{
				{Role: "manager", Resource: "customer", Action: "document.update"},
			},
			Workflows: []ManifestWorkflow{
				{
					LogicalID:    "customer_lifecycle",
					Name:         "Customer lifecycle",
					Resource:     "customer",
					InitialState: "new",
					States: []ManifestWorkflowState{
						{Code: "new"},
						{Code: "done", Final: true},
					},
					Transitions: []ManifestWorkflowTransition{
						{Action: "finish", From: "new", To: "done"},
					},
				},
			},
		}
		return m
	}
	if err := seeded().Validate(); err != nil {
		t.Fatalf("valid seeds rejected: %v", err)
	}

	m := seeded()
	m.Seeds.Grants[0].Role = "missing"
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "not a role declared") {
		t.Fatalf("expected unknown role error, got %v", err)
	}

	m = seeded()
	m.Seeds.Grants[0].Resource = "invoice"
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "not a resource of this package") {
		t.Fatalf("expected unknown grant resource error, got %v", err)
	}

	m = seeded()
	m.Seeds.Grants[0].Effect = "maybe"
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "unsupported effect") {
		t.Fatalf("expected effect error, got %v", err)
	}

	m = seeded()
	m.Seeds.Workflows[0].Resource = "invoice"
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "not a resource of this package") {
		t.Fatalf("expected unknown workflow resource error, got %v", err)
	}

	m = seeded()
	m.Seeds.Workflows[0].Transitions = append(m.Seeds.Workflows[0].Transitions,
		ManifestWorkflowTransition{Action: "finish", From: "done", To: "new"})
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "final state") {
		t.Fatalf("expected final state error, got %v", err)
	}

	m = seeded()
	m.Seeds.Roles = append(m.Seeds.Roles, ManifestRole{Key: "manager", Name: "Duplicate"})
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate role key") {
		t.Fatalf("expected duplicate role error, got %v", err)
	}
}
