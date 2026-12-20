package automation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	audit "github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/automation"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type auditRecorder struct {
	mu      sync.Mutex
	records []audit.Record
	err     error
}

func (a *auditRecorder) Write(_ context.Context, record audit.Record) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err != nil {
		return a.err
	}
	a.records = append(a.records, record)
	return nil
}

func (a *auditRecorder) snapshot() []audit.Record {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]audit.Record(nil), a.records...)
}

func countAudit(records []audit.Record, action string) int {
	count := 0
	for _, record := range records {
		if record.Action == action {
			count++
		}
	}
	return count
}

func countAuditEffect(records []audit.Record, action, effect string) int {
	count := 0
	for _, record := range records {
		if record.Action == action && record.Effect == effect {
			count++
		}
	}
	return count
}

func hasAudit(records []audit.Record, action, effect string) bool {
	for _, record := range records {
		if record.Action == action && record.Effect == effect {
			return true
		}
	}
	return false
}

func rawDSL(text string) json.RawMessage {
	return json.RawMessage(text)
}

func testService(clock *testClock, store domain.Store, recorder *auditRecorder, options Options) *Service {
	if options.Now == nil {
		options.Now = clock.Now
	}
	return NewService(store, recorder, options)
}

func mustSubmit(t *testing.T, svc *Service, principal, key string, request SubmitRequest) *domain.Job {
	t.Helper()
	job, err := svc.Submit(context.Background(), principal, key, request)
	if err != nil {
		t.Fatalf("Submit(%s, %s): %v", principal, key, err)
	}
	return job
}

func waitForStoredJob(t *testing.T, store domain.Store, id string, predicate func(domain.Job) bool) domain.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var last domain.Job
	for {
		job, err := store.GetJob(context.Background(), id)
		if err == nil {
			last = job
			if predicate(job) {
				return job
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for job %s; last status=%s progress=%d error=%q err=%v", id, last.Status, last.Progress, last.Error, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestSubmitRejectsUnsafeDSLAndInvalidRequests(t *testing.T) {
	tooManySteps := make([]string, domain.MaxSteps+1)
	tooManyWaits := make([]string, domain.MaxWaits+1)
	for i := range tooManySteps {
		tooManySteps[i] = `{"op":"set","var":"x","value":1}`
	}
	for i := range tooManyWaits {
		tooManyWaits[i] = `{"op":"wait","value":1}`
	}
	tooManyInputs := make(map[string]json.RawMessage, domain.MaxInputKeys+1)
	for i := 0; i <= domain.MaxInputKeys; i++ {
		tooManyInputs["k"+strings.Repeat("x", i)] = json.RawMessage(`"v"`)
	}

	valid := func() SubmitRequest {
		return SubmitRequest{Name: "valid", DSL: rawDSL(`[{"op":"set","var":"x","value":1}]`)}
	}
	cases := []struct {
		name    string
		mutate  func(*SubmitRequest)
		key     string
		request SubmitRequest
		want    string
	}{
		{name: "arbitrary script root", request: SubmitRequest{Name: "x", DSL: rawDSL(`{"script":"process.exit(1)"}`)}, want: "array"},
		{name: "exec op", request: SubmitRequest{Name: "x", DSL: rawDSL(`[{"op":"exec","value":"whoami"}]`)}, want: "unsupported"},
		{name: "unknown step field", request: SubmitRequest{Name: "x", DSL: rawDSL(`[{"op":"set","var":"x","value":1,"script":"require('fs')"}]`)}, want: "unknown field"},
		{name: "template interpolation is not a feature", request: SubmitRequest{Name: "x", DSL: rawDSL(`[{"op":"set","var":"x","value":"{{input.secret}}"}]`)}, want: ""},
		{name: "too many steps", request: SubmitRequest{Name: "x", DSL: rawDSL("[" + strings.Join(tooManySteps, ",") + "]")}, want: "steps"},
		{name: "too many waits", request: SubmitRequest{Name: "x", DSL: rawDSL("[" + strings.Join(tooManyWaits, ",") + "]")}, want: "wait"},
		{name: "wait exceeds per-step bound", request: SubmitRequest{Name: "x", DSL: rawDSL(`[{"op":"wait","value":2001}]`)}, want: "wait"},
		{name: "undefined variable", request: SubmitRequest{Name: "x", DSL: rawDSL(`[{"op":"add","var":"x","left":{"var":"missing"},"right":1}]`)}, want: "undefined"},
		{name: "arbitrary operand object", request: SubmitRequest{Name: "x", DSL: rawDSL(`[{"op":"set","var":"x","value":{"$expr":"7*6"}}]`)}, want: "reference"},
		{name: "division by zero is static", request: SubmitRequest{Name: "x", DSL: rawDSL(`[{"op":"div","var":"x","left":1,"right":0}]`)}, want: "division"},
		{name: "oversized literal", request: SubmitRequest{Name: "x", DSL: rawDSL(`[{"op":"set","var":"x","value":"` + strings.Repeat("a", domain.MaxStringBytes+1) + `"}]`)}, want: "4096"},
		{name: "nonfinite number", request: SubmitRequest{Name: "x", DSL: rawDSL(`[{"op":"set","var":"x","value":1e999}]`)}, want: ""},
		{name: "missing referenced input", request: SubmitRequest{Name: "x", DSL: rawDSL(`[{"op":"set","var":"x","value":{"input":"who"}}]`)}, want: "input"},
		{name: "too many input keys", mutate: func(r *SubmitRequest) { r.Input = tooManyInputs }, want: "input"},
		{name: "non-scalar input", mutate: func(r *SubmitRequest) { r.Input = map[string]json.RawMessage{"n": json.RawMessage(`{"nested":true}`)} }, want: "input"},
		{name: "empty name", mutate: func(r *SubmitRequest) { r.Name = "   " }, want: "name"},
		{name: "oversized name", mutate: func(r *SubmitRequest) { r.Name = strings.Repeat("n", domain.MaxNameBytes+1) }, want: "name"},
		{name: "too many attempts", mutate: func(r *SubmitRequest) { r.MaxAttempts = domain.MaxAttempts + 1 }, want: "maxAttempts"},
		{name: "negative attempts", mutate: func(r *SubmitRequest) { r.MaxAttempts = -1 }, want: "maxAttempts"},
		{name: "timeout over global bound", mutate: func(r *SubmitRequest) { r.TimeoutMS = domain.MaxTimeoutMS + 1 }, want: "timeoutMs"},
		{name: "timeout negative", mutate: func(r *SubmitRequest) { r.TimeoutMS = -1 }, want: "timeoutMs"},
		{name: "oversized idempotency key", key: strings.Repeat("k", domain.MaxIdempotencyKey+1), want: "idempotency"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := tc.request
			if request.DSL == nil {
				request = valid()
				if tc.mutate != nil {
					tc.mutate(&request)
				}
			}
			clock := newTestClock()
			store := NewMemoryStore()
			recorder := &auditRecorder{}
			svc := testService(clock, store, recorder, Options{})
			job, err := svc.Submit(context.Background(), "principal-a", tc.key, request)
			if tc.name == "template interpolation is not a feature" {
				if err != nil {
					t.Fatalf("literal template string should be accepted: %v", err)
				}
				if !strings.Contains(string(job.DSL), "{{input.secret}}") {
					t.Fatalf("literal string was rewritten: %s", job.DSL)
				}
				return
			}
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
			if tc.want != "" && !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.want)) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
			if job != nil {
				t.Fatalf("rejected submission returned a job: %+v", job)
			}
			records := recorder.snapshot()
			if len(records) != 1 || !hasAudit(records, "automation.job.submit", "deny") {
				t.Fatalf("expected one denied submit audit record, got %+v", records)
			}
			if records[0].ResourceKind != "automation_job" || records[0].PrincipalID != "principal-a" {
				t.Fatalf("unexpected audit identity: %+v", records[0])
			}
			listed, listErr := svc.List(context.Background(), "principal-a", domain.ListFilter{})
			if listErr != nil {
				t.Fatalf("List: %v", listErr)
			}
			if len(listed) != 0 {
				t.Fatalf("rejected submissions must not be stored: %+v", listed)
			}
		})
	}
}

