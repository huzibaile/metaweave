package v1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appai "github.com/huzibaile/metaweave/internal/app/ai"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
)

type mockAIOpsService struct {
	enqueuedKey   string
	enqueuedActor string
	enqueuedInput map[string]any
	job           *domainai.AsyncJob
	getErr        error
	jobs          []domainai.AsyncJob
	counts        map[domainai.JobStatus]int
	listFilter    domainai.JobFilter
	recordedRun   *domainai.EvalRun
	recordErr     error
	runs          []domainai.EvalRun
	dashboard     *appai.EvalDashboard
	dashboardDays int
	dashboardName string
}

func (m *mockAIOpsService) Enqueue(_ context.Context, name, idempotencyKey, principalID string, input map[string]any, _ bool) (*domainai.AsyncJob, error) {
	m.enqueuedKey = idempotencyKey
	m.enqueuedActor = principalID
	m.enqueuedInput = input
	if m.job != nil {
		return m.job, nil
	}
	return &domainai.AsyncJob{ID: "job-1", ActionName: name, Status: domainai.JobQueued}, nil
}

func (m *mockAIOpsService) GetJob(_ context.Context, _, _ string) (*domainai.AsyncJob, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	return &domainai.AsyncJob{ID: "job-1", Status: domainai.JobRunning}, nil
}

func (m *mockAIOpsService) ListJobs(_ context.Context, filter domainai.JobFilter) ([]domainai.AsyncJob, error) {
	m.listFilter = filter
	return m.jobs, nil
}

func (m *mockAIOpsService) JobCounts(_ context.Context) (map[domainai.JobStatus]int, error) {
	return m.counts, nil
}

func (m *mockAIOpsService) RecordEvalRun(_ context.Context, run *domainai.EvalRun) (*domainai.EvalRun, error) {
	if m.recordErr != nil {
		return nil, m.recordErr
	}
	m.recordedRun = run
	copied := *run
	copied.ID = "run-1"
	copied.PassRate = 0.5
	return &copied, nil
}

func (m *mockAIOpsService) ListEvalRuns(_ context.Context, _ domainai.EvalRunFilter) ([]domainai.EvalRun, error) {
	return m.runs, nil
}

func (m *mockAIOpsService) EvalDashboard(_ context.Context, suite string, days int) (*appai.EvalDashboard, error) {
	m.dashboardName = suite
	m.dashboardDays = days
	if m.dashboard != nil {
		return m.dashboard, nil
	}
	return &appai.EvalDashboard{Suite: suite}, nil
}

