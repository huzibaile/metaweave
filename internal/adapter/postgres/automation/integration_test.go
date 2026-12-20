//go:build integration

package automation_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/huzibaile/metaweave/internal/adapter/postgres"
	pgautomation "github.com/huzibaile/metaweave/internal/adapter/postgres/automation"
	appautomation "github.com/huzibaile/metaweave/internal/app/automation"
	domainautomation "github.com/huzibaile/metaweave/internal/domain/automation"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// setupRepository 在 METAWEAVE_TEST_DATABASE_URL 指向的专用 *_test 数据库上
// 应用迁移并返回 PostgreSQL 仓储。自动化 Job 表只由本包测试使用；每个测试
// 开始前清空该表，避免上一条失败测试遗留的 queued/lease 过期任务影响全局领取。
func setupRepository(t *testing.T) (*pgautomation.Repository, *pgxpool.Pool) {
	t.Helper()
	databaseURL := os.Getenv("METAWEAVE_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("METAWEAVE_TEST_DATABASE_URL not set")
	}
	poolConfig, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("METAWEAVE_TEST_DATABASE_URL is invalid: %v", err)
	}
	if !strings.HasSuffix(poolConfig.ConnConfig.Database, "_test") {
		t.Fatalf("integration database name must end in _test, got %q", poolConfig.ConnConfig.Database)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := postgres.Migrate(ctx, databaseURL); err != nil {
		t.Fatalf("apply migrations for automation integration test: %v", err)
	}
	pool, err := postgres.Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open test PostgreSQL: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DELETE FROM mw_automation_job`); err != nil {
		t.Fatalf("clean automation jobs before test: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM mw_automation_job`)
	})
	return pgautomation.NewRepository(pool), pool
}

func integrationContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func fixtureDSL() json.RawMessage {
	return json.RawMessage(`[{"op":"add","var":"sum","left":2,"right":3}]`)
}

func fixtureRequest(name string) appautomation.SubmitRequest {
	return appautomation.SubmitRequest{
		Name:        name,
		DSL:         fixtureDSL(),
		Input:       map[string]json.RawMessage{"who": json.RawMessage(`"world"`)},
		MaxAttempts: 2,
		TimeoutMS:   5_000,
	}
}

func storedJob(t *testing.T, repo *pgautomation.Repository, jobID string) domainautomation.Job {
	t.Helper()
	job, err := repo.GetJob(context.Background(), jobID)
	if err != nil {
		t.Fatalf("GetJob(%s): %v", jobID, err)
	}
	return job
}

func createRepoJob(t *testing.T, repo *pgautomation.Repository, principalID, name string, availableAt time.Time, maxAttempts int) domainautomation.Job {
	t.Helper()
	job := domainautomation.Job{
		ID:          id.New(),
		PrincipalID: principalID,
		Name:        name,
		DSL:         fixtureDSL(),
		Input:       map[string]domainautomation.InputValue{},
		RequestHash: "hash-" + name,
		Status:      domainautomation.StatusQueued,
		MaxAttempts: maxAttempts,
		TimeoutMS:   5_000,
		AvailableAt: availableAt,
		CreatedAt:   availableAt,
		UpdatedAt:   availableAt,
	}
	created, err := repo.CreateJob(context.Background(), job, domainautomation.Quota{})
	if err != nil {
		t.Fatalf("CreateJob(%s): %v", name, err)
	}
	if created.ID != job.ID {
		t.Fatalf("created job ID = %q, want %q", created.ID, job.ID)
	}
	return created
}

