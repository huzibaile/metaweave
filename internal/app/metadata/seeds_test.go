package metadata

import (
	"context"
	"testing"

	"github.com/huzibaile/metaweave/internal/app/metadata/metadatatest"
	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
)

type seedCall struct {
	kind        string
	roleKey     string
	description string
	resource    string
	action      string
	workflow    string
}

type fakeSeedSink struct {
	calls []seedCall
}

func (f *fakeSeedSink) UpsertRole(ctx context.Context, role domain.ManifestRole, actor string) (string, error) {
	f.calls = append(f.calls, seedCall{kind: "role", roleKey: role.Key, description: role.Description})
	return "role-" + role.Key, nil
}

func (f *fakeSeedSink) UpsertGrant(ctx context.Context, roleID, resourceID string, grant domain.ManifestGrant, actor string) error {
	f.calls = append(f.calls, seedCall{kind: "grant", roleKey: roleID, resource: resourceID, action: grant.Action})
	return nil
}

func (f *fakeSeedSink) UpsertWorkflow(ctx context.Context, resourceID string, def domain.ManifestWorkflow, actor string) error {
	f.calls = append(f.calls, seedCall{kind: "workflow", resource: resourceID, workflow: def.LogicalID})
	return nil
}

func (f *fakeSeedSink) count(kind string) int {
	n := 0
	for _, c := range f.calls {
		if c.kind == kind {
			n++
		}
	}
	return n
}

func seededManifest() *domain.Manifest {
	m := testManifest()
	m.Seeds = &domain.ManifestSeeds{
		Roles: []domain.ManifestRole{
			{Key: "manager", Name: "CRM Manager", Description: "manages customers"},
		},
		Grants: []domain.ManifestGrant{
			{Role: "manager", Resource: "customer", Action: "document.create", Effect: domain.ManifestEffectAllow},
		},
		Workflows: []domain.ManifestWorkflow{
			{
				LogicalID:    "customer_approval",
				Name:         "Customer approval",
				Resource:     "customer",
				InitialState: "draft",
				States: []domain.ManifestWorkflowState{
					{Code: "draft", Name: "Draft"},
					{Code: "approved", Name: "Approved", Final: true},
				},
				Transitions: []domain.ManifestWorkflowTransition{
					{Action: "approve", From: "draft", To: "approved"},
				},
			},
		},
	}
	return m
}

func TestInstallPackageSeedsInstalled(t *testing.T) {
	repo := metadatatest.NewRepository()
	sink := &fakeSeedSink{}
	svc := NewService(repo, nil, nil, WithSeedSink(sink))
	installDependency(t, svc)

	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, seededManifest()), "tester"); err != nil {
		t.Fatalf("install: %v", err)
	}
	if got := sink.count("role"); got != 1 {
		t.Fatalf("role upserts = %d, want 1", got)
	}
	if got := sink.count("grant"); got != 1 {
		t.Fatalf("grant upserts = %d, want 1", got)
	}
	if got := sink.count("workflow"); got != 1 {
		t.Fatalf("workflow upserts = %d, want 1", got)
	}
	for _, c := range sink.calls {
		if c.kind == "role" && c.roleKey != "manager" {
			t.Fatalf("role key = %q", c.roleKey)
		}
		if c.kind == "workflow" && c.resource == "" {
			t.Fatal("workflow resource ID was not resolved")
		}
		if c.kind == "grant" && c.roleKey != "role-manager" {
			t.Fatalf("grant role ID = %q", c.roleKey)
		}
	}
}

func TestInstallPackageSeedsRequireSink(t *testing.T) {
	svc, _ := installSvc()
	installDependency(t, svc)
	_, err := svc.InstallPackage(context.Background(), manifestJSON(t, seededManifest()), "tester")
	if err == nil {
		t.Fatal("expected error when seeds are declared without a seed sink")
	}
}

func TestRollbackReappliesSeeds(t *testing.T) {
	repo := metadatatest.NewRepository()
	sink := &fakeSeedSink{}
	svc := NewService(repo, nil, nil, WithSeedSink(sink))
	installDependency(t, svc)

	first, err := svc.InstallPackage(context.Background(), manifestJSON(t, seededManifest()), "tester")
	if err != nil {
		t.Fatalf("install v0.1.0: %v", err)
	}

	upgraded := seededManifest()
	upgraded.Version = "0.2.0"
	upgraded.Seeds.Roles[0].Description = "manages customers and partners"
	if _, err := svc.InstallPackage(context.Background(), manifestJSON(t, upgraded), "tester"); err != nil {
		t.Fatalf("upgrade v0.2.0: %v", err)
	}

	if _, err := svc.RollbackPackage(context.Background(), "crm", first.RevisionID, "tester"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	roles := 0
	var lastDescription string
	for _, c := range sink.calls {
		if c.kind == "role" {
			roles++
			lastDescription = c.description
		}
	}
	if roles != 3 {
		t.Fatalf("role seeds applied %d times, want 3 (install, upgrade, rollback)", roles)
	}
	if lastDescription != "manages customers" {
		t.Fatalf("rollback description = %q, want original", lastDescription)
	}
}
