//go:build integration

package integration

import (
	"context"
	"testing"

	postgresperm "github.com/huzibaile/metaweave/internal/adapter/postgres/permission"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

func TestOrgTreeAndDataScopeRoundTrip(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	ctx := context.Background()
	repo := postgresperm.NewRepository(pool)
	svc := permsvc.NewService(repo)

	const pkgID = "11111111-1111-4111-8111-111111111101"
	const resID = "11111111-1111-4111-8111-111111111102"
	if _, err := pool.Exec(ctx, `INSERT INTO mw_package (id, namespace, name, kind) VALUES ($1,'org_int','Org Int','application')`, pkgID); err != nil {
		t.Fatalf("insert package: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mw_resource (id, package_id, logical_id, name, kind, label, plural_label) VALUES ($1,$2,'invoice','Invoice','document','发票','发票')`, resID, pkgID); err != nil {
		t.Fatalf("insert resource: %v", err)
	}

	principal, err := svc.CreatePrincipal(ctx, domainperm.Principal{Name: "org-user", Kind: domainperm.PrincipalKindUser, Active: true})
	if err != nil {
		t.Fatalf("CreatePrincipal: %v", err)
	}
	root, err := svc.CreateOrgUnit(ctx, "总部", "", "11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatalf("CreateOrgUnit root: %v", err)
	}
	child, err := svc.CreateOrgUnit(ctx, "华东", root.ID, "11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatalf("CreateOrgUnit child: %v", err)
	}
	if _, err := svc.AssignPrincipalOrg(ctx, principal.ID, root.ID, true, "11111111-1111-4111-8111-111111111111"); err != nil {
		t.Fatalf("AssignPrincipalOrg: %v", err)
	}
	units, err := svc.ListOrgUnits(ctx)
	if err != nil || len(units) != 2 {
		t.Fatalf("ListOrgUnits = %v, %v", units, err)
	}

	role, err := svc.CreateRole(ctx, domainperm.Role{Name: "org-reader"})
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	if err := svc.AssignRole(ctx, principal.ID, role.ID, "admin"); err != nil {
		t.Fatalf("AssignRole: %v", err)
	}
	grant, err := svc.CreateGrant(ctx, domainperm.Grant{
		RoleID: role.ID, ResourceID: resID, Action: "document.read", Effect: domainperm.EffectAllow, DataScope: domainperm.DataScopeOrgSubtree,
	}, "admin")
	if err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	if grant.DataScope != domainperm.DataScopeOrgSubtree {
		t.Fatalf("grant scope = %q", grant.DataScope)
	}

	decision, err := svc.Decide(ctx, principal.ID, resID, "document.read")
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if !decision.Allowed || decision.DataScope != domainperm.DataScopeOrgSubtree {
		t.Fatalf("decision = %+v", decision)
	}
	if len(decision.ScopeOrgIDs) != 2 {
		t.Fatalf("scope = %v, want root+child", decision.ScopeOrgIDs)
	}
	subtree, err := repo.ListOrgSubtreeIDs(ctx, root.ID)
	if err != nil || len(subtree) != 2 {
		t.Fatalf("subtree = %v, %v", subtree, err)
	}
	_ = child
}
