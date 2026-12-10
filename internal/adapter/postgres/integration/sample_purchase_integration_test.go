//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	postgresaudit "metaweave/internal/adapter/postgres/audit"
	postgresdoc "metaweave/internal/adapter/postgres/document"
	postgresmeta "metaweave/internal/adapter/postgres/metadata"
	postgresperm "metaweave/internal/adapter/postgres/permission"
	postgresworkflow "metaweave/internal/adapter/postgres/workflow"
	"metaweave/internal/adapter/seeding"
	auditsvc "metaweave/internal/app/audit"
	docsvc "metaweave/internal/app/document"
	appsvc "metaweave/internal/app/metadata"
	permsvc "metaweave/internal/app/permission"
	workflowsvc "metaweave/internal/app/workflow"
	domaindoc "metaweave/internal/domain/document"
	"metaweave/internal/domain/formula"
	domainmeta "metaweave/internal/domain/metadata"
	domainperm "metaweave/internal/domain/permission"
	"metaweave/internal/platform/decimal"
)

// repoFile reads a file relative to the repository root so the sample package
// manifests stay the single source of truth for demos and tests.
func repoFile(t *testing.T, rel string) []byte {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve test file location")
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			raw, err := os.ReadFile(filepath.Join(dir, rel))
			if err != nil {
				t.Fatalf("read %s: %v", rel, err)
			}
			return raw
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("go.mod not found above %s", filepath.Dir(file))
		}
		dir = parent
	}
}

func assertMoney(t *testing.T, value any, want string) {
	t.Helper()
	wantDec, err := decimal.FromString(want)
	if err != nil {
		t.Fatalf("bad want %q: %v", want, err)
	}
	var got decimal.Decimal
	switch v := value.(type) {
	case formula.DecimalValue:
		got = decimal.Decimal(v)
	case formula.IntValue:
		got = decimal.New(int64(v), 0)
	case int64:
		got = decimal.New(v, 0)
	case json.Number:
		got, err = decimal.FromString(v.String())
		if err != nil {
			t.Fatalf("invalid number %q: %v", v.String(), err)
		}
	default:
		t.Fatalf("expected numeric value, got %T (%v)", value, value)
	}
	if got.Cmp(wantDec) != 0 {
		t.Fatalf("expected %s, got %s", want, got.String())
	}
}