func TestRepositoryJobLifecycleWithService(t *testing.T) {
	repo, pool := setupRepository(t)
	ctx := integrationContext(t)

	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	clock := func() time.Time { return now }
	svc := appautomation.NewService(repo, nil, appautomation.Options{
		Now:           clock,
		MaxActiveJobs: 3,
		Lease:         time.Minute,
	})

	principalA, principalB, principalC := id.New(), id.New(), id.New()
	request := fixtureRequest("job-a")

	job1, err := svc.Submit(ctx, principalA, " key-a ", request)
	if err != nil {
		t.Fatalf("submit job1: %v", err)
	}
	if job1.Status != domainautomation.StatusQueued || job1.PrincipalID != principalA || job1.IdempotencyKey != "key-a" {
		t.Fatalf("unexpected submitted job1: %+v", *job1)
	}
	if job1.MaxAttempts != 2 || job1.TimeoutMS != 5_000 || len(job1.RequestHash) != 64 {
		t.Fatalf("unexpected job1 policy fields/hash: %+v", *job1)
	}

	now = now.Add(time.Millisecond)
	job2, err := svc.Submit(ctx, principalA, "key-b", fixtureRequest("job-b"))
	if err != nil {
		t.Fatalf("submit job2: %v", err)
	}
	now = now.Add(time.Millisecond)
	job3, err := svc.Submit(ctx, principalA, "key-c", fixtureRequest("job-c"))
	if err != nil {
		t.Fatalf("submit job3: %v", err)
	}

	// Replay with surrounding whitespace in the idempotency key returns the
	// original row and does not consume another quota slot.
	replay, err := svc.Submit(ctx, principalA, "key-a", request)
	if err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if replay.ID != job1.ID || !replay.CreatedAt.Equal(job1.CreatedAt) {
		t.Fatalf("replay returned %+v, want original %+v", *replay, *job1)
	}
	changed := request
	changed.Name = "job-a-changed"
	if _, err := svc.Submit(ctx, principalA, "key-a", changed); !errors.Is(err, domainautomation.ErrIdempotencyConflict) {
		t.Fatalf("key reuse with different fingerprint = %v, want ErrIdempotencyConflict", err)
	}
	if _, err := svc.Submit(ctx, principalA, "key-d", fixtureRequest("job-d")); !errors.Is(err, domainautomation.ErrQuotaExceeded) {
		t.Fatalf("fourth active job for principalA = %v, want ErrQuotaExceeded", err)
	}

	now = now.Add(time.Millisecond)
	jobB1, err := svc.Submit(ctx, principalB, "key-a", request)
	if err != nil {
		t.Fatalf("submit jobB1 with the same key as principalA: %v", err)
	}
	if jobB1.ID == job1.ID {
		t.Fatal("idempotency key from another principal returned principalA's job")
	}
	now = now.Add(time.Millisecond)
	jobB2, err := svc.Submit(ctx, principalB, "", fixtureRequest("job-b2"))
	if err != nil {
		t.Fatalf("submit jobB2 without idempotency key: %v", err)
	}
	now = now.Add(time.Millisecond)
	jobB3, err := svc.Submit(ctx, principalB, "", fixtureRequest("job-b2"))
	if err != nil {
		t.Fatalf("submit jobB3 with empty key: %v", err)
	}
	if jobB2.ID == jobB3.ID {
		t.Fatal("empty idempotency keys must not deduplicate jobs")
	}
	if _, err := svc.Submit(ctx, principalB, "key-z", fixtureRequest("job-b4")); !errors.Is(err, domainautomation.ErrQuotaExceeded) {
		t.Fatalf("fourth active job for principalB = %v, want ErrQuotaExceeded", err)
	}

	var keyIsNull bool
	if err := pool.QueryRow(ctx, `SELECT idempotency_key IS NULL FROM mw_automation_job WHERE id=$1::uuid`, jobB2.ID).Scan(&keyIsNull); err != nil {
		t.Fatalf("query null idempotency key: %v", err)
	}
	if !keyIsNull {
		t.Fatal("empty idempotency key was not persisted as NULL")
	}

	// Round-trip JSONB payloads and policy fields through GetJob.
	persisted := storedJob(t, repo, job1.ID)
	if persisted.Name != "job-a" || persisted.Status != domainautomation.StatusQueued || persisted.Attempt != 0 {
		t.Fatalf("round-tripped job mismatch: %+v", persisted)
	}
	if persisted.MaxAttempts != 2 || persisted.TimeoutMS != 5_000 || persisted.Progress != 0 || persisted.CancelRequested {
		t.Fatalf("round-tripped policy fields mismatch: %+v", persisted)
	}
	if persisted.Input["who"] != "world" {
		t.Fatalf("round-tripped input = %#v, want who=world", persisted.Input)
	}
	if !strings.Contains(string(persisted.DSL), `"add"`) || !strings.Contains(string(persisted.DSL), `"sum"`) {
		t.Fatalf("round-tripped DSL = %s", persisted.DSL)
	}
	if persisted.StartedAt != nil || persisted.FinishedAt != nil || persisted.LeaseExpiresAt != nil || persisted.WorkerID != "" || persisted.Error != "" {
		t.Fatalf("unexpected initial lifecycle fields: %+v", persisted)
	}

	// Lists are principal-scoped, newest first, with status filter and pagination.
	listed, err := repo.ListJobs(ctx, principalA, domainautomation.ListFilter{})
	if err != nil {
		t.Fatalf("list principalA: %v", err)
	}
	if len(listed) != 3 || listed[0].ID != job3.ID || listed[1].ID != job2.ID || listed[2].ID != job1.ID {
		t.Fatalf("list principalA order = %v", jobIDs(listed))
	}
	filtered, err := repo.ListJobs(ctx, principalA, domainautomation.ListFilter{
		Status: domainautomation.StatusQueued, Limit: 1, Offset: 1,
	})
	if err != nil {
		t.Fatalf("filtered list: %v", err)
	}
	if len(filtered) != 1 || filtered[0].ID != job2.ID {
		t.Fatalf("filtered list = %v, want [%s]", jobIDs(filtered), job2.ID)
	}
	running, err := repo.ListJobs(ctx, principalA, domainautomation.ListFilter{Status: domainautomation.StatusRunning})
	if err != nil {
		t.Fatalf("running list: %v", err)
	}
	if running == nil || len(running) != 0 {
		t.Fatalf("running list must be a non-nil empty slice, got %#v", running)
	}
	foreign, err := repo.ListJobs(ctx, principalC, domainautomation.ListFilter{})
	if err != nil {
		t.Fatalf("foreign list: %v", err)
	}
	if len(foreign) != 0 {
		t.Fatalf("foreign list leaked %d rows", len(foreign))
	}

	// Ownership is enforced by service and repository-backed CancelJob.
	if _, err := svc.Get(ctx, principalB, job1.ID); !errors.Is(err, domainautomation.ErrForbidden) {
		t.Fatalf("foreign Get = %v, want ErrForbidden", err)
	}
	if _, err := svc.Get(ctx, principalA, id.New()); !errors.Is(err, domainautomation.ErrNotFound) {
		t.Fatalf("missing Get = %v, want ErrNotFound", err)
	}
	if _, err := repo.GetJob(ctx, "not-a-uuid"); !errors.Is(err, domainautomation.ErrNotFound) {
		t.Fatalf("invalid UUID GetJob = %v, want ErrNotFound", err)
	}
	if _, err := svc.Cancel(ctx, principalB, job1.ID); !errors.Is(err, domainautomation.ErrForbidden) {
		t.Fatalf("foreign Cancel = %v, want ErrForbidden", err)
	}
	if stillQueued := storedJob(t, repo, job1.ID); stillQueued.Status != domainautomation.StatusQueued || stillQueued.CancelRequested {
		t.Fatalf("foreign cancel mutated job1: %+v", stillQueued)
	}

	now = now.Add(time.Millisecond)
	canceled, err := svc.Cancel(ctx, principalA, job1.ID)
	if err != nil {
		t.Fatalf("cancel queued job1: %v", err)
	}
	if canceled.Status != domainautomation.StatusCanceled || !canceled.CancelRequested ||
		canceled.Error != "canceled by request" || canceled.Progress != 0 ||
		canceled.Result != nil || canceled.WorkerID != "" || canceled.LeaseExpiresAt != nil ||
		canceled.FinishedAt == nil || !canceled.FinishedAt.Equal(now) {
		t.Fatalf("unexpected canceled queued job: %+v", *canceled)
	}
	canceledAt := canceled.UpdatedAt
	now = now.Add(time.Second)
	again, err := svc.Cancel(ctx, principalA, job1.ID)
	if err != nil {
		t.Fatalf("repeat cancel: %v", err)
	}
	if again.Status != domainautomation.StatusCanceled || !again.UpdatedAt.Equal(canceledAt) || again.FinishedAt == nil || !again.FinishedAt.Equal(*canceled.FinishedAt) {
		t.Fatalf("repeat cancel changed terminal job: %+v", *again)
	}
	if _, err := svc.Cancel(ctx, principalB, job1.ID); !errors.Is(err, domainautomation.ErrForbidden) {
		t.Fatalf("foreign cancel of terminal job = %v, want ErrForbidden", err)
	}
	if _, err := svc.Cancel(ctx, principalA, id.New()); !errors.Is(err, domainautomation.ErrNotFound) {
		t.Fatalf("missing cancel = %v, want ErrNotFound", err)
	}

	// Canceling a queued job releases the quota slot.
	now = now.Add(time.Millisecond)
	job4, err := svc.Submit(ctx, principalA, "key-d", fixtureRequest("job-d"))
	if err != nil {
		t.Fatalf("submit after cancel freed quota: %v", err)
	}
	if job4.ID == "" || job4.Status != domainautomation.StatusQueued {
		t.Fatalf("unexpected job4: %+v", *job4)
	}

	// The service list projection strips execution payloads even though the
	// repository returns complete rows.
	projected, err := svc.List(ctx, principalA, domainautomation.ListFilter{})
	if err != nil {
		t.Fatalf("service list: %v", err)
	}
	for _, job := range projected {
		if job.DSL != nil || job.Input != nil || job.Result != nil {
			t.Fatalf("service list leaked payload fields for %s", job.ID)
		}
	}
}

