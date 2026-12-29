//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	postgresperm "github.com/huzibaile/metaweave/internal/adapter/postgres/permission"
	postgresworkflow "github.com/huzibaile/metaweave/internal/adapter/postgres/workflow"
	"github.com/huzibaile/metaweave/internal/adapter/seeding"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	workflowsvc "github.com/huzibaile/metaweave/internal/app/workflow"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	"github.com/huzibaile/metaweave/internal/domain/formula"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	"github.com/huzibaile/metaweave/internal/platform/decimal"
)

// repoFile 读取相对于仓库根目录的文件，使示例包
// 清单始终是演示与测试的唯一事实来源。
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
	case float64:
		// JSONB 读取的十进制数以最短十进制表示还原，
		// 避免二进制小数带来的显示误差。
		got, err = decimal.FromString(strconv.FormatFloat(v, 'f', -1, 64))
		if err != nil {
			t.Fatalf("invalid float %v: %v", v, err)
		}
	case json.Number:
		got, err = decimal.FromString(v.String())
		if err != nil {
			t.Fatalf("invalid number %q: %v", v.String(), err)
		}
	case domaindoc.NumericValue:
		got, err = decimal.FromString(string(v))
		if err != nil {
			t.Fatalf("invalid decimal %q: %v", string(v), err)
		}
	default:
		t.Fatalf("expected numeric value, got %T (%v)", value, value)
	}
	if got.Cmp(wantDec) != 0 {
		t.Fatalf("expected %s, got %s", want, got.String())
	}
}

