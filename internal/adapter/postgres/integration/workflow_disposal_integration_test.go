//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"

	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresworkflow "github.com/huzibaile/metaweave/internal/adapter/postgres/workflow"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	appworkflow "github.com/huzibaile/metaweave/internal/app/workflow"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainwf "github.com/huzibaile/metaweave/internal/domain/workflow"
)

func TestWorkflowInstanceDisposedWithDocument(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	_, res, docService, permService := publishArticle(t, pool)
	ctx := context.Background()
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	workflowService := appworkflow.NewService(postgresworkflow.NewRepository(pool), permService, auditService)
	docService.SetLifecycleListener(workflowService)

	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil || table == nil {
		t.Fatalf("table: %v", err)
	}
	doc, err := docService.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": "Disposal"}, Actor: "admin"})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	def, err := workflowService.RegisterDefinition(ctx, domainwf.Definition{
		ResourceID:   res.ID,
		LogicalID:    "article",
		Name:         "Article",
		InitialState: "draft",
		States:       []domainwf.State{{Code: "draft", Name: "Draft"}, {Code: "review", Name: "Review", Final: true}},
		Transitions:  []domainwf.Transition{{Action: "submit", From: "draft", To: "review", Permission: "submit"}},
	}, "admin")
	if err != nil {
		t.Fatalf("register workflow: %v", err)
	}
	inst, err := workflowService.Start(ctx, def.ID, doc.ID, "admin")
	if err != nil {
		t.Fatalf("start: %v", err)
	}

	if err := docService.Delete(ctx, table, doc.ID, "admin"); err != nil {
		t.Fatalf("delete document: %v", err)
	}
	disposed, err := workflowService.GetInstance(ctx, inst.ID)
	if err != nil {
		t.Fatalf("get instance: %v", err)
	}
	if disposed.DisposedAt == nil || disposed.DisposeReason == "" {
		t.Fatalf("instance not disposed: %+v", disposed)
	}
	if _, _, err := workflowService.Transition(ctx, inst.ID, "submit", "admin", ""); !errors.Is(err, domainwf.ErrInstanceDisposed) {
		t.Fatalf("transition err = %v, want ErrInstanceDisposed", err)
	}

	if _, err := docService.Restore(ctx, table, doc.ID, 0, "admin"); err != nil {
		t.Fatalf("restore document: %v", err)
	}
	restored, err := workflowService.GetInstance(ctx, inst.ID)
	if err != nil {
		t.Fatalf("get restored instance: %v", err)
	}
	if restored.DisposedAt != nil {
		t.Fatalf("instance still disposed: %+v", restored)
	}
	history, err := workflowService.History(ctx, inst.ID)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	var dispose, restore bool
	for _, h := range history {
		if h.Action == "dispose" {
			dispose = true
		}
		if h.Action == "restore" {
			restore = true
		}
	}
	if !dispose || !restore {
		t.Fatalf("history missing disposal rows: %+v", history)
	}
}
