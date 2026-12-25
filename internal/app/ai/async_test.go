package ai

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/ai"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

type fakeOps struct {
	mu       sync.Mutex
	jobs     map[string]*domain.AsyncJob
	order    []string
	evalRuns []domain.EvalRun
}

func newFakeOps() *fakeOps {
	return &fakeOps{jobs: map[string]*domain.AsyncJob{}}
}

func cloneJob(job *domain.AsyncJob) *domain.AsyncJob {
	copied := *job
	if job.Input != nil {
		input := make(map[string]any, len(job.Input))
		for key, value := range job.Input {
			input[key] = value
		}
		copied.Input = input
	}
	if job.LeaseExpiresAt != nil {
		expiry := *job.LeaseExpiresAt
		copied.LeaseExpiresAt = &expiry
	}
	return &copied
}

func (o *fakeOps) CreateJob(_ context.Context, job *domain.AsyncJob) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if job.IdempotencyKey != "" {
		for _, existing := range o.jobs {
			if existing.ActionID == job.ActionID && existing.IdempotencyKey == job.IdempotencyKey {
				return domain.ErrIdempotencyConflict
			}
		}
	}
	o.jobs[job.ID] = cloneJob(job)
	o.order = append(o.order, job.ID)
	return nil
}

func (o *fakeOps) GetJobByID(_ context.Context, id string) (*domain.AsyncJob, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	job, ok := o.jobs[id]
	if !ok {
		return nil, nil
	}
	return cloneJob(job), nil
}

func (o *fakeOps) GetJobByKey(_ context.Context, actionID, idempotencyKey string) (*domain.AsyncJob, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, job := range o.jobs {
		if job.ActionID == actionID && job.IdempotencyKey == idempotencyKey {
			return cloneJob(job), nil
		}
	}
	return nil, nil
}

func (o *fakeOps) ListJobs(_ context.Context, filter domain.JobFilter) ([]domain.AsyncJob, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]domain.AsyncJob, 0)
	for i := len(o.order) - 1; i >= 0; i-- {
		job := o.jobs[o.order[i]]
		if filter.Status != "" && job.Status != filter.Status {
			continue
		}
		if filter.ActionName != "" && job.ActionName != filter.ActionName {
			continue
		}
		out = append(out, *cloneJob(job))
		if filter.Limit > 0 && len(out) >= filter.Limit {
			break
		}
	}
	return out, nil
}

func (o *fakeOps) ClaimJob(_ context.Context, workerID string, lease time.Duration, now time.Time) (*domain.AsyncJob, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, id := range o.order {
		job := o.jobs[id]
		if job.Status == domain.JobRunning && job.LeaseExpiresAt != nil && !job.LeaseExpiresAt.After(now) && job.Attempts >= job.MaxAttempts {
			job.Status = domain.JobFailed
			job.LeaseOwner = ""
			job.LeaseExpiresAt = nil
			job.Input = nil
			if job.LastError == "" {
				job.LastError = "lease expired and retries exhausted"
			}
			finished := now
			job.FinishedAt = &finished
			job.UpdatedAt = now
		}
	}
	for _, id := range o.order {
		job := o.jobs[id]
		expired := job.Status == domain.JobRunning && job.LeaseExpiresAt != nil && !job.LeaseExpiresAt.After(now)
		eligible := (job.Status == domain.JobQueued && !job.AvailableAt.After(now)) || (expired && job.Attempts < job.MaxAttempts)
		if !eligible {
			continue
		}
		job.Status = domain.JobRunning
		job.Attempts++
		job.LeaseOwner = workerID
		expires := now.Add(lease)
		job.LeaseExpiresAt = &expires
		job.UpdatedAt = now
		if job.StartedAt == nil {
			started := now
			job.StartedAt = &started
		}
		return cloneJob(job), nil
	}
	return nil, nil
}

func (o *fakeOps) RetryJob(_ context.Context, id, workerID string, attempts int, invocationID, errMsg string, inputTokens, outputTokens int, availableAt, now time.Time) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	job := o.jobs[id]
	if job == nil || job.Status != domain.JobRunning || job.LeaseOwner != workerID || job.Attempts != attempts {
		return domain.ErrJobLeaseLost
	}
	job.Status = domain.JobQueued
	job.LeaseOwner = ""
	job.LeaseExpiresAt = nil
	job.InvocationID = invocationID
	job.LastError = errMsg
	job.InputTokens = inputTokens
	job.OutputTokens = outputTokens
	job.AvailableAt = availableAt
	job.UpdatedAt = now
	return nil
}