func jobIDs(jobs []domainautomation.Job) []string {
	ids := make([]string, len(jobs))
	for i, job := range jobs {
		ids[i] = job.ID
	}
	return ids
}

func TestRepositoryClaimHeartbeatFinishAndRetry(t *testing.T) {
	repo, _ := setupRepository(t)
	ctx := integrationContext(t)

	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	principal := id.New()
	lease := 100 * time.Millisecond

	job1 := createRepoJob(t, repo, principal, "job1", now, 2)
	job2 := createRepoJob(t, repo, principal, "job2", now.Add(time.Millisecond), 2)
	job3 := createRepoJob(t, repo, principal, "job3", now.Add(2*time.Millisecond), 2)
	job4 := createRepoJob(t, repo, principal, "job4", now.Add(3*time.Millisecond), 2)

	claimed1, ok, err := repo.ClaimJob(ctx, "worker-1", lease, now)
	if err != nil || !ok {
		t.Fatalf("claim job1: ok=%v err=%v", ok, err)
	}
	if claimed1.ID != job1.ID || claimed1.Status != domainautomation.StatusRunning ||
		claimed1.Attempt != 1 || claimed1.WorkerID != "worker-1" ||
		claimed1.Progress != 0 || claimed1.StartedAt == nil || !claimed1.StartedAt.Equal(now) ||
		claimed1.LeaseExpiresAt == nil || !claimed1.LeaseExpiresAt.Equal(now.Add(lease)) {
		t.Fatalf("unexpected claimed1: %+v", claimed1)
	}
	if claimed, ok, err := repo.ClaimJob(ctx, "worker-x", lease, now); err != nil || ok || claimed.ID != "" {
		t.Fatalf("claim before next available_at = (%+v,%v,%v), want zero,false,nil", claimed, ok, err)
	}
	claimed2, ok, err := repo.ClaimJob(ctx, "worker-2", lease, now.Add(time.Millisecond))
	if err != nil || !ok || claimed2.ID != job2.ID {
		t.Fatalf("claim job2: ok=%v id=%q err=%v", ok, claimed2.ID, err)
	}

	// Heartbeat is lease/attempt fenced and monotonic.
	if _, err := repo.HeartbeatJob(ctx, job1.ID, "worker-2", 1, 90, now); !errors.Is(err, domainautomation.ErrLeaseLost) {
		t.Fatalf("foreign heartbeat = %v, want ErrLeaseLost", err)
	}
	if _, err := repo.HeartbeatJob(ctx, job1.ID, "worker-1", 2, 90, now); !errors.Is(err, domainautomation.ErrLeaseLost) {
		t.Fatalf("wrong-attempt heartbeat = %v, want ErrLeaseLost", err)
	}
	if _, err := repo.HeartbeatJob(ctx, id.New(), "worker-1", 1, 90, now); !errors.Is(err, domainautomation.ErrNotFound) {
		t.Fatalf("missing heartbeat = %v, want ErrNotFound", err)
	}
	heartbeatAt := now.Add(2 * time.Millisecond)
	progressed, err := repo.HeartbeatJob(ctx, job1.ID, "worker-1", 1, 40, heartbeatAt)
	if err != nil {
		t.Fatalf("heartbeat job1: %v", err)
	}
	if progressed.Progress != 40 || !progressed.UpdatedAt.Equal(heartbeatAt) || progressed.CancelRequested {
		t.Fatalf("unexpected heartbeat result: %+v", progressed)
	}
	if regressed, err := repo.HeartbeatJob(ctx, job1.ID, "worker-1", 1, 10, heartbeatAt); err != nil || regressed.Progress != 40 {
		t.Fatalf("heartbeat regressed progress: job=%+v err=%v", regressed, err)
	}
	if clamped, err := repo.HeartbeatJob(ctx, job1.ID, "worker-1", 1, 250, heartbeatAt); err != nil || clamped.Progress != 100 {
		t.Fatalf("heartbeat did not clamp progress: job=%+v err=%v", clamped, err)
	}

	resultJSON := json.RawMessage(`{"variables":{"sum":5}}`)
	if _, err := repo.FinishJob(ctx, job1.ID, "worker-1", 1, domainautomation.StatusRunning, 100, resultJSON, "", now); !errors.Is(err, domainautomation.ErrInvalidInput) {
		t.Fatalf("finish with running status = %v, want ErrInvalidInput", err)
	}
	if _, err := repo.FinishJob(ctx, job1.ID, "worker-2", 1, domainautomation.StatusSucceeded, 100, resultJSON, "", now); !errors.Is(err, domainautomation.ErrLeaseLost) {
		t.Fatalf("foreign finish = %v, want ErrLeaseLost", err)
	}
	finishedAt := now.Add(3 * time.Millisecond)
	finished, err := repo.FinishJob(ctx, job1.ID, "worker-1", 1, domainautomation.StatusSucceeded, 50, resultJSON, "ignored error", finishedAt)
	if err != nil {
		t.Fatalf("finish job1: %v", err)
	}
	if finished.Status != domainautomation.StatusSucceeded || finished.Error != "" ||
		finished.Progress != 100 || !jsonEqual(t, finished.Result, resultJSON) ||
		finished.LeaseExpiresAt != nil || finished.FinishedAt == nil || !finished.FinishedAt.Equal(finishedAt) {
		t.Fatalf("unexpected finished job1: %+v", finished)
	}
	if _, err := repo.FinishJob(ctx, job1.ID, "worker-1", 1, domainautomation.StatusSucceeded, 100, resultJSON, "", finishedAt); !errors.Is(err, domainautomation.ErrLeaseLost) {
		t.Fatalf("second finish = %v, want ErrLeaseLost", err)
	}
	if _, err := repo.HeartbeatJob(ctx, job1.ID, "worker-1", 1, 50, finishedAt); !errors.Is(err, domainautomation.ErrLeaseLost) {
		t.Fatalf("heartbeat after finish = %v, want ErrLeaseLost", err)
	}
	if _, err := repo.RetryJob(ctx, job1.ID, "worker-1", 1, "late retry", finishedAt, finishedAt); !errors.Is(err, domainautomation.ErrLeaseLost) {
		t.Fatalf("retry after finish = %v, want ErrLeaseLost", err)
	}

	// Cancellation of a running job sets only cancel_requested; FinishJob then
	// gives cancellation priority even when the worker reports success.
	cancelAt := now.Add(4 * time.Millisecond)
	cancelRequested, err := repo.CancelJob(ctx, principal, job2.ID, cancelAt)
	if err != nil {
		t.Fatalf("request cancel for running job2: %v", err)
	}
	if cancelRequested.Status != domainautomation.StatusRunning || !cancelRequested.CancelRequested || !cancelRequested.UpdatedAt.Equal(cancelAt) {
		t.Fatalf("unexpected running cancel result: %+v", cancelRequested)
	}
	if again, err := repo.CancelJob(ctx, principal, job2.ID, cancelAt.Add(time.Second)); err != nil || again.Status != domainautomation.StatusRunning || !again.UpdatedAt.Equal(cancelAt) {
		t.Fatalf("repeat running cancel changed update time: job=%+v err=%v", again, err)
	}
	finishedCanceled, err := repo.FinishJob(ctx, job2.ID, "worker-2", 1, domainautomation.StatusSucceeded, 90, resultJSON, "", now.Add(5*time.Millisecond))
	if err != nil {
		t.Fatalf("finish canceled-running job2: %v", err)
	}
	if finishedCanceled.Status != domainautomation.StatusCanceled || finishedCanceled.Error != "canceled by request" ||
		finishedCanceled.Result != nil || finishedCanceled.Progress != 90 || finishedCanceled.LeaseExpiresAt != nil ||
		finishedCanceled.FinishedAt == nil {
		t.Fatalf("unexpected cancel-priority finish: %+v", finishedCanceled)
	}

	// Cancel requested while running: RetryJob converts the next retry to a
	// canceled terminal state instead of requeueing.
	if claimed, ok, err := repo.ClaimJob(ctx, "worker-3", lease, now.Add(3*time.Millisecond)); err != nil || !ok || claimed.ID != job3.ID || claimed.Attempt != 1 {
		t.Fatalf("claim job3: job=%+v ok=%v err=%v", claimed, ok, err)
	}
	if _, err := repo.CancelJob(ctx, principal, job3.ID, now.Add(4*time.Millisecond)); err != nil {
		t.Fatalf("cancel running job3: %v", err)
	}
	retriedCanceled, err := repo.RetryJob(ctx, job3.ID, "worker-3", 1, "timed out", now.Add(time.Second), now.Add(5*time.Millisecond))
	if err != nil {
		t.Fatalf("retry canceled job3: %v", err)
	}
	if retriedCanceled.Status != domainautomation.StatusCanceled || retriedCanceled.Error != "canceled by request" ||
		retriedCanceled.Progress != 0 || retriedCanceled.Result != nil || retriedCanceled.FinishedAt == nil ||
		retriedCanceled.WorkerID != "worker-3" || retriedCanceled.Attempt != 1 {
		t.Fatalf("unexpected canceled retry result: %+v", retriedCanceled)
	}

	// Normal retry goes back to queued, respects available_at, and the next
	// claim increments the attempt while preserving started_at.
	retryAt := now.Add(3 * time.Millisecond)
	claimed4, ok, err := repo.ClaimJob(ctx, "worker-4", lease, retryAt)
	if err != nil || !ok || claimed4.ID != job4.ID || claimed4.Attempt != 1 {
		t.Fatalf("claim job4: job=%+v ok=%v err=%v", claimed4, ok, err)
	}
	availableAt := retryAt.Add(time.Second)
	retriedAt := retryAt.Add(20 * time.Millisecond)
	if _, err := repo.HeartbeatJob(ctx, job4.ID, "worker-4", 1, 50, retriedAt); err != nil {
		t.Fatalf("heartbeat job4: %v", err)
	}
	retried, err := repo.RetryJob(ctx, job4.ID, "worker-4", 1, "timed out after 30ms", availableAt, retriedAt)
	if err != nil {
		t.Fatalf("retry job4: %v", err)
	}
	if retried.Status != domainautomation.StatusQueued || retried.Error != "timed out after 30ms" ||
		!retried.AvailableAt.Equal(availableAt) || retried.WorkerID != "" ||
		retried.LeaseExpiresAt != nil || retried.Progress != 0 || retried.FinishedAt != nil ||
		retried.Attempt != 1 || retried.Result != nil {
		t.Fatalf("unexpected retried job4: %+v", retried)
	}
	if claimed, ok, err := repo.ClaimJob(ctx, "worker-5", lease, availableAt.Add(-time.Millisecond)); err != nil || ok || claimed.ID != "" {
		t.Fatalf("claim job4 before available_at = (%+v,%v,%v), want zero,false,nil", claimed, ok, err)
	}
	claimedAgain, ok, err := repo.ClaimJob(ctx, "worker-5", lease, availableAt)
	if err != nil || !ok || claimedAgain.ID != job4.ID || claimedAgain.Attempt != 2 ||
		claimedAgain.Error != "" || claimedAgain.Progress != 0 || claimedAgain.WorkerID != "worker-5" ||
		claimedAgain.StartedAt == nil || claimed4.StartedAt == nil || !claimedAgain.StartedAt.Equal(*claimed4.StartedAt) {
		t.Fatalf("second claim job4 = job:%+v ok:%v err:%v", claimedAgain, ok, err)
	}
	if _, err := repo.RetryJob(ctx, job4.ID, "worker-4", 1, "stale", availableAt.Add(time.Second), availableAt); !errors.Is(err, domainautomation.ErrLeaseLost) {
		t.Fatalf("stale worker retry = %v, want ErrLeaseLost", err)
	}
}