func TestSubmitIdempotencyFingerprintAndPrincipalScope(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{})
	ctx := context.Background()
	firstRequest := SubmitRequest{
		Name:        "greeting",
		DSL:         rawDSL(`[ {"op":"set","as":"x","value":{"input":"n"}}, {"op":"add","var":"sum","left":{"var":"x"},"right":1} ]`),
		Input:       map[string]json.RawMessage{"n": json.RawMessage(`2`)},
		MaxAttempts: 2,
		TimeoutMS:   1000,
	}
	first := mustSubmit(t, svc, "principal-a", "key-1", firstRequest)
	// Whitespace and the "as" alias canonicalize to the same request.
	secondRequest := firstRequest
	secondRequest.DSL = rawDSL(`[{"op":"set","var":"x","value":{"input":"n"}},{"op":"add","var":"sum","left":{"var":"x"},"right":1}]`)
	second := mustSubmit(t, svc, "principal-a", "key-1", secondRequest)
	if first.ID != second.ID {
		t.Fatalf("idempotent replay created another job: %s vs %s", first.ID, second.ID)
	}
	if len(first.DSL) == 0 || strings.Contains(string(first.DSL), `"as"`) {
		t.Fatalf("stored DSL was not canonicalized: %s", first.DSL)
	}
	if first.RequestHash == "" || len(first.RequestHash) != 64 {
		t.Fatalf("request hash = %q, want sha-256 hex", first.RequestHash)
	}

	conflicts := []SubmitRequest{
		func() SubmitRequest { r := firstRequest; r.Name = "another"; return r }(),
		func() SubmitRequest {
			r := firstRequest
			r.Input = map[string]json.RawMessage{"n": json.RawMessage(`3`)}
			return r
		}(),
		func() SubmitRequest { r := firstRequest; r.TimeoutMS = 1001; return r }(),
		func() SubmitRequest {
			r := firstRequest
			r.DSL = rawDSL(`[{"op":"set","var":"x","value":9}]`)
			return r
		}(),
	}
	for i, conflict := range conflicts {
		if _, err := svc.Submit(ctx, "principal-a", "key-1", conflict); !errors.Is(err, domain.ErrIdempotencyConflict) {
			t.Fatalf("conflict %d: error = %v, want ErrIdempotencyConflict", i, err)
		}
	}
	other := mustSubmit(t, svc, "principal-b", "key-1", firstRequest)
	if other.ID == first.ID {
		t.Fatal("idempotency key must be scoped to a principal")
	}
	noKeyOne := mustSubmit(t, svc, "principal-a", "", firstRequest)
	noKeyTwo := mustSubmit(t, svc, "principal-a", "", firstRequest)
	if noKeyOne.ID == noKeyTwo.ID || noKeyOne.ID == first.ID {
		t.Fatal("empty idempotency keys must never deduplicate")
	}
	// A replay after cancellation still returns the original terminal job and
	// must not enqueue new work.
	if _, err := svc.Cancel(ctx, "principal-a", first.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	replayed := mustSubmit(t, svc, "principal-a", "key-1", firstRequest)
	if replayed.ID != first.ID || replayed.Status != domain.StatusCanceled {
		t.Fatalf("replay after cancel = %s/%s, want original canceled job", replayed.ID, replayed.Status)
	}

	listed, err := svc.List(ctx, "principal-a", domain.ListFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != 3 {
		t.Fatalf("principal-a job count = %d, want 3", len(listed))
	}
	for _, job := range listed {
		if job.PrincipalID != "principal-a" {
			t.Fatalf("List leaked principal %q", job.PrincipalID)
		}
	}
	records := recorder.snapshot()
	if countAudit(records, "automation.job.submit_replay") != 2 {
		t.Fatalf("replay audit count = %d, want 2", countAudit(records, "automation.job.submit_replay"))
	}
	if countAuditEffect(records, "automation.job.submit", "allow") != 4 {
		t.Fatalf("created submit audit count = %d, want 4 (a, b, no-key-1, no-key-2)", countAuditEffect(records, "automation.job.submit", "allow"))
	}
	if countAuditEffect(records, "automation.job.submit", "deny") != 4 {
		t.Fatalf("denied submit audit count = %d, want 4 conflicts", countAuditEffect(records, "automation.job.submit", "deny"))
	}
	if !hasAudit(records, "automation.job.submit", "deny") {
		t.Fatal("idempotency conflict was not audited as denied")
	}
}

func TestQuotaCountsAllQueuedAndRunningJobs(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{MaxActiveJobs: 1, Lease: time.Minute})
	ctx := context.Background()
	request := SubmitRequest{Name: "job", DSL: rawDSL(`[{"op":"set","var":"x","value":1}]`)}
	first := mustSubmit(t, svc, "principal-a", "", request)
	if _, err := svc.Submit(ctx, "principal-a", "", request); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("second submit error = %v, want ErrQuotaExceeded", err)
	}
	if !hasAudit(recorder.snapshot(), "automation.job.submit", "deny") {
		t.Fatal("quota rejection was not audited")
	}
	// Queued -> canceled frees the slot immediately.
	if _, err := svc.Cancel(ctx, "principal-a", first.ID); err != nil {
		t.Fatalf("Cancel queued: %v", err)
	}
	second := mustSubmit(t, svc, "principal-a", "", request)
	// A running job still consumes quota, even after a cancel request.
	claimed, ok, err := store.ClaimJob(ctx, "worker-test", time.Minute, clock.Now())
	if err != nil || !ok {
		t.Fatalf("ClaimJob: %v, %v", ok, err)
	}
	if claimed.ID != second.ID {
		t.Fatalf("claimed = %s, want %s", claimed.ID, second.ID)
	}
	if _, err := svc.Cancel(ctx, "principal-a", second.ID); err != nil {
		t.Fatalf("Cancel running: %v", err)
	}
	if _, err := svc.Submit(ctx, "principal-a", "", request); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("submit while running with cancel requested = %v, want ErrQuotaExceeded", err)
	}
	// Cancel requested + expired lease is still status running, so it keeps
	// consuming quota until worker recovery changes the status.
	clock.Advance(2 * time.Minute)
	if _, err := svc.Submit(ctx, "principal-a", "", request); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("submit with expired running lease = %v, want ErrQuotaExceeded", err)
	}
}