func (o *fakeOps) CompleteJob(_ context.Context, id, workerID string, attempts int, status domain.JobStatus, invocationID, errMsg string, inputTokens, outputTokens int, now time.Time) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	job := o.jobs[id]
	if job == nil || job.Status != domain.JobRunning || job.LeaseOwner != workerID || job.Attempts != attempts {
		return domain.ErrJobLeaseLost
	}
	job.Status = status
	job.LeaseOwner = ""
	job.LeaseExpiresAt = nil
	job.Input = nil
	job.InvocationID = invocationID
	job.LastError = errMsg
	job.InputTokens = inputTokens
	job.OutputTokens = outputTokens
	finished := now
	job.FinishedAt = &finished
	job.UpdatedAt = now
	return nil
}

func (o *fakeOps) CountJobsByStatus(_ context.Context) (map[domain.JobStatus]int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	counts := map[domain.JobStatus]int{}
	for _, job := range o.jobs {
		counts[job.Status]++
	}
	return counts, nil
}

func (o *fakeOps) CreateEvalRun(_ context.Context, run *domain.EvalRun) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	copied := *run
	copied.Report = append([]byte(nil), run.Report...)
	o.evalRuns = append(o.evalRuns, copied)
	return nil
}

func (o *fakeOps) ListEvalRuns(_ context.Context, filter domain.EvalRunFilter) ([]domain.EvalRun, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]domain.EvalRun, 0)
	for _, run := range o.evalRuns {
		if filter.Suite != "" && run.Suite != filter.Suite {
			continue
		}
		if filter.Version != "" && run.Version != filter.Version {
			continue
		}
		if filter.Capability != "" && run.Capability != filter.Capability {
			continue
		}
		if !filter.Since.IsZero() && run.StartedAt.Before(filter.Since) {
			continue
		}
		out = append(out, run)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}

type asyncMetrics struct {
	inc      map[string]int
	observed map[string][]float64
	gauges   map[string]float64
}

func newAsyncMetrics() *asyncMetrics {
	return &asyncMetrics{inc: map[string]int{}, observed: map[string][]float64{}, gauges: map[string]float64{}}
}

func metricKey(name string, labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := []string{name}
	for _, key := range keys {
		parts = append(parts, key+"="+labels[key])
	}
	return strings.Join(parts, "|")
}

func (m *asyncMetrics) Inc(name, _ string, labels map[string]string) {
	m.inc[metricKey(name, labels)]++
}

func (m *asyncMetrics) Observe(name, _ string, value float64, labels map[string]string) {
	m.observed[metricKey(name, labels)] = append(m.observed[metricKey(name, labels)], value)
}

func (m *asyncMetrics) Set(name, _ string, value float64, labels map[string]string) {
	m.gauges[metricKey(name, labels)] = value
}

type asyncHarness struct {
	service    *Service
	gateway    *fakeGateway
	repo       *fakeRepository
	ops        *fakeOps
	audit      *fakeAudit
	permission *fakePermission
	metrics    *asyncMetrics
	now        time.Time
}

func newAsyncHarness(t *testing.T, definition domain.Definition) *asyncHarness {
	t.Helper()
	repo := newFakeRepository()
	copied := definition
	repo.actions[copied.Name] = &copied
	repo.byID[copied.ID] = &copied
	gateway := &fakeGateway{response: domain.CompletionResponse{
		Text: `{"label":"network"}`, JSON: map[string]any{"label": "network"},
		Provider: "stub", Model: "stub-model", InputTokens: 12, OutputTokens: 5,
	}}
	ops := newFakeOps()
	audit := &fakeAudit{}
	permission := &fakePermission{decision: domainperm.Decision{Allowed: true}}
	metrics := newAsyncMetrics()
	harness := &asyncHarness{
		repo: repo, gateway: gateway, ops: ops, audit: audit, permission: permission, metrics: metrics,
		now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC),
	}
	service := NewService(repo, gateway, permission, audit,
		WithClock(func() time.Time { return harness.now }),
		WithOperations(ops), WithMetrics(metrics))
	harness.service = service
	return harness
}