func TestRepositoryCancelQueuedOwnershipAndInvalidIDs(t *testing.T) {
	repo, _ := setupRepository(t)
	ctx := integrationContext(t)

	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	principal, foreign := id.New(), id.New()
	job := createRepoJob(t, repo, principal, "queued", now, 1)

	if _, err := repo.CancelJob(ctx, foreign, job.ID, now); !errors.Is(err, domainautomation.ErrForbidden) {
		t.Fatalf("foreign cancel = %v, want ErrForbidden", err)
	}
	if _, err := repo.CancelJob(ctx, foreign, id.New(), now); !errors.Is(err, domainautomation.ErrNotFound) {
		t.Fatalf("missing cancel = %v, want ErrNotFound", err)
	}
	if _, err := repo.CancelJob(ctx, principal, "bad-uuid", now); !errors.Is(err, domainautomation.ErrNotFound) {
		t.Fatalf("invalid UUID cancel = %v, want ErrNotFound", err)
	}

	cancelAt := now.Add(time.Second)
	canceled, err := repo.CancelJob(ctx, principal, job.ID, cancelAt)
	if err != nil {
		t.Fatalf("cancel queued: %v", err)
	}
	if canceled.Status != domainautomation.StatusCanceled || !canceled.CancelRequested ||
		canceled.Error != "canceled by request" || canceled.Result != nil ||
		canceled.WorkerID != "" || canceled.LeaseExpiresAt != nil || canceled.Progress != 0 ||
		!canceled.AvailableAt.Equal(cancelAt) || canceled.FinishedAt == nil || !canceled.FinishedAt.Equal(cancelAt) {
		t.Fatalf("unexpected canceled job: %+v", canceled)
	}
	if claimed, ok, err := repo.ClaimJob(ctx, "worker", time.Minute, cancelAt); err != nil || ok || claimed.ID != "" {
		t.Fatalf("claim canceled job = (%+v,%v,%v), want zero,false,nil", claimed, ok, err)
	}
	again, err := repo.CancelJob(ctx, principal, job.ID, cancelAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("repeat queue cancel: %v", err)
	}
	if again.Status != domainautomation.StatusCanceled || !again.UpdatedAt.Equal(canceled.UpdatedAt) || !again.FinishedAt.Equal(*canceled.FinishedAt) {
		t.Fatalf("repeat cancel mutated terminal job: %+v", again)
	}
}