func TestQuotaIsPerPrincipal(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	svc := testService(clock, store, &auditRecorder{}, Options{MaxActiveJobs: 1})
	request := SubmitRequest{Name: "job", DSL: rawDSL(`[{"op":"set","var":"x","value":1}]`)}
	mustSubmit(t, svc, "principal-a", "", request)
	mustSubmit(t, svc, "principal-b", "", request)
	if _, err := svc.Submit(context.Background(), "principal-a", "", request); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("principal-a second submit = %v, want ErrQuotaExceeded", err)
	}
	if _, err := svc.Submit(context.Background(), "principal-b", "", request); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("principal-b second submit = %v, want ErrQuotaExceeded", err)
	}
}

func TestQuotaCountsRunningJobsAndTerminalRelease(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{MaxActiveJobs: 1})
	ctx := context.Background()
	request := SubmitRequest{Name: "job", DSL: rawDSL(`[{"op":"set","var":"x","value":1}]`), MaxAttempts: 1}
	first := mustSubmit(t, svc, "principal-a", "", request)
	claimed, ok, err := store.ClaimJob(ctx, "worker-a", time.Minute, clock.Now())
	if err != nil || !ok || claimed.ID != first.ID {
		t.Fatalf("ClaimJob: %s ok=%v err=%v", claimed.ID, ok, err)
	}
	if _, err := svc.Submit(ctx, "principal-a", "", request); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("submit while running = %v, want ErrQuotaExceeded", err)
	}
	if _, err := store.FinishJob(ctx, claimed.ID, "worker-a", claimed.Attempt, domain.StatusSucceeded, 100, json.RawMessage(`{}`), "", clock.Now()); err != nil {
		t.Fatalf("FinishJob: %v", err)
	}
	second := mustSubmit(t, svc, "principal-a", "", request)
	if second.ID == "" {
		t.Fatal("terminal job should release quota")
	}
	if _, err := svc.Cancel(ctx, "principal-a", second.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if _, err := svc.Submit(ctx, "principal-a", "", request); err != nil {
		t.Fatalf("canceled job should release quota: %v", err)
	}
}