func asyncTestDefinition() domain.Definition {
	definition := testDefinition()
	definition.ID = "11111111-1111-4111-8111-111111111111"
	definition.MaxRetries = 1
	return definition
}

func TestEnqueueValidatesPermissionConfirmationAndIdempotency(t *testing.T) {
	harness := newAsyncHarness(t, asyncTestDefinition())
	ctx := context.Background()

	harness.permission.decision = domainperm.Decision{Allowed: false}
	if _, err := harness.service.Enqueue(ctx, "ticket.classify", "k1", "alice", map[string]any{"text": "x"}, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	harness.audit.records = nil
	harness.permission.decision = domainperm.Decision{Allowed: true}
	definition := harness.repo.actions["ticket.classify"]
	definition.RequiresConfirmation = true
	if _, err := harness.service.Enqueue(ctx, "ticket.classify", "k1", "alice", map[string]any{"text": "x"}, false); !errors.Is(err, domain.ErrConfirmationRequired) {
		t.Fatalf("expected confirmation required, got %v", err)
	}
	if _, err := harness.service.Enqueue(ctx, "ticket.classify", "k1", "alice", map[string]any{}, true); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected invalid input, got %v", err)
	}
	job, err := harness.service.Enqueue(ctx, "ticket.classify", "k1", "alice", map[string]any{"text": "x"}, true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if job.Status != domain.JobQueued || job.MaxAttempts != 2 || job.Attempts != 0 {
		t.Fatalf("unexpected job: %+v", job)
	}
	again, err := harness.service.Enqueue(ctx, "ticket.classify", "k1", "alice", map[string]any{"text": "y"}, true)
	if err != nil {
		t.Fatalf("idempotent enqueue: %v", err)
	}
	if again.ID != job.ID {
		t.Fatalf("expected same job id, got %s vs %s", again.ID, job.ID)
	}
	if len(harness.ops.jobs) != 1 {
		t.Fatalf("expected one persisted job, got %d", len(harness.ops.jobs))
	}
	enqueueAudits := 0
	for _, record := range harness.audit.records {
		if record.Action == "ai.job.enqueue" && record.Effect == "allow" {
			enqueueAudits++
			if _, ok := record.After["input"]; ok {
				t.Fatalf("audit must not include raw input: %+v", record.After)
			}
		}
	}
	if enqueueAudits != 1 {
		t.Fatalf("expected one allow enqueue audit, got %d", enqueueAudits)
	}
}

func TestWorkerCompletesJobAndClearsInput(t *testing.T) {
	harness := newAsyncHarness(t, asyncTestDefinition())
	ctx := context.Background()
	job, err := harness.service.Enqueue(ctx, "ticket.classify", "k1", "alice", map[string]any{"text": "x"}, true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	processed, err := harness.service.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "w1"})
	if err != nil || processed != 1 {
		t.Fatalf("worker: processed=%d err=%v", processed, err)
	}
	stored := harness.ops.jobs[job.ID]
	if stored.Status != domain.JobSucceeded || stored.Attempts != 1 || stored.Input != nil {
		t.Fatalf("unexpected stored job after success: %+v", stored)
	}
	if stored.InvocationID == "" || stored.InputTokens != 12 || stored.OutputTokens != 5 {
		t.Fatalf("job not linked to invocation tokens: %+v", stored)
	}
	if len(harness.repo.invocations) != 1 || harness.repo.invocations[0].IdempotencyKey != "async:"+job.ID+":1" {
		t.Fatalf("invocation not linked: %+v", harness.repo.invocations)
	}
	if harness.metrics.inc[metricKey("metaweave_ai_async_job_total", map[string]string{"action": "ticket.classify", "status": "succeeded"})] != 1 {
		t.Fatalf("missing succeeded metric: %+v", harness.metrics.inc)
	}
	if len(harness.metrics.observed[metricKey("metaweave_ai_async_job_duration_seconds", map[string]string{"action": "ticket.classify"})]) != 1 {
		t.Fatalf("missing duration observation: %+v", harness.metrics.observed)
	}
	if harness.metrics.gauges[metricKey("metaweave_ai_async_jobs", map[string]string{"status": "succeeded"})] != 1 {
		t.Fatalf("missing queue gauge: %+v", harness.metrics.gauges)
	}
	foundAudit := false
	for _, record := range harness.audit.records {
		if record.Action == "ai.job.succeeded" {
			foundAudit = true
		}
	}
	if !foundAudit {
		t.Fatalf("missing completion audit: %+v", harness.audit.records)
	}
	processed, err = harness.service.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "w1"})
	if err != nil || processed != 0 {
		t.Fatalf("completed job should not be claimed again: processed=%d err=%v", processed, err)
	}
}