func TestRepositoryLeaseRecovery(t *testing.T) {
	repo, _ := setupRepository(t)
	ctx := integrationContext(t)

	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	principal := id.New()
	lease := 100 * time.Millisecond

	retryJob := createRepoJob(t, repo, principal, "recover-retry", now, 2)
	failJob := createRepoJob(t, repo, principal, "recover-fail", now.Add(time.Millisecond), 1)
	cancelJob := createRepoJob(t, repo, principal, "recover-cancel", now.Add(2*time.Millisecond), 2)

	claimed, ok, err := repo.ClaimJob(ctx, "worker-1", lease, now)
	if err != nil || !ok || claimed.ID != retryJob.ID {
		t.Fatalf("claim retry job: job=%+v ok=%v err=%v", claimed, ok, err)
	}
	claimed, ok, err = repo.ClaimJob(ctx, "worker-1", lease, now.Add(time.Millisecond))
	if err != nil || !ok || claimed.ID != failJob.ID || claimed.Attempt != 1 {
		t.Fatalf("claim fail job: job=%+v ok=%v err=%v", claimed, ok, err)
	}
	claimed, ok, err = repo.ClaimJob(ctx, "worker-1", lease, now.Add(2*time.Millisecond))
	if err != nil || !ok || claimed.ID != cancelJob.ID {
		t.Fatalf("claim cancel job: job=%+v ok=%v err=%v", claimed, ok, err)
	}
	if _, err := repo.CancelJob(ctx, principal, cancelJob.ID, now.Add(3*time.Millisecond)); err != nil {
		t.Fatalf("cancel running recovery job: %v", err)
	}

	// Only retryJob's 100ms lease has expired at t0+100ms.
	recoveryAt := now.Add(100 * time.Millisecond)
	recovered, err := repo.RecoverExpired(ctx, recoveryAt, 10)
	if err != nil {
		t.Fatalf("recover retry job: %v", err)
	}
	if len(recovered) != 1 || recovered[0].JobID != retryJob.ID ||
		recovered[0].PrincipalID != principal || recovered[0].PreviousStatus != domainautomation.StatusRunning ||
		recovered[0].Status != domainautomation.StatusQueued || recovered[0].Action != domainautomation.RecoverRetry ||
		recovered[0].Attempt != 1 || recovered[0].MaxAttempts != 2 {
		t.Fatalf("unexpected retry recovery: %+v", recovered)
	}
	requeued := storedJob(t, repo, retryJob.ID)
	if requeued.Status != domainautomation.StatusQueued || requeued.Error != "lease expired; requeued" ||
		requeued.WorkerID != "" || requeued.LeaseExpiresAt != nil || requeued.Progress != 0 ||
		requeued.Result != nil || requeued.FinishedAt != nil || !requeued.AvailableAt.Equal(recoveryAt) {
		t.Fatalf("unexpected requeued job: %+v", requeued)
	}
	reclaimed, ok, err := repo.ClaimJob(ctx, "worker-2", lease, recoveryAt)
	if err != nil || !ok || reclaimed.ID != retryJob.ID || reclaimed.Attempt != 2 ||
		reclaimed.StartedAt == nil || !reclaimed.StartedAt.Equal(now) || reclaimed.WorkerID != "worker-2" {
		t.Fatalf("reclaim recovered job: job=%+v ok=%v err=%v", reclaimed, ok, err)
	}
	// Finish the reclaimed attempt so it does not remain as another expired
	// lease in the limit/recovery phase below.
	if _, err := repo.FinishJob(ctx, retryJob.ID, "worker-2", 2, domainautomation.StatusSucceeded, 100, json.RawMessage(`{}`), "", recoveryAt); err != nil {
		t.Fatalf("finish reclaimed retry job: %v", err)
	}

	// failJob's lease expires one millisecond later; it is exhausted and fails.
	failAt := now.Add(101 * time.Millisecond)
	recovered, err = repo.RecoverExpired(ctx, failAt, 10)
	if err != nil {
		t.Fatalf("recover fail job: %v", err)
	}
	if len(recovered) != 1 || recovered[0].JobID != failJob.ID ||
		recovered[0].Status != domainautomation.StatusFailed || recovered[0].Action != domainautomation.RecoverFail ||
		recovered[0].Attempt != 1 || recovered[0].MaxAttempts != 1 {
		t.Fatalf("unexpected fail recovery: %+v", recovered)
	}
	failed := storedJob(t, repo, failJob.ID)
	if failed.Status != domainautomation.StatusFailed || failed.Error != "lease expired; attempts exhausted" ||
		failed.LeaseExpiresAt != nil || failed.Progress != 0 || failed.Result != nil ||
		failed.FinishedAt == nil || !failed.FinishedAt.Equal(failAt) {
		t.Fatalf("unexpected failed job after lease recovery: %+v", failed)
	}
	if claimed, ok, err := repo.ClaimJob(ctx, "worker-3", lease, failAt); err != nil || ok || claimed.ID != "" {
		t.Fatalf("claim exhausted job = (%+v,%v,%v), want zero,false,nil", claimed, ok, err)
	}

	// cancelJob's lease expires at t0+102ms and its pending cancellation wins.
	cancelAt := now.Add(102 * time.Millisecond)
	recovered, err = repo.RecoverExpired(ctx, cancelAt, 10)
	if err != nil {
		t.Fatalf("recover canceled job: %v", err)
	}
	if len(recovered) != 1 || recovered[0].JobID != cancelJob.ID ||
		recovered[0].Status != domainautomation.StatusCanceled || recovered[0].Action != domainautomation.RecoverCancel ||
		recovered[0].Attempt != 1 || recovered[0].MaxAttempts != 2 {
		t.Fatalf("unexpected cancel recovery: %+v", recovered)
	}
	canceled := storedJob(t, repo, cancelJob.ID)
	if canceled.Status != domainautomation.StatusCanceled || canceled.Error != "canceled by request after lease expiry" ||
		!canceled.CancelRequested || canceled.LeaseExpiresAt != nil || canceled.Progress != 0 ||
		canceled.Result != nil || canceled.FinishedAt == nil || !canceled.FinishedAt.Equal(cancelAt) {
		t.Fatalf("unexpected canceled job after lease recovery: %+v", canceled)
	}
	if claimed, ok, err := repo.ClaimJob(ctx, "worker-3", lease, cancelAt); err != nil || ok || claimed.ID != "" {
		t.Fatalf("claim canceled recovery job = (%+v,%v,%v), want zero,false,nil", claimed, ok, err)
	}

	// limit is honored; limit <= 0 matches MemoryStore's unlimited behavior.
	first := createRepoJob(t, repo, principal, "limit-one", now.Add(200*time.Millisecond), 2)
	second := createRepoJob(t, repo, principal, "limit-two", now.Add(201*time.Millisecond), 2)
	if claimed, ok, err := repo.ClaimJob(ctx, "worker-6", lease, now.Add(200*time.Millisecond)); err != nil || !ok || claimed.ID != first.ID {
		t.Fatalf("claim limit-one: job=%+v ok=%v err=%v", claimed, ok, err)
	}
	if claimed, ok, err := repo.ClaimJob(ctx, "worker-6", lease, now.Add(201*time.Millisecond)); err != nil || !ok || claimed.ID != second.ID {
		t.Fatalf("claim limit-two: job=%+v ok=%v err=%v", claimed, ok, err)
	}
	limitAt := now.Add(400 * time.Millisecond)
	recovered, err = repo.RecoverExpired(ctx, limitAt, 1)
	if err != nil {
		t.Fatalf("recover with limit=1: %v", err)
	}
	if len(recovered) != 1 || recovered[0].JobID != first.ID {
		t.Fatalf("limit=1 recovered = %+v, want first job %s", recovered, first.ID)
	}
	if stillRunning := storedJob(t, repo, second.ID); stillRunning.Status != domainautomation.StatusRunning {
		t.Fatalf("limit=1 must leave second job running: %+v", stillRunning)
	}
	recovered, err = repo.RecoverExpired(ctx, limitAt, 0)
	if err != nil {
		t.Fatalf("recover with unlimited batch: %v", err)
	}
	if len(recovered) != 1 || recovered[0].JobID != second.ID {
		t.Fatalf("limit<=0 recovered = %+v, want second job %s", recovered, second.ID)
	}
}

