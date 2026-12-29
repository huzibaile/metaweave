//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	postgresai "github.com/huzibaile/metaweave/internal/adapter/postgres/ai"
	aisvc "github.com/huzibaile/metaweave/internal/app/ai"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

func setupAIOpsAction(t *testing.T) (*aisvc.Service, *postgresai.Repository, *pgxpool.Pool, string, *stubCompleter) {
	t.Helper()
	aiService, permService, stub, aiRepo, pool, resourceID := newAIHarness(t)
	ctx := context.Background()
	principal, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "异步调用者", Active: true})
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	role, err := permService.CreateRole(ctx, domainperm.Role{Name: "ai-async-caller"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if err := permService.AssignRole(ctx, principal.ID, role.ID, principal.ID); err != nil {
		t.Fatalf("assign role: %v", err)
	}
	definition := domainai.Definition{
		Name: "ticket.classify", PromptVersion: "v1", PromptTemplate: "请分类工单", Capability: "classification",
		InputSchema:  map[string]any{"type": "object", "required": []any{"text"}},
		OutputSchema: map[string]any{"type": "object", "required": []any{"label"}},
		Permission:   "ai.invoke", ResourceID: resourceID, DataClassification: domainai.DataClassInternal,
		MaxContextTokens: 1024, TimeoutMillis: 5000, MaxRetries: 1, QuotaPerMinute: 100, Enabled: true,
	}
	if _, err := aiService.RegisterAction(ctx, definition, principal.ID); err != nil {
		t.Fatalf("register action: %v", err)
	}
	if _, err := permService.CreateGrant(ctx, domainperm.Grant{
		RoleID: role.ID, ResourceID: resourceID, Action: "ai.invoke", Effect: domainperm.EffectAllow,
	}, principal.ID); err != nil {
		t.Fatalf("create grant: %v", err)
	}
	return aiService, aiRepo, pool, principal.ID, stub
}

func TestAIOpsAsyncJobLeaseLifecycle(t *testing.T) {
	aiService, aiRepo, pool, principalID, _ := setupAIOpsAction(t)
	ctx := context.Background()
	job, err := aiService.Enqueue(ctx, "ticket.classify", "async-key-1", principalID, map[string]any{"text": "无法上网"}, true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if job.Status != domainai.JobQueued || job.MaxAttempts != 2 || job.Input["text"] != "无法上网" {
		t.Fatalf("unexpected enqueued job: %+v", job)
	}
	duplicate, err := aiService.Enqueue(ctx, "ticket.classify", "async-key-1", principalID, map[string]any{"text": "other"}, true)
	if err != nil || duplicate.ID != job.ID {
		t.Fatalf("idempotent enqueue: duplicate=%+v err=%v", duplicate, err)
	}
	now := time.Now().UTC().Add(time.Millisecond)
	var payloadRows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM mw_ai_async_job WHERE id=$1::uuid AND input_payload->>'text'='无法上网' AND input_hash<>''", job.ID).Scan(&payloadRows); err != nil || payloadRows != 1 {
		t.Fatalf("payload not stored before completion: rows=%d err=%v", payloadRows, err)
	}

	first, err := aiRepo.ClaimJob(ctx, "worker-old", 5*time.Second, now)
	if err != nil || first == nil || first.Attempts != 1 || first.Status != domainai.JobRunning || first.LeaseOwner != "worker-old" {
		t.Fatalf("first claim: job=%+v err=%v", first, err)
	}
	second, err := aiRepo.ClaimJob(ctx, "worker-concurrent", 5*time.Second, now.Add(time.Second))
	if err != nil || second != nil {
		t.Fatalf("active lease must not be claimed concurrently: job=%+v err=%v", second, err)
	}
	reclaimed, err := aiRepo.ClaimJob(ctx, "worker-new", 5*time.Second, now.Add(6*time.Second))
	if err != nil || reclaimed == nil || reclaimed.ID != job.ID || reclaimed.Attempts != 2 || reclaimed.LeaseOwner != "worker-new" {
		t.Fatalf("expired lease reclaim: job=%+v err=%v", reclaimed, err)
	}
	if err := aiRepo.CompleteJob(ctx, job.ID, "worker-old", 1, domainai.JobFailed, "", "stale", 0, 0, now.Add(6*time.Second)); !errors.Is(err, domainai.ErrJobLeaseLost) {
		t.Fatalf("old worker completion must fail lease check, got %v", err)
	}
	if err := aiRepo.CompleteJob(ctx, job.ID, "worker-new", 2, domainai.JobSucceeded, "", "", 12, 4, now.Add(7*time.Second)); err != nil {
		t.Fatalf("complete reclaimed job: %v", err)
	}
	var status string
	var payloadCleared bool
	var attempts int
	if err := pool.QueryRow(ctx, "SELECT status, input_payload IS NULL, attempts FROM mw_ai_async_job WHERE id=$1::uuid", job.ID).Scan(&status, &payloadCleared, &attempts); err != nil {
		t.Fatalf("read final job: %v", err)
	}
	if status != "succeeded" || !payloadCleared || attempts != 2 {
		t.Fatalf("unexpected final job row: status=%s cleared=%v attempts=%d", status, payloadCleared, attempts)
	}
	counts, err := aiRepo.CountJobsByStatus(ctx)
	if err != nil || counts[domainai.JobSucceeded] != 1 {
		t.Fatalf("unexpected counts: %v err=%v", counts, err)
	}
	replayed, err := aiService.Enqueue(ctx, "ticket.classify", "async-key-1", principalID, map[string]any{"text": "again"}, true)
	if err != nil || replayed.ID != job.ID || replayed.Status != domainai.JobSucceeded {
		t.Fatalf("idempotent replay should return terminal job: %+v err=%v", replayed, err)
	}
}

func TestAIAsyncWorkerRetriesThenSucceedsAndClearsPayload(t *testing.T) {
	aiService, aiRepo, pool, principalID, stub := setupAIOpsAction(t)
	ctx := context.Background()
	job, err := aiService.Enqueue(ctx, "ticket.classify", "worker-key-1", principalID, map[string]any{"text": "无法上网"}, true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	stub.err = domainai.ErrUnavailable
	options := aisvc.WorkerOptions{WorkerID: "db-worker", RetryBase: 5 * time.Millisecond, RetryCap: 10 * time.Millisecond}
	processed, err := aiService.RunWorkerOnce(ctx, options)
	if err != nil || processed != 1 {
		t.Fatalf("first worker run: processed=%d err=%v", processed, err)
	}
	queued, err := aiRepo.GetJobByID(ctx, job.ID)
	if err != nil || queued == nil || queued.Status != domainai.JobQueued || queued.Attempts != 1 || queued.Input == nil || queued.LastError == "" {
		t.Fatalf("expected queued retry preserving payload: job=%+v err=%v", queued, err)
	}
	if processed, err := aiService.RunWorkerOnce(ctx, options); err != nil || processed != 0 {
		t.Fatalf("retry should wait for backoff: processed=%d err=%v", processed, err)
	}
	time.Sleep(20 * time.Millisecond)
	stub.err = nil
	processed, err = aiService.RunWorkerOnce(ctx, options)
	if err != nil || processed != 1 {
		t.Fatalf("second worker run: processed=%d err=%v", processed, err)
	}
	final, err := aiRepo.GetJobByID(ctx, job.ID)
	if err != nil || final == nil {
		t.Fatalf("read final job: %v", err)
	}
	if final.Status != domainai.JobSucceeded || final.Attempts != 2 || final.Input != nil || final.InvocationID == "" || final.InputTokens != 12 || final.OutputTokens != 4 {
		t.Fatalf("unexpected final job: %+v", final)
	}
	var invocationCount, auditCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM mw_ai_invocation WHERE action_id=$1::uuid", final.ActionID).Scan(&invocationCount); err != nil {
		t.Fatalf("count invocations: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM mw_audit WHERE action IN ('ai.job.enqueue','ai.job.retry','ai.job.succeeded')").Scan(&auditCount); err != nil {
		t.Fatalf("count audits: %v", err)
	}
	if invocationCount != 2 || auditCount < 3 {
		t.Fatalf("expected 2 invocation attempts and enqueue/retry/succeeded audits, got invocations=%d audits=%d", invocationCount, auditCount)
	}
	var failures int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM mw_audit WHERE action='ai.job.enqueue' AND after->'input' IS NOT NULL").Scan(&failures); err != nil {
		t.Fatalf("check audit payload redaction: %v", err)
	}
	if failures != 0 {
		t.Fatalf("enqueue audit must not persist raw input payload")
	}
}

func TestAIEvalRunPersistenceAndDashboard(t *testing.T) {
	aiService, aiRepo, pool, _, _ := setupAIOpsAction(t)
	ctx := context.Background()
	// 锚定到 UTC 正午前后一小时（11:00 与 12:00），保证任意本地时间运行时两条记录都在同一个 UTC 日期内。
	now := time.Now().UTC()
	anchor := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	if now.Hour() < 12 {
		anchor = anchor.AddDate(0, 0, -1)
	}
	runV1, err := aiService.RecordEvalRun(ctx, &domainai.EvalRun{
		Suite: "ticket", Capability: "classification", Version: "v1", Provider: "eval", Model: "model-a",
		StartedAt: anchor.Add(-time.Hour), Total: 4, Passed: 3, Failed: 1, AvgLatencyMs: 1200,
		InputTokens: 1000, OutputTokens: 200, CostMicroUSD: 18, Report: json.RawMessage(`{"cases":4,"nested":{"ok":true}}`),
	})
	if err != nil || runV1.PassRate != 0.75 {
		t.Fatalf("record v1: run=%+v err=%v", runV1, err)
	}
	if _, err := aiService.RecordEvalRun(ctx, &domainai.EvalRun{
		Suite: "ticket", Capability: "classification", Version: "v2", Provider: "eval", Model: "model-b",
		StartedAt: anchor, Total: 4, Passed: 4, AvgLatencyMs: 800,
		InputTokens: 900, OutputTokens: 150, CostMicroUSD: 12,
	}); err != nil {
		t.Fatalf("record v2: %v", err)
	}
	runs, err := aiService.ListEvalRuns(ctx, domainai.EvalRunFilter{Suite: "ticket", Since: anchor.Add(-2 * time.Hour)})
	if err != nil || len(runs) != 2 || len(runs[0].Report) != 0 {
		t.Fatalf("list eval runs should omit report: runs=%+v err=%v", runs, err)
	}
	var storedReport string
	if err := pool.QueryRow(ctx, "SELECT report->'nested'->>'ok' FROM mw_ai_eval_run WHERE id=$1::uuid", runV1.ID).Scan(&storedReport); err != nil || storedReport != "true" {
		t.Fatalf("expected jsonb report persisted, got %q err=%v", storedReport, err)
	}
	dashboard, err := aiService.EvalDashboard(ctx, "ticket", 30)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if len(dashboard.Points) != 1 || dashboard.Points[0].Runs != 2 || dashboard.Points[0].Total != 8 || dashboard.Points[0].Passed != 7 || dashboard.Points[0].CostMicroUSD != 30 {
		t.Fatalf("unexpected trend points: %+v", dashboard.Points)
	}
	if len(dashboard.Versions) != 2 || dashboard.Versions[0].Version != "v2" || dashboard.Versions[0].PassRate != 1 {
		t.Fatalf("unexpected version comparison: %+v", dashboard.Versions)
	}
	if len(runs) > 0 {
		if _, err := aiRepo.ListEvalRuns(ctx, domainai.EvalRunFilter{Suite: "ticket", Version: "v1", Limit: 10}); err != nil {
			t.Fatalf("repository list: %v", err)
		}
	}
}