func TestWorkerRetriesTransientFailureWithBackoff(t *testing.T) {
	harness := newAsyncHarness(t, asyncTestDefinition())
	ctx := context.Background()
	harness.gateway.sequence = []func() (domain.CompletionResponse, error){
		func() (domain.CompletionResponse, error) {
			return domain.CompletionResponse{}, domain.ErrUnavailable
		},
		func() (domain.CompletionResponse, error) {
			return domain.CompletionResponse{JSON: map[string]any{"label": "ok"}, Provider: "p", Model: "m", InputTokens: 3, OutputTokens: 2}, nil
		},
	}
	job, err := harness.service.Enqueue(ctx, "ticket.classify", "", "alice", map[string]any{"text": "x"}, true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	processed, err := harness.service.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "w1"})
	if err != nil || processed != 1 {
		t.Fatalf("first run: processed=%d err=%v", processed, err)
	}
	stored := harness.ops.jobs[job.ID]
	if stored.Status != domain.JobQueued || stored.Attempts != 1 || stored.Input == nil {
		t.Fatalf("expected queued retry with input retained, got %+v", stored)
	}
	if stored.AvailableAt != harness.now.Add(time.Second) {
		t.Fatalf("expected 1s backoff, got %v", stored.AvailableAt)
	}
	if stored.LastError == "" || stored.InvocationID == "" {
		t.Fatalf("retry should retain failure and invocation link: %+v", stored)
	}
	processed, err = harness.service.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "w1"})
	if err != nil || processed != 0 {
		t.Fatalf("retry should wait for backoff, processed=%d err=%v", processed, err)
	}
	harness.now = harness.now.Add(2 * time.Second)
	processed, err = harness.service.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "w2"})
	if err != nil || processed != 1 {
		t.Fatalf("second run: processed=%d err=%v", processed, err)
	}
	stored = harness.ops.jobs[job.ID]
	if stored.Status != domain.JobSucceeded || stored.Attempts != 2 || stored.Input != nil || stored.InputTokens != 3 {
		t.Fatalf("unexpected job after retry success: %+v", stored)
	}
	if harness.metrics.inc[metricKey("metaweave_ai_async_job_total", map[string]string{"action": "ticket.classify", "status": "retried"})] != 1 {
		t.Fatalf("missing retried metric: %+v", harness.metrics.inc)
	}
	if len(harness.repo.invocations) != 2 {
		t.Fatalf("expected two invocation attempts, got %d", len(harness.repo.invocations))
	}
}

func TestWorkerStopsAtMaxAttemptsAndClearsInput(t *testing.T) {
	harness := newAsyncHarness(t, asyncTestDefinition())
	ctx := context.Background()
	harness.gateway.err = domain.ErrTimeout
	job, err := harness.service.Enqueue(ctx, "ticket.classify", "", "alice", map[string]any{"text": "x"}, true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, err := harness.service.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "w1"}); err != nil {
		t.Fatalf("first run: %v", err)
	}
	harness.now = harness.now.Add(5 * time.Second)
	if _, err := harness.service.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "w1"}); err != nil {
		t.Fatalf("second run: %v", err)
	}
	stored := harness.ops.jobs[job.ID]
	if stored.Status != domain.JobFailed || stored.Attempts != 2 || stored.MaxAttempts != 2 || stored.Input != nil || stored.LastError == "" {
		t.Fatalf("expected terminal failure after bounded retries, got %+v", stored)
	}
	if stored.FinishedAt == nil {
		t.Fatalf("terminal failure missing finishedAt: %+v", stored)
	}
	harness.now = harness.now.Add(time.Hour)
	if processed, err := harness.service.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "w1"}); err != nil || processed != 0 {
		t.Fatalf("failed job must not rerun: processed=%d err=%v", processed, err)
	}
}