func TestEnqueueAIJobReturnsAcceptedJobAndPassesKey(t *testing.T) {
	mock := &mockAIOpsService{}
	handler := NewHandler(Services{AIOps: mock})
	req := httptest.NewRequest(http.MethodPost, "/ai/actions/ticket.classify/enqueue", strings.NewReader(`{"input":{"text":"x"},"confirmed":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", testActorID)
	req.Header.Set("Idempotency-Key", "  async-key  ")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if mock.enqueuedKey != "async-key" || mock.enqueuedActor != testActorID || mock.enqueuedInput["text"] != "x" {
		t.Fatalf("unexpected enqueue args: %+v", mock)
	}
	var job domainai.AsyncJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil || job.ID != "job-1" {
		t.Fatalf("decode job=%+v err=%v", job, err)
	}
}

func TestGetAIJobMapsOwnershipErrorsAndListRequiresOperationsToken(t *testing.T) {
	mock := &mockAIOpsService{getErr: domainai.ErrForbidden}
	handler := NewHandler(Services{AIOps: mock}, WithOperationsToken(testOperationsToken))
	req := httptest.NewRequest(http.MethodGet, "/ai/jobs/job-1", nil)
	req.Header.Set("X-Actor-ID", testActorID)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("other principal should get 403, got %d: %s", rec.Code, rec.Body.String())
	}

	mock.getErr = domainai.ErrJobNotFound
	req = httptest.NewRequest(http.MethodGet, "/ai/jobs/missing", nil)
	req.Header.Set("X-Actor-ID", testActorID)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "ai_job_not_found") {
		t.Fatalf("missing job should get 404, got %d: %s", rec.Code, rec.Body.String())
	}

	// 运维列表接口未带令牌必须拒绝，不能泄露他人任务。
	req = httptest.NewRequest(http.MethodGet, "/ai/jobs?status=queued", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("ops list without token should get 403, got %d", rec.Code)
	}

	mock.jobs = []domainai.AsyncJob{{ID: "job-1", Status: domainai.JobQueued}}
	mock.counts = map[domainai.JobStatus]int{domainai.JobQueued: 1}
	req = httptest.NewRequest(http.MethodGet, "/ai/jobs?status=queued&action=ticket.classify&limit=5", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ops list status=%d body=%s", rec.Code, rec.Body.String())
	}
	if mock.listFilter.Status != domainai.JobQueued || mock.listFilter.ActionName != "ticket.classify" || mock.listFilter.Limit != 5 {
		t.Fatalf("filter not forwarded: %+v", mock.listFilter)
	}
	var body struct {
		Jobs   []domainai.AsyncJob        `json:"jobs"`
		Counts map[domainai.JobStatus]int `json:"counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Jobs) != 1 || body.Counts[domainai.JobQueued] != 1 {
		t.Fatalf("unexpected list body=%s err=%v", rec.Body.String(), err)
	}
	for _, status := range []domainai.JobStatus{domainai.JobQueued, domainai.JobRunning, domainai.JobSucceeded, domainai.JobFailed} {
		if _, ok := body.Counts[status]; !ok {
			t.Fatalf("counts contract missing %q: %s", status, rec.Body.String())
		}
	}
	req = httptest.NewRequest(http.MethodGet, "/ai/jobs?status=bogus", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown status should be 400, got %d", rec.Code)
	}
}

func TestRecordEvalRunRequiresOperationsTokenAndValidates(t *testing.T) {
	mock := &mockAIOpsService{}
	handler := NewHandler(Services{AIOps: mock}, WithOperationsToken(testOperationsToken))
	payload := `{"suite":"ticket","capability":"classification","version":"v1","startedAt":"2026-12-19T10:00:00Z","total":2,"passed":1,"failed":1,"avgLatencyMs":100,"inputTokens":100,"outputTokens":20,"costMicroUsd":18,"report":{"cases":2}}`
	req := httptest.NewRequest(http.MethodPost, "/ai/eval-runs", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("record without token should get 403, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/ai/eval-runs", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("record status=%d body=%s", rec.Code, rec.Body.String())
	}
	if mock.recordedRun == nil || mock.recordedRun.Suite != "ticket" || mock.recordedRun.Version != "v1" || mock.recordedRun.AvgLatencyMs != 100 || mock.recordedRun.CostMicroUSD != 18 {
		t.Fatalf("unexpected recorded run: %+v", mock.recordedRun)
	}
	if mock.recordedRun.StartedAt.Format(time.RFC3339) != "2026-12-19T10:00:00Z" || string(mock.recordedRun.Report) != `{"cases":2}` {
		t.Fatalf("startedAt/report mismatch: %+v report=%s", mock.recordedRun.StartedAt, mock.recordedRun.Report)
	}

	mock.recordErr = domainai.ErrInvalidInput
	req = httptest.NewRequest(http.MethodPost, "/ai/eval-runs", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_input") {
		t.Fatalf("invalid record should map to 400, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/ai/eval-runs", strings.NewReader(`{"suite":"s","startedAt":"not-a-date"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad timestamp should be 400, got %d", rec.Code)
	}
}

func TestEvalDashboardAndRunsRequireOperationsToken(t *testing.T) {
	mock := &mockAIOpsService{dashboard: &appai.EvalDashboard{Suite: "ticket", Points: []domainai.EvalTrendPoint{{Day: "2026-12-19", Runs: 2}}, Versions: []domainai.EvalVersionSummary{{Version: "v1", PassRate: 1}}}}
	handler := NewHandler(Services{AIOps: mock}, WithOperationsToken(testOperationsToken))
	req := httptest.NewRequest(http.MethodGet, "/ai/eval-dashboard?suite=ticket&days=7", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("dashboard without token should get 403, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/ai/eval-runs", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"runs":[]`) {
		t.Fatalf("empty runs should serialize as [], got %d: %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/ai/eval-runs?days=0", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid days should be 400, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/ai/eval-dashboard?suite=ticket&days=7", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard status=%d body=%s", rec.Code, rec.Body.String())
	}
	if mock.dashboardName != "ticket" || mock.dashboardDays != 7 || !strings.Contains(rec.Body.String(), `"passRate":1`) {
		t.Fatalf("unexpected dashboard response: %s args=%s/%d", rec.Body.String(), mock.dashboardName, mock.dashboardDays)
	}
}

// 浏览器运维页同时携带登录 Bearer 令牌与显式 X-Operations-Token：
// 显式运维令牌必须优先，不能被用户 JWT 覆盖而导致 403。
func TestOperationsGuardPrefersExplicitHeaderOverUserBearer(t *testing.T) {
	mock := &mockAIOpsService{jobs: []domainai.AsyncJob{}}
	handler := NewHandler(Services{AIOps: mock}, WithOperationsToken(testOperationsToken))
	req := httptest.NewRequest(http.MethodGet, "/ai/jobs", nil)
	req.Header.Set("Authorization", "Bearer user-session-jwt")
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("explicit operations header should win over user bearer, got %d: %s", rec.Code, rec.Body.String())
	}
}

// 评测留存是写路径：审计记录写入失败时必须拒绝落库（fail-closed）。
type failingOpsAudit struct{}

func (failingOpsAudit) Write(context.Context, domainaudit.Record) error { return errAuditDown }

var errAuditDown = errors.New("audit store down")

func TestRecordEvalRunFailsClosedWhenAuditUnavailable(t *testing.T) {
	mock := &mockAIOpsService{}
	handler := NewHandler(Services{AIOps: mock, OpsAudit: failingOpsAudit{}}, WithOperationsToken(testOperationsToken))
	req := httptest.NewRequest(http.MethodPost, "/ai/eval-runs", strings.NewReader(`{"suite":"s","version":"v1","total":1,"passed":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Operations-Token", testOperationsToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "audit_failed") {
		t.Fatalf("expected 500 audit_failed, got %d: %s", rec.Code, rec.Body.String())
	}
	if mock.recordedRun != nil {
		t.Fatal("eval run must not be persisted when audit is unavailable")
	}
}