func TestArithmeticConcatAssertAndAuditTrail(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{})
	dsl := `[
		{"op":"set","var":"x","value":{"input":"n"}},
		{"op":"add","var":"sum","left":{"var":"x"},"right":2.5},
		{"op":"sub","var":"diff","left":{"var":"sum"},"right":0.5},
		{"op":"mul","var":"prod","left":{"var":"diff"},"right":2},
		{"op":"div","var":"quot","left":{"var":"prod"},"right":4},
		{"op":"concat","var":"label","left":"hello ","right":{"input":"who"}},
		{"op":"set","var":"literal","value":"{{x}} {{not_interpolated}}"},
		{"op":"assert","left":{"input":"who"},"right":"world"},
		{"op":"assert","left":{"var":"quot"},"right":2.0,"equals":true}
	]`
	job := mustSubmit(t, svc, "principal-a", "", SubmitRequest{
		Name:  "arithmetic",
		DSL:   rawDSL(dsl),
		Input: map[string]json.RawMessage{"n": json.RawMessage(`2`), "who": json.RawMessage(`"world"`)},
	})
	processed, err := svc.RunWorkerOnce(context.Background(), WorkerOptions{WorkerID: "worker-a"})
	if err != nil || processed != 1 {
		t.Fatalf("RunWorkerOnce = %d, %v", processed, err)
	}
	got, err := svc.Get(context.Background(), "principal-a", job.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != domain.StatusSucceeded || got.Attempt != 1 || got.Progress != 100 || got.FinishedAt == nil || got.StartedAt == nil {
		t.Fatalf("finished job = %+v", got)
	}
	var result struct {
		Variables map[string]any `json:"variables"`
	}
	if err := json.Unmarshal(got.Result, &result); err != nil {
		t.Fatalf("decode result %s: %v", got.Result, err)
	}
	want := map[string]any{
		"x":       2.0,
		"sum":     4.5,
		"diff":    4.0,
		"prod":    8.0,
		"quot":    2.0,
		"label":   "hello world",
		"literal": "{{x}} {{not_interpolated}}",
	}
	for key, value := range want {
		if result.Variables[key] != value {
			t.Errorf("variable %s = %#v, want %#v", key, result.Variables[key], value)
		}
	}
	if len(got.Result) > domain.MaxResultBytes {
		t.Fatalf("result exceeds bound: %d", len(got.Result))
	}
	records := recorder.snapshot()
	if !hasAudit(records, "automation.job.started", "allow") {
		t.Error("missing started audit")
	}
	if countAudit(records, "automation.job.progress") != 9 {
		t.Errorf("progress audits = %d, want 9", countAudit(records, "automation.job.progress"))
	}
	if !hasAudit(records, "automation.job.succeeded", "allow") {
		t.Error("missing succeeded audit")
	}
	for _, record := range records {
		if record.PrincipalID != "principal-a" || record.ResourceKind != "automation_job" || record.ResourceID == "" && record.Action != "automation.job.submit" {
			t.Errorf("incomplete audit identity: %+v", record)
		}
		if record.Timestamp.IsZero() || record.ID == "" {
			t.Errorf("audit record is missing id/timestamp: %+v", record)
		}
	}
}

func TestAssertAndFailAreDeterministicAndNotRetried(t *testing.T) {
	cases := []struct {
		name         string
		dsl          string
		wantError    string
		wantProgress int
	}{
		{
			name:         "assert",
			dsl:          `[{"op":"set","var":"x","value":1},{"op":"assert","left":{"var":"x"},"right":2}]`,
			wantError:    "step 2 assertion failed",
			wantProgress: 50,
		},
		{
			name:         "fail",
			dsl:          `[{"op":"fail","value":"boom"}]`,
			wantError:    "boom",
			wantProgress: 0,
		},
		{
			name:         "fail default message",
			dsl:          `[{"op":"fail"}]`,
			wantError:    domain.DefaultFailMessage,
			wantProgress: 0,
		},
		{
			name:         "runtime type error",
			dsl:          `[{"op":"concat","var":"x","left":1,"right":2}]`,
			wantError:    "step 1 concat requires string operands",
			wantProgress: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := newTestClock()
			store := NewMemoryStore()
			recorder := &auditRecorder{}
			svc := testService(clock, store, recorder, Options{})
			job := mustSubmit(t, svc, "principal-a", "", SubmitRequest{Name: "deterministic", DSL: rawDSL(tc.dsl), MaxAttempts: 3})
			processed, err := svc.RunWorkerOnce(context.Background(), WorkerOptions{WorkerID: "worker-a", RetryBase: time.Millisecond, RetryCap: time.Millisecond})
			if err != nil || processed != 1 {
				t.Fatalf("RunWorkerOnce = %d, %v", processed, err)
			}
			got, err := svc.Get(context.Background(), "principal-a", job.ID)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got.Status != domain.StatusFailed || got.Attempt != 1 || got.Progress != tc.wantProgress || got.Error != tc.wantError || got.FinishedAt == nil {
				t.Fatalf("failed job = %+v, want error %q at progress %d", got, tc.wantError, tc.wantProgress)
			}
			if got.CancelRequested || got.WorkerID != "worker-a" {
				t.Fatalf("unexpected worker/cancel state: %+v", got)
			}
			clock.Advance(time.Hour)
			again, err := svc.RunWorkerOnce(context.Background(), WorkerOptions{WorkerID: "worker-b", RetryBase: time.Millisecond, RetryCap: time.Millisecond})
			if err != nil || again != 0 {
				t.Fatalf("deterministic failure was retried: processed=%d err=%v", again, err)
			}
			records := recorder.snapshot()
			if !hasAudit(records, "automation.job.failed", "error") {
				t.Error("failed job was not audited as an error")
			}
			if countAudit(records, "automation.job.retry") != 0 {
				t.Errorf("deterministic failure must not emit retry audit")
			}
		})
	}
}