// TestPurchaseRequestSamplePackage 原样安装仓库中的示例包，
// 并通过公共平台服务跑通完整的采购申请流程：
// 安装、种子角色/授权、主从写入、税额公式、审批
// 工作流、乐观锁与审计。它是采购申请样板通过
// S4 通用性门槛的可执行证明。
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

	// 种子角色可分配给主体。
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

	// 一次申请含两行明细：2×10 + 3×5 = 35 净额，13% 税额 = 4.55，
	// 总计 39.55。行金额先计算，再由主表汇总。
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

	// 高精度小数必须经过 JSONB 回读与公式重算保持不变（DEF-039）。
	// 0.1234567890123456789 * 13% = 0.016049382571604938257，
	// 合计 0.139506171583950617157；float64 往返会截断尾数。
	precise, err := docService.Create(ctx, table, domaindoc.CreateInput{
		Data: map[string]any{
			"title":      "High precision",
			"department": "Finance",
			"requester":  "alice",
			"lines": []map[string]any{
				{"item_name": "wire", "qty": 1, "unit_price": "0.1234567890123456789"},
			},
		},
		Actor: requester.ID,
	})
	if err != nil {
		t.Fatalf("create high-precision purchase request: %v", err)
	}
	assertMoney(t, precise.Data["total_amount"], "0.1234567890123456789")
	assertMoney(t, precise.Data["total_tax"], "0.016049382571604938257")
	assertMoney(t, precise.Data["grand_total"], "0.139506171583950617157")
	storedPrecise, err := docService.Get(ctx, table, precise.ID)
	if err != nil {
		t.Fatalf("reload high-precision purchase request: %v", err)
	}
	assertMoney(t, storedPrecise.Data["total_amount"], "0.1234567890123456789")
	assertMoney(t, storedPrecise.Data["total_tax"], "0.016049382571604938257")
	assertMoney(t, storedPrecise.Data["grand_total"], "0.139506171583950617157")
	recomputedPrecise, err := docService.Update(ctx, table, domaindoc.UpdateInput{
		ID: precise.ID, Version: precise.Version, Actor: requester.ID,
		Data: map[string]any{"title": "High precision reloaded"},
	})
	if err != nil {
		t.Fatalf("update high-precision purchase request: %v", err)
	}
	assertMoney(t, recomputedPrecise.Data["total_amount"], "0.1234567890123456789")
	assertMoney(t, recomputedPrecise.Data["total_tax"], "0.016049382571604938257")
	assertMoney(t, recomputedPrecise.Data["grand_total"], "0.139506171583950617157")
	reloadedPrecise, err := docService.Get(ctx, table, precise.ID)
	if err != nil {
		t.Fatalf("reload recomputed purchase request: %v", err)
	}
	assertMoney(t, reloadedPrecise.Data["total_amount"], "0.1234567890123456789")
	assertMoney(t, reloadedPrecise.Data["total_tax"], "0.016049382571604938257")
	assertMoney(t, reloadedPrecise.Data["grand_total"], "0.139506171583950617157")

	// 乐观锁：一次更新成功，过期的更新发生冲突。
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

	// 种子工作流可按资源发现，并通过
	// 公共工作流服务运行：申请人提交，经理审批。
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
	// 申请人不得自行审批。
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

	// 审计轨迹：申请创建与工作流决策均被记录。
	var audits int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_audit WHERE action IN ('document.create','workflow.transition') AND resource_id IN ($1,$2)`, request.ID, rec.ID).Scan(&audits); err != nil {
		t.Fatalf("query audit: %v", err)
	}
	if audits < 3 {
		t.Fatalf("expected audit rows for create + two transitions, got %d", audits)
	}
}

// TestChildWritesRefreshParentAggregates 验证通过明细资源
// 独立新增、修改、删除明细行后，主表聚合公式
// （行金额合计、税额、总计）会被重算。
func TestChildWritesRefreshParentAggregates(t *testing.T) {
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
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)

	ctx := context.Background()
	raw := repoFile(t, "samples/purchase-request/package.json")
	if _, err := metaService.InstallPackage(ctx, raw, "admin"); err != nil {
		t.Fatalf("install sample package: %v", err)
	}
	pkg, err := metaRepo.GetPackageByNamespace(ctx, "purchase")
	if err != nil || pkg == nil {
		t.Fatalf("get package: %v", err)
	}
	request, err := metaRepo.GetResourceByLogicalID(ctx, pkg.ID, "purchase_request")
	if err != nil || request == nil {
		t.Fatalf("get request resource: %v", err)
	}
	lineRes, err := metaRepo.GetResourceByLogicalID(ctx, pkg.ID, "purchase_request_line")
	if err != nil || lineRes == nil {
		t.Fatalf("get line resource: %v", err)
	}
	parentTable, err := docSchemaRepo.GetTable(ctx, request.ID, "")
	if err != nil || parentTable == nil {
		t.Fatalf("get request table: %v", err)
	}
	lineTable, err := docSchemaRepo.GetTable(ctx, lineRes.ID, "")
	if err != nil || lineTable == nil {
		t.Fatalf("get line table: %v", err)
	}

	rec, err := docService.Create(ctx, parentTable, domaindoc.CreateInput{
		Data: map[string]any{
			"title": "Refresh", "department": "Facilities", "requester": "alice",
			"lines": []map[string]any{
				{"item_name": "chair", "qty": 2, "unit_price": "10"},
			},
		},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	assertMoney(t, rec.Data["total_amount"], "20")

	extra, err := docService.Create(ctx, lineTable, domaindoc.CreateInput{
		Data: map[string]any{
			"parent_id": rec.ID, "item_name": "extra", "qty": 3, "unit_price": "5",
		},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create extra line: %v", err)
	}
	refreshed, err := docService.Get(ctx, parentTable, rec.ID)
	if err != nil {
		t.Fatalf("get refreshed request: %v", err)
	}
	assertMoney(t, refreshed.Data["total_amount"], "35")
	assertMoney(t, refreshed.Data["grand_total"], "39.55")

	updated, err := docService.Update(ctx, lineTable, domaindoc.UpdateInput{
		ID: extra.ID, Version: extra.Version, Actor: "admin",
		Data: map[string]any{"qty": 1},
	})
	if err != nil {
		t.Fatalf("update extra line: %v", err)
	}
	refreshed, err = docService.Get(ctx, parentTable, rec.ID)
	if err != nil {
		t.Fatalf("get refreshed request: %v", err)
	}
	assertMoney(t, refreshed.Data["total_amount"], "25")
	assertMoney(t, refreshed.Data["grand_total"], "28.25")

	if err := docService.Delete(ctx, lineTable, updated.ID, "admin"); err != nil {
		t.Fatalf("delete extra line: %v", err)
	}
	refreshed, err = docService.Get(ctx, parentTable, rec.ID)
	if err != nil {
		t.Fatalf("get refreshed request: %v", err)
	}
	assertMoney(t, refreshed.Data["total_amount"], "20")
	assertMoney(t, refreshed.Data["grand_total"], "22.6")
}
