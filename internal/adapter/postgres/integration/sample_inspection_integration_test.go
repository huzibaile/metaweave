//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/huzibaile/metaweave/internal/adapter/seeding"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	workflowsvc "github.com/huzibaile/metaweave/internal/app/workflow"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"

	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	postgresperm "github.com/huzibaile/metaweave/internal/adapter/postgres/permission"
	postgresworkflow "github.com/huzibaile/metaweave/internal/adapter/postgres/workflow"
)

// TestInspectionSamplePackage 安装实施人员二次开发样板，
// 验证仅靠包清单即可新增资源、角色、授权与审批流：
// 建点位与任务、巡检员提交、主管审批、越权审批被拒绝。
func TestInspectionSamplePackage(t *testing.T) {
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

	raw := repoFile(t, "samples/inspection/package.json")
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

	pkg, err := metaRepo.GetPackageByNamespace(ctx, "inspection")
	if err != nil || pkg == nil {
		t.Fatalf("get package: %v", err)
	}
	siteResource, err := metaRepo.GetResourceByLogicalID(ctx, pkg.ID, "inspection_site")
	if err != nil || siteResource == nil {
		t.Fatalf("get inspection_site resource: %v", err)
	}
	taskResource, err := metaRepo.GetResourceByLogicalID(ctx, pkg.ID, "inspection_task")
	if err != nil || taskResource == nil {
		t.Fatalf("get inspection_task resource: %v", err)
	}
	siteTable, err := docSchemaRepo.GetTable(ctx, siteResource.ID, "")
	if err != nil || siteTable == nil {
		t.Fatalf("get site table: %v", err)
	}
	taskTable, err := docSchemaRepo.GetTable(ctx, taskResource.ID, "")
	if err != nil || taskTable == nil {
		t.Fatalf("get task table: %v", err)
	}

	inspector, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "inspector-1", Active: true})
	if err != nil {
		t.Fatalf("create inspector: %v", err)
	}
	supervisor, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "supervisor-1", Active: true})
	if err != nil {
		t.Fatalf("create supervisor: %v", err)
	}
	for principal, roleName := range map[string]string{
		inspector.ID:  "inspection_inspector",
		supervisor.ID: "inspection_supervisor",
	} {
		role, err := permService.GetRoleByName(ctx, roleName)
		if err != nil {
			t.Fatalf("get seeded role %q: %v", roleName, err)
		}
		if err := permService.AssignRole(ctx, principal, role.ID, "admin"); err != nil {
			t.Fatalf("assign role %q: %v", roleName, err)
		}
	}

	site, err := docService.Create(ctx, siteTable, domaindoc.CreateInput{
		Data:  map[string]any{"code": "SITE-01", "name": "一号泵房", "area": "A 区"},
		Actor: inspector.ID,
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	task, err := docService.Create(ctx, taskTable, domaindoc.CreateInput{
		Data: map[string]any{
			"title":          "日常巡检",
			"site":           site.ID,
			"scheduled_date": "2026-12-15",
			"records":        []map[string]any{{"item": "压力", "result": "ok"}},
		},
		Actor: inspector.ID,
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if task.Data["exception_count"] != int64(0) {
		t.Fatalf("exception_count default = %#v", task.Data["exception_count"])
	}
	records, ok := task.Data["records"].([]map[string]any)
	if !ok || len(records) != 1 || records[0]["task_id"] != task.ID {
		t.Fatalf("expected one attached inspection record, got %#v", task.Data["records"])
	}

	defs, err := workflowService.ListDefinitionsByResource(ctx, taskResource.ID)
	if err != nil {
		t.Fatalf("list workflows: %v", err)
	}
	if len(defs) != 1 || defs[0].LogicalID != "inspection_task_flow" {
		t.Fatalf("seeded workflow missing: %+v", defs)
	}
	inst, err := workflowService.Start(ctx, defs[0].ID, task.ID, inspector.ID)
	if err != nil {
		t.Fatalf("start workflow: %v", err)
	}
	if inst.CurrentState != "planned" {
		t.Fatalf("initial state = %q", inst.CurrentState)
	}
	if _, _, err := workflowService.Transition(ctx, inst.ID, "start", inspector.ID, "start-1"); err != nil {
		t.Fatalf("start inspection: %v", err)
	}
	if _, _, err := workflowService.Transition(ctx, inst.ID, "submit", inspector.ID, "submit-1"); err != nil {
		t.Fatalf("submit inspection: %v", err)
	}
	if _, _, err := workflowService.Transition(ctx, inst.ID, "approve", inspector.ID, "approve-deny"); !errors.Is(err, workflowsvc.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for inspector approval, got %v", err)
	}
	closed, _, err := workflowService.Transition(ctx, inst.ID, "approve", supervisor.ID, "approve-1")
	if err != nil {
		t.Fatalf("approve task: %v", err)
	}
	if closed.CurrentState != "closed" {
		t.Fatalf("expected closed, got %q", closed.CurrentState)
	}

	var audits int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_audit WHERE action IN ('document.create','workflow.start','workflow.transition') AND resource_id IN ($1,$2,$3)`, taskResource.ID, task.ID, site.ID).Scan(&audits); err != nil {
		t.Fatalf("query audit: %v", err)
	}
	if audits < 5 {
		t.Fatalf("expected audit rows for sample flow, got %d", audits)
	}
}