func TestCancelRunningJobStopsAtCheckpoint(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{})
	ctx := context.Background()
	job := mustSubmit(t, svc, "principal-a", "", SubmitRequest{
		Name:        "waiting",
		DSL:         rawDSL(`[{"op":"set","var":"started","value":true},{"op":"wait","value":1000},{"op":"set","var":"done","value":true}]`),
		MaxAttempts: 1,
		TimeoutMS:   5000,
	})
	done := make(chan struct {
		processed int
		err       error
	}, 1)
	go func() {
		processed, err := svc.RunWorkerOnce(context.Background(), WorkerOptions{
			WorkerID:           "worker-a",
			CancelPollInterval: 5 * time.Millisecond,
		})
		done <- struct {
			processed int
			err       error
		}{processed, err}
	}()
	waitForStoredJob(t, store, job.ID, func(current domain.Job) bool {
		return current.Status == domain.StatusRunning && current.Progress >= 33
	})

	canceled, err := svc.Cancel(ctx, "principal-a", job.ID)
	if err != nil {
		t.Fatalf("Cancel running: %v", err)
	}
	if canceled.Status != domain.StatusRunning || !canceled.CancelRequested || canceled.FinishedAt != nil {
		t.Fatalf("running cancel must only request cancellation: %+v", canceled)
	}
	if !hasAudit(recorder.snapshot(), "automation.job.cancel_requested", "allow") {
		t.Fatal("running cancel request was not audited")
	}
	select {
	case result := <-done:
		if result.err != nil || result.processed != 1 {
			t.Fatalf("RunWorkerOnce = %d, %v", result.processed, result.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop for cancellation before the 1s wait elapsed")
	}
	got, err := svc.Get(ctx, "principal-a", job.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != domain.StatusCanceled || !got.CancelRequested || got.Progress != 33 || got.Error != "canceled by request" || got.FinishedAt == nil {
		t.Fatalf("canceled job = %+v", got)
	}
	if got.Result != nil {
		t.Fatalf("canceled job must not have a result: %s", got.Result)
	}
	if !hasAudit(recorder.snapshot(), "automation.job.canceled", "allow") {
		t.Fatal("worker cancellation was not audited")
	}
	// Canceling again returns the same terminal job without altering it.
	again, err := svc.Cancel(ctx, "principal-a", job.ID)
	if err != nil {
		t.Fatalf("Cancel again: %v", err)
	}
	if again.Status != domain.StatusCanceled || !again.FinishedAt.Equal(*got.FinishedAt) {
		t.Fatalf("second cancel changed terminal job: %+v", again)
	}
}

type timeoutOverrideStore struct {
	*MemoryStore
	attempt   int
	timeoutMS int64
}

func (s *timeoutOverrideStore) ClaimJob(ctx context.Context, workerID string, lease time.Duration, now time.Time) (domain.Job, bool, error) {
	job, ok, err := s.MemoryStore.ClaimJob(ctx, workerID, lease, now)
	if err == nil && ok && job.Attempt == s.attempt {
		// Test-only: widen the timeout on the retry so the same wait step can
		// succeed after an earlier timeout.
		job.TimeoutMS = s.timeoutMS
	}
	return job, ok, err
}

func TestTimeoutRetryBackoffThenSuccess(t *testing.T) {
	clock := newTestClock()
	baseStore := NewMemoryStore()
	store := &timeoutOverrideStore{MemoryStore: baseStore, attempt: 2, timeoutMS: 500}
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{})
	ctx := context.Background()
	job := mustSubmit(t, svc, "principal-a", "", SubmitRequest{
		Name:        "flaky timeout",
		DSL:         rawDSL(`[{"op":"wait","value":100},{"op":"set","var":"done","value":true}]`),
		MaxAttempts: 2,
		TimeoutMS:   30,
	})
	workerOptions := WorkerOptions{
		WorkerID:           "worker-a",
		CancelPollInterval: 2 * time.Millisecond,
		RetryBase:          250 * time.Millisecond,
		RetryCap:           30 * time.Second,
	}
	processed, err := svc.RunWorkerOnce(ctx, workerOptions)
	if err != nil || processed != 1 {
		t.Fatalf("first RunWorkerOnce = %d, %v", processed, err)
	}
	afterFirst, err := svc.Get(ctx, "principal-a", job.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if afterFirst.Status != domain.StatusQueued || afterFirst.Attempt != 1 || afterFirst.Progress != 0 || afterFirst.FinishedAt != nil {
		t.Fatalf("timed out job must be queued for retry: %+v", afterFirst)
	}
	if !strings.Contains(afterFirst.Error, "timed out after 30ms") {
		t.Fatalf("retry error = %q", afterFirst.Error)
	}
	if !afterFirst.AvailableAt.Equal(clock.Now().Add(250 * time.Millisecond)) {
		t.Fatalf("availableAt = %s, want now+250ms", afterFirst.AvailableAt)
	}
	if countAudit(recorder.snapshot(), "automation.job.retry") != 1 {
		t.Fatal("timeout retry was not audited")
	}
	// Not claimable before the backoff elapses.
	clock.Advance(249 * time.Millisecond)
	processed, err = svc.RunWorkerOnce(ctx, workerOptions)
	if err != nil || processed != 0 {
		t.Fatalf("early RunWorkerOnce = %d, %v; job must wait for available_at", processed, err)
	}
	clock.Advance(time.Millisecond)
	processed, err = svc.RunWorkerOnce(ctx, workerOptions)
	if err != nil || processed != 1 {
		t.Fatalf("second attempt RunWorkerOnce = %d, %v", processed, err)
	}
	finished, err := svc.Get(ctx, "principal-a", job.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if finished.Status != domain.StatusSucceeded || finished.Attempt != 2 || finished.Progress != 100 || finished.Error != "" || finished.FinishedAt == nil {
		t.Fatalf("job after retry = %+v", finished)
	}
	if !strings.Contains(string(finished.Result), `"done":true`) {
		t.Fatalf("retry result = %s", finished.Result)
	}
	records := recorder.snapshot()
	if countAudit(records, "automation.job.started") != 2 || countAudit(records, "automation.job.succeeded") != 1 {
		t.Fatalf("unexpected retry audit trail: %+v", records)
	}
}

func TestTimeoutExhaustionFailsJob(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{})
	ctx := context.Background()
	job := mustSubmit(t, svc, "principal-a", "", SubmitRequest{
		Name:        "always timeout",
		DSL:         rawDSL(`[{"op":"wait","value":100}]`),
		MaxAttempts: 2,
		TimeoutMS:   30,
	})
	options := WorkerOptions{WorkerID: "worker-a", CancelPollInterval: 2 * time.Millisecond, RetryBase: 100 * time.Millisecond, RetryCap: time.Second}
	if processed, err := svc.RunWorkerOnce(ctx, options); err != nil || processed != 1 {
		t.Fatalf("first RunWorkerOnce = %d, %v", processed, err)
	}
	first, _ := svc.Get(ctx, "principal-a", job.ID)
	if first.Status != domain.StatusQueued || first.Attempt != 1 {
		t.Fatalf("job after first timeout = %+v", first)
	}
	clock.Advance(100 * time.Millisecond)
	if processed, err := svc.RunWorkerOnce(ctx, options); err != nil || processed != 1 {
		t.Fatalf("second RunWorkerOnce = %d, %v", processed, err)
	}
	got, _ := svc.Get(ctx, "principal-a", job.ID)
	if got.Status != domain.StatusFailed || got.Attempt != 2 || !strings.Contains(got.Error, "attempts exhausted") || got.FinishedAt == nil || got.Progress != 0 {
		t.Fatalf("exhausted job = %+v", got)
	}
	records := recorder.snapshot()
	if countAudit(records, "automation.job.retry") != 1 || countAudit(records, "automation.job.failed") != 1 {
		t.Fatalf("unexpected timeout audit counts: retry=%d failed=%d", countAudit(records, "automation.job.retry"), countAudit(records, "automation.job.failed"))
	}
	clock.Advance(time.Hour)
	if processed, err := svc.RunWorkerOnce(ctx, options); err != nil || processed != 0 {
		t.Fatalf("exhausted job was retried again: %d, %v", processed, err)
	}
}

func TestLeaseRecoveryRetriesThenSucceeds(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{})
	ctx := context.Background()
	job := mustSubmit(t, svc, "principal-a", "", SubmitRequest{
		Name:        "crash recovery",
		DSL:         rawDSL(`[{"op":"set","var":"recovered","value":true}]`),
		MaxAttempts: 2,
		TimeoutMS:   1000,
	})
	claimed, ok, err := store.ClaimJob(ctx, "dead-worker", 40*time.Millisecond, clock.Now())
	if err != nil || !ok || claimed.ID != job.ID || claimed.Attempt != 1 {
		t.Fatalf("ClaimJob = %+v, %v, %v", claimed, ok, err)
	}
	clock.Advance(39 * time.Millisecond)
	if processed, err := svc.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "worker-b"}); err != nil || processed != 0 {
		t.Fatalf("before lease expiry RunWorkerOnce = %d, %v", processed, err)
	}
	stillRunning, _ := store.GetJob(ctx, job.ID)
	if stillRunning.Status != domain.StatusRunning {
		t.Fatalf("lease recovered too early: %+v", stillRunning)
	}
	clock.Advance(time.Millisecond)
	processed, err := svc.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "worker-b", Lease: 40 * time.Millisecond})
	if err != nil || processed != 1 {
		t.Fatalf("after lease expiry RunWorkerOnce = %d, %v", processed, err)
	}
	got, err := svc.Get(ctx, "principal-a", job.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != domain.StatusSucceeded || got.Attempt != 2 || got.WorkerID != "worker-b" || got.Progress != 100 || got.Error != "" {
		t.Fatalf("recovered job = %+v", got)
	}
	records := recorder.snapshot()
	if countAudit(records, "automation.job.lease_recovered") != 1 || !hasAudit(records, "automation.job.lease_recovered", "allow") {
		t.Fatalf("lease recovery audits = %d", countAudit(records, "automation.job.lease_recovered"))
	}
	if countAudit(records, "automation.job.started") != 1 || countAudit(records, "automation.job.succeeded") != 1 {
		t.Fatalf("unexpected recovered execution audits: %+v", records)
	}
}