func TestRepositoryConcurrentQuotaAndIdempotency(t *testing.T) {
	repo, pool := setupRepository(t)
	ctx := integrationContext(t)

	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	svc := appautomation.NewService(repo, nil, appautomation.Options{
		Now:           func() time.Time { return now },
		MaxActiveJobs: 2,
		Lease:         time.Minute,
	})

	// Concurrent submissions with the same principal, key, and request must
	// all return one job (advisory-lock serialization + recheck in the tx).
	principalSame := id.New()
	const sameWorkers = 10
	sameJobs := make([]*domainautomation.Job, sameWorkers)
	sameErrs := make([]error, sameWorkers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < sameWorkers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			sameJobs[i], sameErrs[i] = svc.Submit(ctx, principalSame, "same-key", fixtureRequest("same-key-job"))
		}(i)
	}
	close(start)
	wg.Wait()
	for i := 0; i < sameWorkers; i++ {
		if sameErrs[i] != nil {
			t.Fatalf("same-key concurrent Submit[%d]: %v", i, sameErrs[i])
		}
		if sameJobs[i] == nil || sameJobs[i].ID != sameJobs[0].ID {
			t.Fatalf("same-key concurrent submit returned distinct IDs: [%d]=%v [0]=%v", i, sameJobs[i], sameJobs[0])
		}
	}
	var sameCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_automation_job WHERE principal_id=$1`, principalSame).Scan(&sameCount); err != nil {
		t.Fatalf("count same-key rows: %v", err)
	}
	if sameCount != 1 {
		t.Fatalf("same-key concurrent submissions persisted %d rows, want 1", sameCount)
	}

	// Concurrent distinct submissions against a quota of 2 must admit exactly
	// two and reject the rest with ErrQuotaExceeded.
	principalQuota := id.New()
	const quotaWorkers = 12
	quotaErrs := make([]error, quotaWorkers)
	start = make(chan struct{})
	for i := 0; i < quotaWorkers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, quotaErrs[i] = svc.Submit(ctx, principalQuota, fmt.Sprintf("key-%d", i), fixtureRequest("quota-job"))
		}(i)
	}
	close(start)
	wg.Wait()
	succeeded, quotaRejected := 0, 0
	for i := 0; i < quotaWorkers; i++ {
		switch {
		case quotaErrs[i] == nil:
			succeeded++
		case errors.Is(quotaErrs[i], domainautomation.ErrQuotaExceeded):
			quotaRejected++
		default:
			t.Fatalf("quota concurrent Submit[%d] unexpected error: %v", i, quotaErrs[i])
		}
	}
	if succeeded != 2 || quotaRejected != quotaWorkers-2 {
		t.Fatalf("quota race admitted=%d rejected=%d, want 2/%d", succeeded, quotaRejected, quotaWorkers-2)
	}
	var quotaCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_automation_job WHERE principal_id=$1`, principalQuota).Scan(&quotaCount); err != nil {
		t.Fatalf("count quota rows: %v", err)
	}
	if quotaCount != 2 {
		t.Fatalf("quota race persisted %d rows, want 2", quotaCount)
	}
}

