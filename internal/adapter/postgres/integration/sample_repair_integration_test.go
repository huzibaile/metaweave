//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"metaweave/internal/adapter/seeding"
	auditsvc "metaweave/internal/app/audit"
	docsvc "metaweave/internal/app/document"
	appsvc "metaweave/internal/app/metadata"
	permsvc "metaweave/internal/app/permission"
	workflowsvc "metaweave/internal/app/workflow"
	domaindoc "metaweave/internal/domain/document"
	domainmeta "metaweave/internal/domain/metadata"
	domainperm "metaweave/internal/domain/permission"

	postgresaudit "metaweave/internal/adapter/postgres/audit"
	postgresdoc "metaweave/internal/adapter/postgres/document"
	postgresmeta "metaweave/internal/adapter/postgres/metadata"
	postgresperm "metaweave/internal/adapter/postgres/permission"
	postgresworkflow "metaweave/internal/adapter/postgres/workflow"
)

// TestRepairTicketSamplePackage installs the S4-005 sample and drives a repair
// ticket end to end: equipment reference, report, dispatch, repair log, SLA
// target defaults, state machine and audit — all from the package manifest.
func TestRepairTicketSamplePackage(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	ctx := context.Background()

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

	raw := repoFile(t, "samples/repair-ticket/package.json")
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

	pkg, err := metaRepo.GetPackageByNamespace(ctx, "repair")
	if err != nil || pkg == nil {
		t.Fatalf("get package: %v", err)
	}
	equipmentResource, err := metaRepo.GetResourceByLogicalID(ctx, pkg.ID, "equipment")
	if err != nil || equipmentResource == nil {
		t.Fatalf("get equipment resource: %v", err)
	}
	request, err := metaRepo.GetResourceByLogicalID(ctx, pkg.ID, "repair_request")
	if err != nil || request == nil {
		t.Fatalf("get repair_request resource: %v", err)
	}
	requestTable, err := docSchemaRepo.GetTable(ctx, request.ID, "")
	if err != nil || requestTable == nil {
		t.Fatalf("get repair request table: %v", err)
	}
	equipmentTable, err := docSchemaRepo.GetTable(ctx, equipmentResource.ID, "")
	if err != nil || equipmentTable == nil {
		t.Fatalf("get equipment table: %v", err)
	}

	// Seeded roles are assignable to principals.
	reporter, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "dana", Active: true})
	if err != nil {
		t.Fatalf("create reporter principal: %v", err)
	}
	dispatcher, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "erin", Active: true})
	if err != nil {
		t.Fatalf("create dispatcher principal: %v", err)
	}
	technician, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "frank", Active: true})
	if err != nil {
		t.Fatalf("create technician principal: %v", err)
	}
	for principal, roleName := range map[string]string{
		reporter.ID:   "repair_reporter",
		dispatcher.ID: "repair_dispatcher",
		technician.ID: "repair_technician",
	} {
		role, err := permRepo.GetRoleByName(ctx, roleName)
		if err != nil || role == nil {
			t.Fatalf("seeded role %q missing: %v", roleName, err)
		}
		if err := permService.AssignRole(ctx, principal, role.ID, "admin"); err != nil {
			t.Fatalf("assign role %q: %v", roleName, err)
		}
	}

	// The equipment reference must point at a live record.
	equipment, err := docService.Create(ctx, equipmentTable, domaindoc.CreateInput{
		Data:  map[string]any{"asset_no": "EQ-100", "name": "Packaging line", "location": "Bay 2"},
		Actor: dispatcher.ID,
	})
	if err != nil {
		t.Fatalf("create equipment: %v", err)
	}
	missing, err := docService.Create(ctx, requestTable, domaindoc.CreateInput{
		Data: map[string]any{
			"title":      "Line stops unexpectedly",
			"equipment":  "no-such-equipment",
			"fault_desc": "conveyor stops every 10 minutes",
		},
		Actor: reporter.ID,
	})
	if !errors.Is(err, docsvc.ErrReferenceMissing) {
		t.Fatalf("expected ErrReferenceMissing for dangling equipment, got %v (record=%v)", err, missing)
	}

	// Report: the equipment reference is live, priority and SLA target default
	// from metadata, and the initial repair log is created with its owner.
	rec, err := docService.Create(ctx, requestTable, domaindoc.CreateInput{
		Data: map[string]any{
			"title":      "Line stops unexpectedly",
			"equipment":  equipment.ID,
			"fault_desc": "conveyor stops every 10 minutes",
			"logs": []map[string]any{
				{"log_type": "check", "detail": "reported by operator, waiting for dispatch"},
			},
		},
		Actor: reporter.ID,
	})
	if err != nil {
		t.Fatalf("create repair request: %v", err)
	}
	if rec.Data["priority"] != "normal" {
		t.Fatalf("priority default = %#v", rec.Data["priority"])
	}
	if rec.Data["sla_minutes"] != int64(240) {
		t.Fatalf("sla_minutes default = %#v", rec.Data["sla_minutes"])
	}
	logs, ok := rec.Data["logs"].([]map[string]any)
	if !ok || len(logs) != 1 || logs[0]["request_id"] != rec.ID {
		t.Fatalf("expected one attached repair log, got %#v", rec.Data["logs"])
	}

	// The seeded workflow is discoverable by resource.
	defs, err := workflowService.ListDefinitionsByResource(ctx, request.ID)
	if err != nil {
		t.Fatalf("list workflows: %v", err)
	}
	if len(defs) != 1 || defs[0].LogicalID != "repair_ticket_flow" {
		t.Fatalf("seeded workflow missing: %+v", defs)
	}
	inst, err := workflowService.Start(ctx, defs[0].ID, rec.ID, reporter.ID)
	if err != nil {
		t.Fatalf("start workflow: %v", err)
	}
	if inst.CurrentState != "reported" {
		t.Fatalf("initial state = %q", inst.CurrentState)
	}

	// A reporter cannot dispatch their own ticket.
	if _, _, err := workflowService.Transition(ctx, inst.ID, "assign", reporter.ID, "self-assign"); !errors.Is(err, workflowsvc.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for reporter dispatch, got %v", err)
	}
	assigned, _, err := workflowService.Transition(ctx, inst.ID, "assign", dispatcher.ID, "assign-1")
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if assigned.CurrentState != "assigned" {
		t.Fatalf("expected assigned, got %q", assigned.CurrentState)
	}
	_, err = docService.Update(ctx, requestTable, domaindoc.UpdateInput{
		ID: rec.ID, Version: rec.Version, Actor: dispatcher.ID,
		Data: map[string]any{"assignee_name": "frank"},
	})
	if err != nil {
		t.Fatalf("record dispatch assignee: %v", err)
	}

	repairing, _, err := workflowService.Transition(ctx, inst.ID, "start", technician.ID, "start-1")
	if err != nil {
		t.Fatalf("start repair: %v", err)
	}
	if repairing.CurrentState != "repairing" {
		t.Fatalf("expected repairing, got %q", repairing.CurrentState)
	}

	// The technician logs the repair and completes the ticket. Workflow
	// transitions touch the document version, so read the current version
	// before the write (the update still uses optimistic locking).
	current, err := docService.Get(ctx, requestTable, rec.ID)
	if err != nil {
		t.Fatalf("read current ticket: %v", err)
	}
	updated, err := docService.Update(ctx, requestTable, domaindoc.UpdateInput{
		ID: rec.ID, Version: current.Version, Actor: technician.ID,
		Data: map[string]any{
			"repair_summary": "replaced conveyor sensor",
			"cost":           "120.50",
			"logs": []map[string]any{
				{"log_type": "repair", "detail": "sensor replaced", "spare_part": "S-42", "hours": "1.5"},
			},
		},
	})
	if err != nil {
		t.Fatalf("update repair summary: %v", err)
	}
	if updated.Data["cost"] != "120.50" {
		t.Fatalf("cost = %#v", updated.Data["cost"])
	}
	completed, _, err := workflowService.Transition(ctx, inst.ID, "complete", technician.ID, "complete-1")
	if err != nil {
		t.Fatalf("complete ticket: %v", err)
	}
	if completed.CurrentState != "completed" {
		t.Fatalf("expected completed, got %q", completed.CurrentState)
	}

	// Audit trail covers document creation and workflow decisions.
	var audits int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_audit WHERE action IN ('document.create','document.update','workflow.transition') AND resource_id IN ($1,$2,$3)`, request.ID, equipmentResource.ID, rec.ID).Scan(&audits); err != nil {
		t.Fatalf("query audit: %v", err)
	}
	if audits < 5 {
		t.Fatalf("expected audit rows for create + update + transitions, got %d", audits)
	}
}
