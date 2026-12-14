package permission

import (
	"context"
	"errors"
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

func TestGetRoleByName(t *testing.T) {
	repo := permissiontest.NewRepository()
	svc := NewService(repo)
	ctx := context.Background()

	created, err := svc.CreateRole(ctx, domain.Role{Name: "inspection_inspector"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	found, err := svc.GetRoleByName(ctx, "inspection_inspector")
	if err != nil {
		t.Fatalf("get role by name: %v", err)
	}
	if found.ID != created.ID {
		t.Fatalf("role id = %q, want %q", found.ID, created.ID)
	}
	if _, err := svc.GetRoleByName(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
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

func TestDecideResolvesOrgSubtreeScope(t *testing.T) {
	repo := permissiontest.NewRepository()
	svc := NewService(repo)
	ctx := context.Background()

	root, err := svc.CreateOrgUnit(ctx, "总部", "", "admin")
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	child, err := svc.CreateOrgUnit(ctx, "华东", root.ID, "admin")
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	if _, err := svc.CreateOrgUnit(ctx, "上海", child.ID, "admin"); err != nil {
		t.Fatalf("create grandchild: %v", err)
	}
	principal, _ := svc.CreatePrincipal(ctx, domain.Principal{Name: "Dana", Kind: domain.PrincipalKindUser})
	if _, err := svc.AssignPrincipalOrg(ctx, principal.ID, root.ID, true, "admin"); err != nil {
		t.Fatalf("assign org: %v", err)
	}
	role, _ := svc.CreateRole(ctx, domain.Role{Name: "org-reader"})
	svc.AssignRole(ctx, principal.ID, role.ID, "admin")
	if _, err := svc.CreateGrant(ctx, domain.Grant{
		RoleID: role.ID, ResourceID: "res-1", Action: "read", Effect: domain.EffectAllow, DataScope: domain.DataScopeOrgSubtree,
	}, "admin"); err != nil {
		t.Fatalf("create grant: %v", err)
	}

	decision, err := svc.Decide(ctx, principal.ID, "res-1", "read")
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if !decision.Allowed || decision.DataScope != domain.DataScopeOrgSubtree {
		t.Fatalf("decision = %+v", decision)
	}
	if len(decision.ScopeOrgIDs) != 3 {
		t.Fatalf("scope orgs = %v, want 3 nodes", decision.ScopeOrgIDs)
	}
}

func TestDecideSelfScope(t *testing.T) {
	repo := permissiontest.NewRepository()
	svc := NewService(repo)
	ctx := context.Background()
	principal, _ := svc.CreatePrincipal(ctx, domain.Principal{Name: "Eve", Kind: domain.PrincipalKindUser})
	role, _ := svc.CreateRole(ctx, domain.Role{Name: "own-reader"})
	svc.AssignRole(ctx, principal.ID, role.ID, "admin")
	if _, err := svc.CreateGrant(ctx, domain.Grant{
		RoleID: role.ID, ResourceID: "res-1", Action: "read", Effect: domain.EffectAllow, DataScope: domain.DataScopeSelf,
	}, "admin"); err != nil {
		t.Fatalf("create grant: %v", err)
	}
	decision, err := svc.Decide(ctx, principal.ID, "res-1", "read")
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if decision.DataScope != domain.DataScopeSelf || decision.ScopeOrgIDs != nil {
		t.Fatalf("decision = %+v", decision)
	}
}

func TestCreateGrantRejectsUnknownDataScope(t *testing.T) {
	repo := permissiontest.NewRepository()
	svc := NewService(repo)
	_, err := svc.CreateGrant(context.Background(), domain.Grant{
		RoleID: "role-1", ResourceID: "res-1", Action: "read", Effect: domain.EffectAllow, DataScope: "tenant",
	}, "admin")
	if err == nil {
		t.Fatal("expected invalid data scope error")
	}
}

func TestHasGrantsForResource(t *testing.T) {
	repo := permissiontest.NewRepository()
	svc := NewService(repo)
	ctx := context.Background()
	principal, _ := svc.CreatePrincipal(ctx, domain.Principal{Name: "Finn", Kind: domain.PrincipalKindUser})
	if ok, err := svc.HasGrantsForResource(ctx, principal.ID, "res-1"); err != nil || ok {
		t.Fatalf("ok=%v err=%v, want false", ok, err)
	}
	role, _ := svc.CreateRole(ctx, domain.Role{Name: "reader"})
	svc.AssignRole(ctx, principal.ID, role.ID, "admin")
	svc.CreateGrant(ctx, domain.Grant{RoleID: role.ID, ResourceID: "res-1", Action: "read", Effect: domain.EffectAllow}, "admin")
	if ok, err := svc.HasGrantsForResource(ctx, principal.ID, "res-1"); err != nil || !ok {
		t.Fatalf("ok=%v err=%v, want true", ok, err)
	}
}