func TestRepositoryConcurrentClaimNoDuplicates(t *testing.T) {
	repo, pool := setupRepository(t)
	ctx := integrationContext(t)

	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	principal := id.New()
	const jobCount = 8
	for i := 0; i < jobCount; i++ {
		createRepoJob(t, repo, principal, fmt.Sprintf("claim-%d", i), now, 1)
	}

	type claimResult struct {
		job domainautomation.Job
		ok  bool
		err error
	}
	results := make([]claimResult, jobCount)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < jobCount; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			job, ok, err := repo.ClaimJob(ctx, fmt.Sprintf("worker-%d", i), time.Minute, now)
			results[i] = claimResult{job: job, ok: ok, err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	seen := make(map[string]struct{}, jobCount)
	for i, result := range results {
		if result.err != nil {
			t.Fatalf("concurrent ClaimJob[%d]: %v", i, result.err)
		}
		if !result.ok || result.job.ID == "" || result.job.Status != domainautomation.StatusRunning || result.job.Attempt != 1 {
			t.Fatalf("concurrent ClaimJob[%d] unexpected result: %+v", i, result)
		}
		if _, duplicate := seen[result.job.ID]; duplicate {
			t.Fatalf("job %s claimed more than once in concurrent ClaimJob", result.job.ID)
		}
		seen[result.job.ID] = struct{}{}
	}
	if len(seen) != jobCount {
		t.Fatalf("concurrent claims got %d distinct jobs, want %d", len(seen), jobCount)
	}
	if claimed, ok, err := repo.ClaimJob(ctx, "worker-extra", time.Minute, now); err != nil || ok || claimed.ID != "" {
		t.Fatalf("extra claim after all jobs claimed = (%+v,%v,%v), want zero,false,nil", claimed, ok, err)
	}
	var runningCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_automation_job WHERE status='running'`).Scan(&runningCount); err != nil {
		t.Fatalf("count running jobs: %v", err)
	}
	if runningCount != jobCount {
		t.Fatalf("running jobs after concurrent claims = %d, want %d", runningCount, jobCount)
	}
}

func jsonEqual(t *testing.T, got, want json.RawMessage) bool {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("decode got JSON %s: %v", got, err)
	}
	if err := json.Unmarshal(want, &wantValue); err != nil {
		t.Fatalf("decode want JSON %s: %v", want, err)
	}
	return reflect.DeepEqual(gotValue, wantValue)
}

func TestRepositoryWorkerEndToEnd(t *testing.T) {
	repo, _ := setupRepository(t)
	ctx := integrationContext(t)

	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	svc := appautomation.NewService(repo, nil, appautomation.Options{Now: func() time.Time { return now }})
	principal := id.New()
	submitted, err := svc.Submit(ctx, principal, "worker-e2e", appautomation.SubmitRequest{
		Name:        "worker-e2e",
		DSL:         json.RawMessage(`[{"op":"add","var":"sum","left":2,"right":3},{"op":"assert","left":{"var":"sum"},"right":5}]`),
		MaxAttempts: 1,
		TimeoutMS:   1000,
	})
	if err != nil {
		t.Fatalf("submit worker job: %v", err)
	}
	processed, err := svc.RunWorkerOnce(ctx, appautomation.WorkerOptions{
		WorkerID:    "integration-worker",
		Concurrency: 1,
		Lease:       time.Minute,
	})
	if err != nil {
		t.Fatalf("run worker once: %v", err)
	}
	if processed != 1 {
		t.Fatalf("worker processed %d jobs, want 1", processed)
	}
	finished, err := svc.Get(ctx, principal, submitted.ID)
	if err != nil {
		t.Fatalf("get finished worker job: %v", err)
	}
	if finished.Status != domainautomation.StatusSucceeded || finished.Attempt != 1 ||
		finished.Progress != 100 || finished.WorkerID != "integration-worker" ||
		finished.Error != "" || finished.StartedAt == nil || finished.FinishedAt == nil ||
		finished.LeaseExpiresAt != nil {
		t.Fatalf("unexpected finished worker job: %+v", *finished)
	}
	var payload struct {
		Variables map[string]float64 `json:"variables"`
	}
	if err := json.Unmarshal(finished.Result, &payload); err != nil {
		t.Fatalf("decode worker result %s: %v", finished.Result, err)
	}
	if payload.Variables["sum"] != 5 {
		t.Fatalf("worker result variables = %#v, want sum=5", payload.Variables)
	}
}