// TestPurchaseRequestSamplePackage installs the repository sample package as-is
// and drives a full purchase-request flow through public platform services:
// install, seeded roles/grants, master-detail writing, tax formulas, approval
// workflow, optimistic locking and audit. It is the executable proof of the S4
// generality gate for the purchase-request样板.
func TestPurchaseRequestSamplePackage(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	permRepo := postgresperm.NewRepository(pool)
	workflowRepo := postgresworkflow.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docRecordRepo := postgresdoc.NewRecordRepository(pool)

	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	schemaApplier := docsvc.NewSchemaApplier(pool, docSchemaRepo)
	seedSink := seeding.New(permRepo, workflowRepo)
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier, appsvc.WithSeedSink(seedSink))
	permService := permsvc.NewService(permRepo)
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)
	workflowService := workflowsvc.NewService(workflowRepo, permService, auditService)

	ctx := context.Background()

	raw := repoFile(t, "samples/purchase-request/package.json")
	var manifest domainmeta.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse sample manifest: %v", err)
	}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("sample manifest invalid: %v", err)
	}
	if _, err := metaService.InstallPackage(ctx, raw, "admin"); err != nil {
		t.Fatalf("install sample package: %v", err)
	}

	pkg, err := metaRepo.GetPackageByNamespace(ctx, "purchase")
	if err != nil || pkg == nil {
		t.Fatalf("get package: %v", err)
	}
	request, err := metaRepo.GetResourceByLogicalID(ctx, pkg.ID, "purchase_request")
	if err != nil || request == nil {
		t.Fatalf("get purchase_request resource: %v", err)
	}
	table, err := docSchemaRepo.GetTable(ctx, request.ID, "")
	if err != nil || table == nil {
		t.Fatalf("get request table: %v", err)
	}

	// Seeded roles are assignable to principals.
	requester, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "alice", Active: true})
	if err != nil {
		t.Fatalf("create requester principal: %v", err)
	}
	manager, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "bob", Active: true})
	if err != nil {
		t.Fatalf("create manager principal: %v", err)
	}
	requesterRole, err := permRepo.GetRoleByName(ctx, "purchase_request_requester")
	if err != nil || requesterRole == nil {
		t.Fatalf("seeded requester role missing: %v", err)
	}
	managerRole, err := permRepo.GetRoleByName(ctx, "purchase_request_manager")
	if err != nil || managerRole == nil {
		t.Fatalf("seeded manager role missing: %v", err)
	}
	if err := permService.AssignRole(ctx, requester.ID, requesterRole.ID, "admin"); err != nil {
		t.Fatalf("assign requester role: %v", err)
	}
	if err := permService.AssignRole(ctx, manager.ID, managerRole.ID, "admin"); err != nil {
		t.Fatalf("assign manager role: %v", err)
	}

	// One request with two lines: 2×10 + 3×5 = 35 net, 13% tax = 4.55,
	// grand total 39.55. Line amounts are computed before the master sums them.
	rec, err := docService.Create(ctx, table, domaindoc.CreateInput{
		Data: map[string]any{
			"title":      "Office chairs",
			"department": "Facilities",
			"requester":  "alice",
			"lines": []map[string]any{
				{"item_name": "chair", "qty": 2, "unit_price": "10"},
				{"item_name": "desk", "qty": 3, "unit_price": "5"},
			},
		},
		Actor: requester.ID,
	})
	if err != nil {
		t.Fatalf("create purchase request: %v", err)
	}
	assertMoney(t, rec.Data["total_amount"], "35")
	assertMoney(t, rec.Data["total_tax"], "4.55")
	assertMoney(t, rec.Data["grand_total"], "39.55")
	lines, ok := rec.Data["lines"].([]map[string]any)
	if !ok || len(lines) != 2 {
		t.Fatalf("expected two attached lines, got %#v", rec.Data["lines"])
	}
	for _, line := range lines {
		if line["parent_id"] != rec.ID {
			t.Fatalf("line owner field = %v, want %s", line["parent_id"], rec.ID)
		}
	}

	// Optimistic locking: one update wins, the stale one conflicts.
	if _, err := docService.Update(ctx, table, domaindoc.UpdateInput{
		ID: rec.ID, Version: rec.Version, Actor: requester.ID,
		Data: map[string]any{"title": "Office chairs (rev 2)"},
	}); err != nil {
		t.Fatalf("first update: %v", err)
	}
	if _, err := docService.Update(ctx, table, domaindoc.UpdateInput{
		ID: rec.ID, Version: rec.Version, Actor: requester.ID,
		Data: map[string]any{"title": "stale write"},
	}); !errors.Is(err, docsvc.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict, got %v", err)
	}

	// The seeded workflow is discoverable by resource and runs through the
	// public workflow service: requester submits, manager approves.
	defs, err := workflowService.ListDefinitionsByResource(ctx, request.ID)
	if err != nil {
		t.Fatalf("list workflows: %v", err)
	}
	if len(defs) != 1 || defs[0].LogicalID != "purchase_request_approval" {
		t.Fatalf("seeded workflow missing: %+v", defs)
	}
	inst, err := workflowService.Start(ctx, defs[0].ID, rec.ID, requester.ID)
	if err != nil {
		t.Fatalf("start workflow: %v", err)
	}
	if _, _, err := workflowService.Transition(ctx, inst.ID, "submit", requester.ID, "submit-once"); err != nil {
		t.Fatalf("requester submit: %v", err)
	}
	// The requester must not be able to approve.
	if _, _, err := workflowService.Transition(ctx, inst.ID, "approve", requester.ID, "requester-approve"); !errors.Is(err, workflowsvc.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for requester approval, got %v", err)
	}
	approved, _, err := workflowService.Transition(ctx, inst.ID, "approve", manager.ID, "approve-once")
	if err != nil {
		t.Fatalf("manager approve: %v", err)
	}
	if approved.CurrentState != "approved" {
		t.Fatalf("expected approved state, got %q", approved.CurrentState)
	}

	// Audit trail: request creation and the workflow decisions are recorded.
	var audits int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_audit WHERE action IN ('document.create','workflow.transition') AND resource_id IN ($1,$2)`, request.ID, rec.ID).Scan(&audits); err != nil {
		t.Fatalf("query audit: %v", err)
	}
	if audits < 3 {
		t.Fatalf("expected audit rows for create + two transitions, got %d", audits)
	}
}
