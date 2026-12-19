//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	postgresai "github.com/huzibaile/metaweave/internal/adapter/postgres/ai"
	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	postgresperm "github.com/huzibaile/metaweave/internal/adapter/postgres/permission"
	aisvc "github.com/huzibaile/metaweave/internal/app/ai"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

type stubCompleter struct {
	calls    int
	err      error
	response domainai.CompletionResponse
}

func (s *stubCompleter) Enabled() bool { return true }

func (s *stubCompleter) Complete(_ context.Context, _ domainai.CompletionRequest) (domainai.CompletionResponse, error) {
	s.calls++
	if s.err != nil {
		return domainai.CompletionResponse{}, s.err
	}
	return s.response, nil
}

func newAIHarness(t *testing.T) (*aisvc.Service, *permsvc.Service, *stubCompleter, *postgresai.Repository, *pgxpool.Pool, string) {
	t.Helper()
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	aiRepo := postgresai.NewRepository(pool)
	permRepo := postgresperm.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	auditService := auditsvc.NewService(auditRepo)
	permService := permsvc.NewService(permRepo, permsvc.WithAudit(auditService))
	stub := &stubCompleter{response: domainai.CompletionResponse{
		Text:         `{"label":"network"}`,
		JSON:         map[string]any{"label": "network"},
		Provider:     "stub",
		Model:        "stub-model",
		InputTokens:  12,
		OutputTokens: 4,
	}}
	aiService := aisvc.NewService(aiRepo, stub, permService, auditService, aisvc.WithOperations(aiRepo))

	metaRepo := postgresmeta.NewRepository(pool)
	metaService := appsvc.NewService(metaRepo, auditService, docsvc.NewSchemaApplier(pool, postgresdoc.NewSchemaRepository(pool)))
	ctx := context.Background()
	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{
		Namespace: "ai", Name: "智能工单", Kind: domainmeta.PackageKindApplication,
	}, "system")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	resource, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID, LogicalID: "ticket", Name: "ticket", Kind: domainmeta.ResourceKindEntity,
	}, "system")
	if err != nil {
		t.Fatalf("register resource: %v", err)
	}
	return aiService, permService, stub, aiRepo, pool, resource.ID
}

