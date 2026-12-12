package permission

import (
	"context"
	"testing"

	"github.com/huzibaile/metaweave/internal/app/permission/permissiontest"
	domain "github.com/huzibaile/metaweave/internal/domain/permission"
)

func TestDefaultDeny(t *testing.T) {
	repo := permissiontest.NewRepository()
	svc := NewService(repo)

	decision, err := svc.Decide(context.Background(), "user-1", "res-1", "read")
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if decision.Allowed {
		t.Fatal("expected default deny")
	}
	if decision.Effect != domain.EffectDeny {
		t.Fatalf("expected deny effect, got %q", decision.Effect)
	}
}

func TestAllowViaRole(t *testing.T) {
	repo := permissiontest.NewRepository()
	svc := NewService(repo)
	ctx := context.Background()

	principal, _ := svc.CreatePrincipal(ctx, domain.Principal{Name: "Alice", Kind: domain.PrincipalKindUser})
	role, _ := svc.CreateRole(ctx, domain.Role{Name: "reader"})
	svc.AssignRole(ctx, principal.ID, role.ID, "admin")
	svc.CreateGrant(ctx, domain.Grant{RoleID: role.ID, ResourceID: "res-1", Action: "read", Effect: domain.EffectAllow}, "admin")

	decision, err := svc.Decide(ctx, principal.ID, "res-1", "read")
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if !decision.Allowed {
		t.Fatal("expected allow")
	}
}

func TestDenyOverridesAllow(t *testing.T) {
	repo := permissiontest.NewRepository()
	svc := NewService(repo)
	ctx := context.Background()

	principal, _ := svc.CreatePrincipal(ctx, domain.Principal{Name: "Bob", Kind: domain.PrincipalKindUser})
	allowRole, _ := svc.CreateRole(ctx, domain.Role{Name: "allowers"})
	denyRole, _ := svc.CreateRole(ctx, domain.Role{Name: "deniers"})
	svc.AssignRole(ctx, principal.ID, allowRole.ID, "admin")
	svc.AssignRole(ctx, principal.ID, denyRole.ID, "admin")
	svc.CreateGrant(ctx, domain.Grant{RoleID: allowRole.ID, ResourceID: "res-1", Action: "read", Effect: domain.EffectAllow}, "admin")
	svc.CreateGrant(ctx, domain.Grant{RoleID: denyRole.ID, ResourceID: "res-1", Action: "read", Effect: domain.EffectDeny}, "admin")

	decision, err := svc.Decide(ctx, principal.ID, "res-1", "read")
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if decision.Allowed {
		t.Fatal("expected deny to override allow")
	}
}

func TestWildCardAction(t *testing.T) {
	repo := permissiontest.NewRepository()
	svc := NewService(repo)
	ctx := context.Background()

	principal, _ := svc.CreatePrincipal(ctx, domain.Principal{Name: "Carol", Kind: domain.PrincipalKindUser})
	role, _ := svc.CreateRole(ctx, domain.Role{Name: "admin"})
	svc.AssignRole(ctx, principal.ID, role.ID, "admin")
	svc.CreateGrant(ctx, domain.Grant{RoleID: role.ID, ResourceID: "res-1", Action: "*", Effect: domain.EffectAllow}, "admin")

	for _, action := range []string{"read", "write", "delete"} {
		decision, err := svc.Decide(ctx, principal.ID, "res-1", action)
		if err != nil {
			t.Fatalf("decide %s: %v", action, err)
		}
		if !decision.Allowed {
			t.Fatalf("expected allow for %s", action)
		}
	}
}