func TestLeaseRecoveryFailsExhaustedJob(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{})
	ctx := context.Background()
	job := mustSubmit(t, svc, "principal-a", "", SubmitRequest{
		Name:        "crash final attempt",
		DSL:         rawDSL(`[{"op":"set","var":"x","value":1}]`),
		MaxAttempts: 1,
	})
	if _, ok, err := store.ClaimJob(ctx, "dead-worker", time.Second, clock.Now()); err != nil || !ok {
		t.Fatalf("ClaimJob: %v, %v", ok, err)
	}
	clock.Advance(time.Second)
	processed, err := svc.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "worker-b"})
	if err != nil || processed != 0 {
		t.Fatalf("RunWorkerOnce = %d, %v; expired job has no attempts left", processed, err)
	}
	got, _ := svc.Get(ctx, "principal-a", job.ID)
	if got.Status != domain.StatusFailed || got.Error != "lease expired; attempts exhausted" || got.FinishedAt == nil || got.WorkerID == "worker-b" {
		t.Fatalf("expired final attempt = %+v", got)
	}
	records := recorder.snapshot()
	if !hasAudit(records, "automation.job.lease_recovered", "error") {
		t.Fatalf("lease exhaustion was not audited as error: %+v", records)
	}
	if countAudit(records, "automation.job.started") != 0 {
		t.Fatal("expired final job must not be started again")
	}
}