func TestWorkerDoesNotRetryPermanentFailure(t *testing.T) {
	harness := newAsyncHarness(t, asyncTestDefinition())
	ctx := context.Background()
	harness.gateway.response = domain.CompletionResponse{JSON: map[string]any{"label": 42}, Provider: "p", Model: "m"}
	job, err := harness.service.Enqueue(ctx, "ticket.classify", "", "alice", map[string]any{"text": "x"}, true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, err := harness.service.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "w1"}); err != nil {
		t.Fatalf("worker: %v", err)
	}
	stored := harness.ops.jobs[job.ID]
	if stored.Status != domain.JobFailed || stored.Attempts != 1 || stored.Input != nil {
		t.Fatalf("permanent failure must be terminal on first attempt: %+v", stored)
	}
}

func TestExpiredLeaseIsReclaimedAndOldWorkerCannotComplete(t *testing.T) {
	harness := newAsyncHarness(t, asyncTestDefinition())
	ctx := context.Background()
	job, err := harness.service.Enqueue(ctx, "ticket.classify", "", "alice", map[string]any{"text": "x"}, true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	claimed, err := harness.ops.ClaimJob(ctx, "stale-worker", time.Second, harness.now)
	if err != nil || claimed == nil {
		t.Fatalf("claim by stale worker: job=%v err=%v", claimed, err)
	}
	harness.now = harness.now.Add(3 * time.Second)
	processed, err := harness.service.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "fresh-worker"})
	if err != nil || processed != 1 {
		t.Fatalf("fresh worker: processed=%d err=%v", processed, err)
	}
	stored := harness.ops.jobs[job.ID]
	if stored.Status != domain.JobSucceeded || stored.Attempts != 2 || stored.LeaseOwner != "" {
		t.Fatalf("expired lease not reclaimed correctly: %+v", stored)
	}
	if err := harness.ops.CompleteJob(ctx, job.ID, "stale-worker", 1, domain.JobFailed, "", "late failure", 0, 0, harness.now); !errors.Is(err, domain.ErrJobLeaseLost) {
		t.Fatalf("stale worker completion should lose lease, got %v", err)
	}
	if stored := harness.ops.jobs[job.ID]; stored.Status != domain.JobSucceeded {
		t.Fatalf("stale worker overwrote final state: %+v", stored)
	}
}