func TestAIGatewayInvokePersistsAndReplays(t *testing.T) {
	aiService, permService, stub, aiRepo, pool, resourceID := newAIHarness(t)
	ctx := context.Background()

	principal, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "AI 调用者", Active: true})
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	role, err := permService.CreateRole(ctx, domainperm.Role{Name: "ai-caller"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if err := permService.AssignRole(ctx, principal.ID, role.ID, principal.ID); err != nil {
		t.Fatalf("assign role: %v", err)
	}

	definition := domainai.Definition{
		Name:               "ticket.classify",
		PromptVersion:      "v1",
		PromptTemplate:     "请分类工单",
		Capability:         "classification",
		InputSchema:        map[string]any{"type": "object", "required": []any{"text"}},
		OutputSchema:       map[string]any{"type": "object", "required": []any{"label"}},
		Permission:         "ai.invoke",
		ResourceID:         resourceID,
		DataClassification: domainai.DataClassInternal,
		MaxContextTokens:   1024,
		TimeoutMillis:      5000,
		MaxRetries:         1,
		QuotaPerMinute:     5,
		Enabled:            true,
	}
	if _, err := aiService.RegisterAction(ctx, definition, principal.ID); err != nil {
		t.Fatalf("register action: %v", err)
	}
	if _, err := permService.CreateGrant(ctx, domainperm.Grant{
		RoleID: role.ID, ResourceID: resourceID, Action: "ai.invoke", Effect: domainperm.EffectAllow,
	}, principal.ID); err != nil {
		t.Fatalf("create grant: %v", err)
	}

	loaded, err := aiService.GetAction(ctx, "ticket.classify")
	if err != nil {
		t.Fatalf("get action: %v", err)
	}
	if loaded.PromptVersion != "v1" || loaded.ResourceID != resourceID || !loaded.Enabled {
		t.Fatalf("unexpected loaded action: %+v", loaded)
	}
	if loaded.InputSchema["type"] != "object" {
		t.Fatalf("input schema did not round-trip: %#v", loaded.InputSchema)
	}

	invocation, err := aiService.Invoke(ctx, "ticket.classify", "flow-key-1", principal.ID, map[string]any{"text": "无法上网"}, false)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if invocation.Status != domainai.StatusSucceeded || invocation.Output["label"] != "network" {
		t.Fatalf("unexpected invocation: %+v", invocation)
	}
	if invocation.Provider != "stub" || invocation.PromptVersion != "v1" || len(invocation.InputHash) != 64 {
		t.Fatalf("unexpected invocation metadata: %+v", invocation)
	}

	persisted, err := aiRepo.GetInvocationByID(ctx, invocation.ID)
	if err != nil || persisted == nil {
		t.Fatalf("get invocation: %v", err)
	}
	if persisted.InputHash != invocation.InputHash || persisted.Output["label"] != "network" {
		t.Fatalf("persisted invocation mismatch: %+v", persisted)
	}

	replayed, err := aiService.Invoke(ctx, "ticket.classify", "flow-key-1", principal.ID, map[string]any{"text": "无法上网"}, false)
	if err != nil {
		t.Fatalf("replay invoke: %v", err)
	}
	if replayed.ID != invocation.ID || stub.calls != 1 {
		t.Fatalf("expected replay of %s without another model call, got %s calls=%d", invocation.ID, replayed.ID, stub.calls)
	}

	var invocationCount, auditCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM mw_ai_invocation WHERE action_id=$1::uuid", invocation.ActionID).Scan(&invocationCount); err != nil {
		t.Fatalf("count invocations: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM mw_audit WHERE action='ai.invoke'").Scan(&auditCount); err != nil {
		t.Fatalf("count audits: %v", err)
	}
	if invocationCount != 1 || auditCount != 1 {
		t.Fatalf("expected 1 invocation and 1 audit, got invocations=%d audits=%d", invocationCount, auditCount)
	}
}

func TestAIGatewayQuotaDeniedAndDegraded(t *testing.T) {
	aiService, permService, stub, _, _, resourceID := newAIHarness(t)
	ctx := context.Background()

	principal, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "配额调用者", Active: true})
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	role, err := permService.CreateRole(ctx, domainperm.Role{Name: "ai-caller"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if err := permService.AssignRole(ctx, principal.ID, role.ID, principal.ID); err != nil {
		t.Fatalf("assign role: %v", err)
	}

	definition := domainai.Definition{
		Name:               "ticket.summarize",
		PromptVersion:      "v1",
		PromptTemplate:     "请总结工单",
		Capability:         "chat",
		InputSchema:        map[string]any{"type": "object"},
		OutputSchema:       map[string]any{"type": "object", "required": []any{"label"}},
		Permission:         "ai.invoke",
		ResourceID:         resourceID,
		DataClassification: domainai.DataClassInternal,
		MaxContextTokens:   1024,
		TimeoutMillis:      5000,
		MaxRetries:         1,
		QuotaPerMinute:     1,
		Enabled:            true,
	}
	if _, err := aiService.RegisterAction(ctx, definition, principal.ID); err != nil {
		t.Fatalf("register action: %v", err)
	}

	// 未授权：调用被拒绝且不落调用记录。
	if _, err := aiService.Invoke(ctx, "ticket.summarize", "", principal.ID, map[string]any{"text": "x"}, false); !errors.Is(err, domainai.ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if stub.calls != 0 {
		t.Fatalf("forbidden call must not reach model, got %d calls", stub.calls)
	}

	if _, err := permService.CreateGrant(ctx, domainperm.Grant{
		RoleID: role.ID, ResourceID: resourceID, Action: "ai.invoke", Effect: domainperm.EffectAllow,
	}, principal.ID); err != nil {
		t.Fatalf("create grant: %v", err)
	}

	if _, err := aiService.Invoke(ctx, "ticket.summarize", "", principal.ID, map[string]any{"text": "x"}, false); err != nil {
		t.Fatalf("first invoke: %v", err)
	}
	if _, err := aiService.Invoke(ctx, "ticket.summarize", "", principal.ID, map[string]any{"text": "y"}, false); !errors.Is(err, domainai.ErrQuotaExceeded) {
		t.Fatalf("expected quota exceeded, got %v", err)
	}
	if stub.calls != 1 {
		t.Fatalf("quota-limited call must not reach model, got %d calls", stub.calls)
	}

	// 模型不可用：记录降级而不是阻断调用方；新动作有独立配额。
	stub.err = domainai.ErrUnavailable
	definition2 := definition
	definition2.Name = "ticket.suggest"
	definition2.QuotaPerMinute = 5
	if _, err := aiService.RegisterAction(ctx, definition2, principal.ID); err != nil {
		t.Fatalf("register second action: %v", err)
	}
	if _, err := permService.CreateGrant(ctx, domainperm.Grant{
		RoleID: role.ID, ResourceID: resourceID, Action: "ai.invoke", Effect: domainperm.EffectAllow,
	}, principal.ID); err != nil {
		t.Fatalf("create second grant: %v", err)
	}
	degradedInvocation, err := aiService.Invoke(ctx, "ticket.suggest", "", principal.ID, map[string]any{"text": "z"}, false)
	if err != nil {
		t.Fatalf("degraded invoke must not error: %v", err)
	}
	if degradedInvocation.Status != domainai.StatusDegraded || !degradedInvocation.Degraded {
		t.Fatalf("expected degraded invocation, got %+v", degradedInvocation)
	}
}