func TestLeaseRecoveryHonorsCancellation(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{})
	ctx := context.Background()
	job := mustSubmit(t, svc, "principal-a", "", SubmitRequest{
		Name:        "cancel while worker is dead",
		DSL:         rawDSL(`[{"op":"wait","value":100}]`),
		MaxAttempts: 2,
	})
	claimed, ok, err := store.ClaimJob(ctx, "dead-worker", 50*time.Millisecond, clock.Now())
	if err != nil || !ok {
		t.Fatalf("ClaimJob: %v, %v", ok, err)
	}
	canceled, err := svc.Cancel(ctx, "principal-a", claimed.ID)
	if err != nil || !canceled.CancelRequested || canceled.Status != domain.StatusRunning {
		t.Fatalf("Cancel running = %+v, %v", canceled, err)
	}
	clock.Advance(50 * time.Millisecond)
	processed, err := svc.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "worker-b"})
	if err != nil || processed != 0 {
		t.Fatalf("RunWorkerOnce = %d, %v", processed, err)
	}
	got, _ := svc.Get(ctx, "principal-a", job.ID)
	if got.Status != domain.StatusCanceled || !got.CancelRequested || got.Error != "canceled by request after lease expiry" || got.FinishedAt == nil {
		t.Fatalf("expired canceled job = %+v", got)
	}
	records := recorder.snapshot()
	if countAudit(records, "automation.job.lease_recovered") != 1 {
		t.Fatalf("lease recovery audit = %d, want 1", countAudit(records, "automation.job.lease_recovered"))
	}
	for _, record := range records {
		if record.Action == "automation.job.lease_recovered" && record.After["recoveryAction"] != string(domain.RecoverCancel) {
			t.Fatalf("recovery action = %v, want cancel", record.After["recoveryAction"])
		}
	}
}

func TestWorkerShutdownLeavesJobForLeaseRecovery(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{})
	job := mustSubmit(t, svc, "principal-a", "", SubmitRequest{
		Name:        "worker shutdown",
		DSL:         rawDSL(`[{"op":"set","var":"started","value":true},{"op":"wait","value":100},{"op":"set","var":"done","value":true}]`),
		MaxAttempts: 2,
		TimeoutMS:   5000,
	})
	workerCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := svc.RunWorkerOnce(workerCtx, WorkerOptions{WorkerID: "worker-a", CancelPollInterval: 5 * time.Millisecond})
		done <- err
	}()
	waitForStoredJob(t, store, job.ID, func(current domain.Job) bool {
		return current.Status == domain.StatusRunning && current.Progress >= 33
	})
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunWorkerOnce after shutdown = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop after its context was canceled")
	}
	aborted, err := store.GetJob(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if aborted.Status != domain.StatusRunning || aborted.Attempt != 1 || aborted.CancelRequested || aborted.FinishedAt != nil {
		t.Fatalf("graceful worker shutdown must leave the job running for lease recovery: %+v", aborted)
	}
	if !hasAudit(recorder.snapshot(), "automation.job.interrupted", "error") {
		t.Fatal("worker shutdown was not audited")
	}
	clock.Advance(3 * time.Minute)
	processed, err := svc.RunWorkerOnce(context.Background(), WorkerOptions{WorkerID: "worker-b"})
	if err != nil || processed != 1 {
		t.Fatalf("recovery RunWorkerOnce = %d, %v", processed, err)
	}
	finished, _ := svc.Get(context.Background(), "principal-a", job.ID)
	if finished.Status != domain.StatusSucceeded || finished.Attempt != 2 || finished.WorkerID != "worker-b" {
		t.Fatalf("recovered job after shutdown = %+v", finished)
	}
	if !hasAudit(recorder.snapshot(), "automation.job.lease_recovered", "allow") {
		t.Fatal("shutdown recovery was not audited")
	}
}

