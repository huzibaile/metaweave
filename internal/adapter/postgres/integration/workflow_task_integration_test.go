//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresworkflow "github.com/huzibaile/metaweave/internal/adapter/postgres/workflow"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	appworkflow "github.com/huzibaile/metaweave/internal/app/workflow"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	domainwf "github.com/huzibaile/metaweave/internal/domain/workflow"
)

func TestWorkflowTaskLifecycleAndEscalation(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	_, res, docService, permService := publishArticle(t, pool)
	ctx := context.Background()
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	workflowRepo := postgresworkflow.NewRepository(pool)
	workflowService := appworkflow.NewService(workflowRepo, permService, auditService)

	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil || table == nil {
		t.Fatalf("table: %v", err)
	}
	principal, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "task-actor", Active: true})
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	role, err := permService.CreateRole(ctx, domainperm.Role{Name: "task-actor"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if err := permService.AssignRole(ctx, principal.ID, role.ID, "admin"); err != nil {
		t.Fatalf("assign role: %v", err)
	}
	for _, action := range []string{"article.submit", "article.approve", "article.review", "article.escalated"} {
		if _, err := permService.CreateGrant(ctx, domainperm.Grant{RoleID: role.ID, ResourceID: res.ID, Action: action, Effect: domainperm.EffectAllow}, "admin"); err != nil {
			t.Fatalf("grant %s: %v", action, err)
		}
	}
	actor := principal.ID

	def, err := workflowService.RegisterDefinition(ctx, domainwf.Definition{
		ResourceID:   res.ID,
		LogicalID:    "article-task",
		Name:         "Article task",
		InitialState: "draft",
		States: []domainwf.State{
			{Code: "draft", Name: "Draft"},
			{Code: "review", Name: "Review", AssigneePermission: "article.review", TimeoutMinutes: 1, EscalatePermission: "article.escalated"},
			{Code: "approved", Name: "Approved", Final: true},
		},
		Transitions: []domainwf.Transition{
			{Action: "submit", From: "draft", To: "review", Permission: "article.submit"},
			{Action: "approve", From: "review", To: "approved", Permission: "article.approve"},
		},
	}, "admin")
	if err != nil {
		t.Fatalf("register workflow: %v", err)
	}

	createInstance := func(title string) *domainwf.Instance {
		t.Helper()
		doc, err := docService.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": title}, Actor: "admin"})
		if err != nil {
			t.Fatalf("create document: %v", err)
		}
		inst, err := workflowService.Start(ctx, def.ID, doc.ID, actor)
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		if inst.WorkflowVersion != def.Version {
			t.Fatalf("instance version = %d, want %d", inst.WorkflowVersion, def.Version)
		}
		if _, _, err := workflowService.Transition(ctx, inst.ID, "submit", actor, ""); err != nil {
			t.Fatalf("submit: %v", err)
		}
		return inst
	}

	// 正常路径：进入 review 建任务，离开时删任务。
	first := createInstance("Task lifecycle")
	var taskID, required string
	var dueAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT id, required_permission, due_at FROM mw_workflow_task WHERE instance_id = $1 AND state = 'review'`, first.ID).Scan(&taskID, &required, &dueAt); err != nil {
		t.Fatalf("load task: %v", err)
	}
	if required != "article.review" || dueAt == nil {
		t.Fatalf("task = %s due=%v", required, dueAt)
	}
	if _, _, err := workflowService.Transition(ctx, first.ID, "approve", actor, ""); err != nil {
		t.Fatalf("approve: %v", err)
	}
	var remaining int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_workflow_task WHERE instance_id = $1`, first.ID).Scan(&remaining); err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("tasks remaining = %d", remaining)
	}

	// 任务缺失：删除待办后流转必须被拒绝。
	second := createInstance("Task missing")
	if err := workflowRepo.CompleteTask(ctx, second.ID, "review"); err != nil {
		t.Fatalf("complete task: %v", err)
	}
	if _, _, err := workflowService.Transition(ctx, second.ID, "approve", actor, ""); !errors.Is(err, domainwf.ErrTaskRequired) {
		t.Fatalf("approve without task err = %v, want ErrTaskRequired", err)
	}

	// 到期升级：重建任务并把到期时间推到过去，升级后使用新权限流转。
	if _, err := pool.Exec(ctx, `INSERT INTO mw_workflow_task (id, instance_id, resource_id, document_id, state, required_permission, escalate_permission, due_at, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, $3, 'review', 'article.review', 'article.escalated', $4, now(), now())`,
		second.ID, res.ID, second.DocumentID, time.Now().Add(-time.Minute)); err != nil {
		t.Fatalf("recreate task: %v", err)
	}
	count, err := workflowService.EscalateOverdue(ctx, 100)
	if err != nil || count == 0 {
		t.Fatalf("escalate = %d, %v", count, err)
	}
	if err := pool.QueryRow(ctx, `SELECT required_permission, escalated_at FROM mw_workflow_task WHERE instance_id = $1`, second.ID).Scan(&required, &dueAt); err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if required != "article.escalated" || dueAt == nil {
		t.Fatalf("escalated task = %s at=%v", required, dueAt)
	}
	if _, _, err := workflowService.Transition(ctx, second.ID, "approve", actor, ""); err != nil {
		t.Fatalf("approve after escalation: %v", err)
	}
}