func TestGetJobOwnershipAndListFilter(t *testing.T) {
	harness := newAsyncHarness(t, asyncTestDefinition())
	ctx := context.Background()
	job, err := harness.service.Enqueue(ctx, "ticket.classify", "", "alice", map[string]any{"text": "x"}, true)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, err := harness.service.GetJob(ctx, job.ID, "bob"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected forbidden for other principal, got %v", err)
	}
	fetched, err := harness.service.GetJob(ctx, job.ID, "alice")
	if err != nil || fetched.ID != job.ID {
		t.Fatalf("owner should read job: job=%v err=%v", fetched, err)
	}
	if _, err := harness.service.GetJob(ctx, "missing", "alice"); !errors.Is(err, domain.ErrJobNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	list, err := harness.service.ListJobs(ctx, domain.JobFilter{Status: domain.JobQueued, ActionName: "ticket.classify", Limit: 10})
	if err != nil || len(list) != 1 || list[0].Input != nil {
		t.Fatalf("unexpected filtered list: %v err=%v", list, err)
	}
	if list, err := harness.service.ListJobs(ctx, domain.JobFilter{Status: domain.JobFailed}); err != nil || len(list) != 0 {
		t.Fatalf("unexpected failed list: %v err=%v", list, err)
	}
}

func TestRecordEvalRunAndDashboardTrends(t *testing.T) {
	harness := newAsyncHarness(t, asyncTestDefinition())
	ctx := context.Background()
	run := &domain.EvalRun{
		Suite: "support", Capability: "classification", Version: "v1", Provider: "p", Model: "m",
		StartedAt: harness.now.Add(-48 * time.Hour), Total: 2, Passed: 1, Failed: 1,
		AvgLatencyMs: 100, InputTokens: 1000, OutputTokens: 500, CostMicroUSD: 400,
		Report: []byte(`{"cases":2}`),
	}
	created, err := harness.service.RecordEvalRun(ctx, run)
	if err != nil {
		t.Fatalf("record eval run: %v", err)
	}
	if created.ID == "" || created.PassRate != 0.5 || created.CreatedAt.IsZero() {
		t.Fatalf("unexpected recorded run: %+v", created)
	}
	if harness.metrics.gauges[metricKey("metaweave_ai_eval_pass_rate", map[string]string{"suite": "support", "version": "v1"})] != 0.5 {
		t.Fatalf("missing pass rate gauge: %+v", harness.metrics.gauges)
	}
	if _, err := harness.service.RecordEvalRun(ctx, &domain.EvalRun{Suite: "support", Version: "v1", Capability: "classification", Total: 2, Passed: 1, Failed: 0}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected invalid count error, got %v", err)
	}
	if _, err := harness.service.RecordEvalRun(ctx, &domain.EvalRun{Suite: "support", Version: "v1", Capability: "classification", Total: 1, Passed: 1, Failed: 0, CostMicroUSD: -1}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected negative cost error, got %v", err)
	}
	_, _ = harness.service.RecordEvalRun(ctx, &domain.EvalRun{
		Suite: "support", Capability: "classification", Version: "v1", StartedAt: harness.now.Add(-24 * time.Hour),
		Total: 2, Passed: 2, AvgLatencyMs: 300, InputTokens: 2000, OutputTokens: 1000, CostMicroUSD: 600,
	})
	_, _ = harness.service.RecordEvalRun(ctx, &domain.EvalRun{
		Suite: "support", Capability: "classification", Version: "v2", StartedAt: harness.now.Add(-48 * time.Hour),
		Total: 1, Passed: 0, Failed: 1, AvgLatencyMs: 50, InputTokens: 100, OutputTokens: 50, CostMicroUSD: 100,
	})
	runs, err := harness.service.ListEvalRuns(ctx, domain.EvalRunFilter{Suite: "support", Since: harness.now.Add(-96 * time.Hour)})
	if err != nil || len(runs) != 3 || len(runs[0].Report) != 0 {
		t.Fatalf("listed runs should omit reports: runs=%+v err=%v", runs, err)
	}
	dashboard, err := harness.service.EvalDashboard(ctx, "support", 30)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if len(dashboard.Points) != 2 || len(dashboard.Versions) != 2 {
		t.Fatalf("unexpected dashboard shape: %+v", dashboard)
	}
	pointsByDay := map[string]domain.EvalTrendPoint{}
	for _, point := range dashboard.Points {
		pointsByDay[point.Day] = point
	}
	day1 := pointsByDay[harness.now.Add(-48*time.Hour).UTC().Format("2006-01-02")]
	if day1.Runs != 2 || day1.Passed != 1 || day1.Total != 3 || day1.AvgLatencyMs != 75 || day1.CostMicroUSD != 500 {
		t.Fatalf("unexpected day1 trend: %+v", day1)
	}
	day3 := pointsByDay[harness.now.Add(-24*time.Hour).UTC().Format("2006-01-02")]
	if day3.Runs != 1 || day3.PassRate != 1 || day3.InputTokens != 2000 {
		t.Fatalf("unexpected day3 trend: %+v", day3)
	}
	if dashboard.Versions[0].Version != "v1" || dashboard.Versions[0].Runs != 2 || dashboard.Versions[0].PassRate != 0.75 || dashboard.Versions[0].AvgLatencyMs != 200 || dashboard.Versions[0].CostMicroUSD != 1000 {
		t.Fatalf("unexpected v1 comparison: %+v", dashboard.Versions[0])
	}
	if dashboard.Versions[1].Version != "v2" || dashboard.Versions[1].PassRate != 0 {
		t.Fatalf("unexpected v2 comparison: %+v", dashboard.Versions[1])
	}
}