func TestOwnershipIsolationAndListProjection(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{}
	svc := testService(clock, store, recorder, Options{})
	ctx := context.Background()
	request := SubmitRequest{Name: "secret", DSL: rawDSL(`[{"op":"set","var":"secret","value":"hidden"}]`)}
	older := mustSubmit(t, svc, "principal-a", "", request)
	clock.Advance(time.Second)
	newer := mustSubmit(t, svc, "principal-a", "", request)
	foreign := mustSubmit(t, svc, "principal-b", "", request)
	for i := 0; i < 3; i++ {
		if processed, err := svc.RunWorkerOnce(ctx, WorkerOptions{WorkerID: "worker-a"}); err != nil || processed != 1 {
			t.Fatalf("RunWorkerOnce = %d, %v", processed, err)
		}
	}

	if _, err := svc.Get(ctx, "principal-a", foreign.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("cross-principal Get error = %v, want ErrForbidden", err)
	}
	if _, err := svc.Cancel(ctx, "principal-a", foreign.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("cross-principal Cancel error = %v, want ErrForbidden", err)
	}
	stillOwned, _ := svc.Get(ctx, "principal-b", foreign.ID)
	if stillOwned.Status != domain.StatusSucceeded || stillOwned.CancelRequested {
		t.Fatalf("foreign cancel changed the job: %+v", stillOwned)
	}
	if !hasAudit(recorder.snapshot(), "automation.job.get", "deny") || !hasAudit(recorder.snapshot(), "automation.job.cancel", "deny") {
		t.Fatal("cross-principal attempts were not denied in audit")
	}
	if _, err := svc.Get(ctx, "principal-a", "does-not-exist"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing Get error = %v", err)
	}
	if _, err := svc.Cancel(ctx, "principal-a", "does-not-exist"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing Cancel error = %v", err)
	}

	listed, err := svc.List(ctx, "principal-a", domain.ListFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != 2 || listed[0].ID != newer.ID || listed[1].ID != older.ID {
		t.Fatalf("List = %+v, want newer then older", listed)
	}
	for _, job := range listed {
		if job.PrincipalID != "principal-a" {
			t.Fatalf("List leaked job %+v", job)
		}
		if job.DSL != nil || job.Input != nil || job.Result != nil {
			t.Fatalf("List leaked payload fields: %+v", job)
		}
	}
	// Get still returns the full execution payload.
	detail, err := svc.Get(ctx, "principal-a", older.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(detail.DSL) == 0 || len(detail.Result) == 0 || detail.RequestHash == "" {
		t.Fatalf("Get lost detail fields: %+v", detail)
	}
	page, err := svc.List(ctx, "principal-a", domain.ListFilter{Limit: 1, Offset: 1})
	if err != nil {
		t.Fatalf("paginated List: %v", err)
	}
	if len(page) != 1 || page[0].ID != older.ID {
		t.Fatalf("paginated List = %+v", page)
	}
	empty, err := svc.List(ctx, "principal-without-jobs", domain.ListFilter{})
	if err != nil {
		t.Fatalf("empty List: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty List = %#v, want non-nil empty slice", empty)
	}
	for _, filter := range []domain.ListFilter{{Status: "bogus"}, {Limit: -1}, {Limit: domain.MaxListLimit + 1}, {Offset: -1}} {
		if _, err := svc.List(ctx, "principal-a", filter); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("invalid filter %+v error = %v, want ErrInvalidInput", filter, err)
		}
	}
}

func TestAuditFailuresAreReportedWithoutLosingJobState(t *testing.T) {
	clock := newTestClock()
	store := NewMemoryStore()
	recorder := &auditRecorder{err: errors.New("audit down")}
	var reported []error
	var reportedMu sync.Mutex
	svc := testService(clock, store, recorder, Options{
		OnError: func(err error) {
			reportedMu.Lock()
			reported = append(reported, err)
			reportedMu.Unlock()
		},
	})
	job, err := svc.Submit(context.Background(), "principal-a", "", SubmitRequest{Name: "audit down", DSL: rawDSL(`[{"op":"set","var":"x","value":1}]`)})
	if err != nil {
		t.Fatalf("Submit should commit despite audit failure: %v", err)
	}
	if processed, err := svc.RunWorkerOnce(context.Background(), WorkerOptions{WorkerID: "worker-a"}); err != nil || processed != 1 {
		t.Fatalf("RunWorkerOnce = %d, %v", processed, err)
	}
	got, _ := svc.Get(context.Background(), "principal-a", job.ID)
	if got.Status != domain.StatusSucceeded {
		t.Fatalf("audit failure changed job state: %+v", got)
	}
	reportedMu.Lock()
	defer reportedMu.Unlock()
	if len(reported) == 0 {
		t.Fatal("audit failures were not reported through Options.OnError")
	}
}

func TestRetryDelayIsBounded(t *testing.T) {
	options := WorkerOptions{RetryBase: 250 * time.Millisecond, RetryCap: 30 * time.Second}
	want := []time.Duration{
		250 * time.Millisecond,
		500 * time.Millisecond,
		time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		30 * time.Second,
		30 * time.Second,
	}
	for i, expected := range want {
		if got := retryDelay(options, i+1); got != expected {
			t.Errorf("retryDelay(attempt=%d) = %s, want %s", i+1, got, expected)
		}
	}
	if got := retryDelay(WorkerOptions{RetryBase: time.Second, RetryCap: time.Millisecond}, 1); got != time.Second {
		t.Errorf("cap below base should clamp to base, got %s", got)
	}
	if got := retryDelay(WorkerOptions{}, 1); got != defaultRetryBase {
		t.Errorf("zero options default = %s, want %s", got, defaultRetryBase)
	}
}
