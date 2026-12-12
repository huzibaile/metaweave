//go:build integration

package integration

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	postgresaction "github.com/huzibaile/metaweave/internal/adapter/postgres/action"
	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresworkflow "github.com/huzibaile/metaweave/internal/adapter/postgres/workflow"
	actionsvc "github.com/huzibaile/metaweave/internal/app/action"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	workflowsvc "github.com/huzibaile/metaweave/internal/app/workflow"
	domainaction "github.com/huzibaile/metaweave/internal/domain/action"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	domainworkflow "github.com/huzibaile/metaweave/internal/domain/workflow"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

// installFailingAudit 让 mw_audit 的插入在测试期间失败，
// 用于验证 ADR-031 的 fail-closed 与指标补偿。
func installFailingAudit(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `CREATE OR REPLACE FUNCTION mw_fail_audit() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'audit unavailable'; END $$`); err != nil {
		t.Fatalf("create failing audit function: %v", err)
	}
	if _, err := pool.Exec(ctx, `CREATE TRIGGER mw_fail_audit BEFORE INSERT ON mw_audit
		FOR EACH ROW EXECUTE FUNCTION mw_fail_audit()`); err != nil {
		t.Fatalf("create failing audit trigger: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS mw_fail_audit ON mw_audit`)
		_, _ = pool.Exec(context.Background(), `DROP FUNCTION IF EXISTS mw_fail_audit()`)
	})
}

func TestAuditFailureFailClosedAndMeasured(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	_, res, _, permService := publishArticle(t, pool)
	ctx := context.Background()

	registry := metrics.NewRegistry()
	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool), auditsvc.WithMetrics(registry))
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docService := docsvc.NewService(docSchemaRepo, postgresdoc.NewRecordRepository(pool), auditService)
	actionService := actionsvc.NewService(postgresaction.NewRepository(pool), pool, permService, docService, docSchemaRepo, auditService)
	workflowService := workflowsvc.NewService(postgresworkflow.NewRepository(pool), permService, auditService)

	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil || table == nil {
		t.Fatalf("get table: %v", err)
	}
	rec, err := docService.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": "Before outage"}, Actor: "admin"})
	if err != nil {
		t.Fatalf("create before outage: %v", err)
	}

	principal, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "auditor", Active: true})
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	role, err := permService.CreateRole(ctx, domainperm.Role{Name: "audit-editor"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if err := permService.AssignRole(ctx, principal.ID, role.ID, "admin"); err != nil {
		t.Fatalf("assign role: %v", err)
	}
	for _, action := range []string{"create", "submit"} {
		if _, err := permService.CreateGrant(ctx, domainperm.Grant{RoleID: role.ID, ResourceID: res.ID, Action: action, Effect: domainperm.EffectAllow}, "admin"); err != nil {
			t.Fatalf("grant %s: %v", action, err)
		}
	}
	if _, err := actionService.RegisterAction(ctx, domainaction.Action{
		Name: "article.create", Kind: domainaction.KindDocumentCreate,
		ResourceID: res.ID, Permission: "create",
	}, "admin"); err != nil {
		t.Fatalf("register action: %v", err)
	}
	def, err := workflowService.RegisterDefinition(ctx, domainworkflow.Definition{
		ResourceID:   res.ID,
		LogicalID:    "article",
		Name:         "Article approval",
		InitialState: "draft",
		States: []domainworkflow.State{
			{Code: "draft", Name: "Draft"},
			{Code: "review", Name: "In review"},
		},
		Transitions: []domainworkflow.Transition{{Action: "submit", From: "draft", To: "review"}},
	}, "admin")
	if err != nil {
		t.Fatalf("register workflow: %v", err)
	}
	inst, err := workflowService.Start(ctx, def.ID, rec.ID, "admin")
	if err != nil {
		t.Fatalf("start workflow: %v", err)
	}

	installFailingAudit(t, pool)

	if _, err := docService.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": "During outage"}, Actor: "admin"}); err == nil {
		t.Fatal("expected document creation to fail when audit is unavailable")
	}
	if _, err := docService.Submit(ctx, table, rec.ID, rec.Version, "admin"); err == nil {
		t.Fatal("expected submit to fail when audit is unavailable")
	}
	got, err := docService.Get(ctx, table, rec.ID)
	if err != nil {
		t.Fatalf("get document: %v", err)
	}
	if got.DocStatus != rec.DocStatus || got.Version != rec.Version {
		t.Fatalf("expected rolled back document, got status=%d version=%d", got.DocStatus, got.Version)
	}
	if count := countRows(t, pool, table.TableName); count != 1 {
		t.Fatalf("expected 1 record after rollback, got %d", count)
	}

	if _, err := actionService.Execute(ctx, "article.create", "audit-key", principal.ID, map[string]any{"data": map[string]any{"title": "X"}}); err == nil {
		t.Fatal("expected action execution to fail when audit is unavailable")
	}
	if count := countRows(t, pool, "mw_action_execution"); count != 0 {
		t.Fatalf("expected no committed execution, got %d", count)
	}
	if count := countRows(t, pool, "mw_outbox"); count != 0 {
		t.Fatalf("expected no committed outbox event, got %d", count)
	}

	if _, _, err := workflowService.Transition(ctx, inst.ID, "submit", "admin", "audit-transition"); err == nil {
		t.Fatal("expected workflow transition to fail when audit is unavailable")
	}
	loaded, err := workflowService.GetInstance(ctx, inst.ID)
	if err != nil {
		t.Fatalf("get instance: %v", err)
	}
	if loaded.CurrentState != "draft" {
		t.Fatalf("expected rollback to draft, got %q", loaded.CurrentState)
	}

	var buf bytes.Buffer
	if err := registry.Write(&buf); err != nil {
		t.Fatalf("render metrics: %v", err)
	}
	if !strings.Contains(buf.String(), "metaweave_audit_write_failures_total") {
		t.Fatalf("expected audit failure metric, got:\n%s", buf.String())
	}
}

func countRows(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	quoted := `"` + strings.ReplaceAll(table, `"`, `""`) + `"`
	var count int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM `+quoted).Scan(&count); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return count
}
