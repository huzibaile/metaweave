package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	appai "github.com/huzibaile/metaweave/internal/app/ai"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
)

// AIOpsService 是 AI 异步任务与离线评测运维的应用服务（DEF-049）。
type AIOpsService interface {
	Enqueue(ctx context.Context, name, idempotencyKey, principalID string, input map[string]any, confirmed bool) (*domainai.AsyncJob, error)
	GetJob(ctx context.Context, jobID, principalID string) (*domainai.AsyncJob, error)
	ListJobs(ctx context.Context, filter domainai.JobFilter) ([]domainai.AsyncJob, error)
	JobCounts(ctx context.Context) (map[domainai.JobStatus]int, error)
	RecordEvalRun(ctx context.Context, run *domainai.EvalRun) (*domainai.EvalRun, error)
	ListEvalRuns(ctx context.Context, filter domainai.EvalRunFilter) ([]domainai.EvalRun, error)
	EvalDashboard(ctx context.Context, suite string, days int) (*appai.EvalDashboard, error)
}

func (h *Handler) registerAIOpsRoutes() {
	if h.aiOps == nil {
		return
	}
	h.router.HandleFunc("POST /ai/actions/{name}/enqueue", h.enqueueAIJob)
	h.router.HandleFunc("GET /ai/jobs/{id}", h.getAIJob)
	h.handleOperations("GET /ai/jobs", h.listAIJobs)
	h.handleOperations("POST /ai/eval-runs", h.recordAIEvalRun)
	h.handleOperations("GET /ai/eval-runs", h.listAIEvalRuns)
	h.handleOperations("GET /ai/eval-dashboard", h.getAIEvalDashboard)
}

// enqueueAIEnvelope 是入队请求体。
type enqueueAIEnvelope struct {
	Input     map[string]any `json:"input"`
	Confirmed bool           `json:"confirmed"`
}

func (h *Handler) enqueueAIJob(w http.ResponseWriter, r *http.Request) {
	principal, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req enqueueAIEnvelope
	if !decodeOrFail(w, r, &req) {
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	job, err := h.aiOps.Enqueue(r.Context(), r.PathValue("name"), idempotencyKey, principal, req.Input, req.Confirmed)
	if err != nil {
		mapAIError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (h *Handler) getAIJob(w http.ResponseWriter, r *http.Request) {
	principal, ok := requireActor(w, r)
	if !ok {
		return
	}
	job, err := h.aiOps.GetJob(r.Context(), r.PathValue("id"), principal)
	if err != nil {
		mapAIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *Handler) listAIJobs(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != string(domainai.JobQueued) && status != string(domainai.JobRunning) &&
		status != string(domainai.JobSucceeded) && status != string(domainai.JobFailed) {
		writeError(w, http.StatusBadRequest, "invalid_status", "unknown ai job status")
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be a positive integer")
			return
		}
		limit = parsed
	}
	filter := domainai.JobFilter{
		Status:     domainai.JobStatus(status),
		ActionName: strings.TrimSpace(r.URL.Query().Get("action")),
		Limit:      limit,
	}
	jobs, err := h.aiOps.ListJobs(r.Context(), filter)
	if err != nil {
		mapAIError(w, err)
		return
	}
	counts, err := h.aiOps.JobCounts(r.Context())
	if err != nil {
		mapAIError(w, err)
		return
	}
	if jobs == nil {
		jobs = []domainai.AsyncJob{}
	}
	// 运维契约固定返回四种状态计数（含 0），避免前端/脚本对缺键做兼容。
	normalizedCounts := map[domainai.JobStatus]int{
		domainai.JobQueued:    counts[domainai.JobQueued],
		domainai.JobRunning:   counts[domainai.JobRunning],
		domainai.JobSucceeded: counts[domainai.JobSucceeded],
		domainai.JobFailed:    counts[domainai.JobFailed],
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs, "counts": normalizedCounts})
}

type recordEvalRunRequest struct {
	Suite        string          `json:"suite"`
	Capability   string          `json:"capability"`
	Version      string          `json:"version"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	StartedAt    string          `json:"startedAt"`
	Total        int             `json:"total"`
	Passed       int             `json:"passed"`
	Failed       int             `json:"failed"`
	AvgLatencyMs int64           `json:"avgLatencyMs"`
	InputTokens  int64           `json:"inputTokens"`
	OutputTokens int64           `json:"outputTokens"`
	CostMicroUSD int64           `json:"costMicroUsd"`
	Report       json.RawMessage `json:"report"`
}

func (h *Handler) recordAIEvalRun(w http.ResponseWriter, r *http.Request) {
	var req recordEvalRunRequest
	if !decodeOrFail(w, r, &req) {
		return
	}
	started := time.Now().UTC()
	if strings.TrimSpace(req.StartedAt) != "" {
		parsed, err := time.Parse(time.RFC3339, req.StartedAt)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_started_at", "startedAt must be RFC3339")
			return
		}
		started = parsed
	}
	run := &domainai.EvalRun{
		Suite:        strings.TrimSpace(req.Suite),
		Capability:   strings.TrimSpace(req.Capability),
		Version:      strings.TrimSpace(req.Version),
		Provider:     req.Provider,
		Model:        req.Model,
		StartedAt:    started,
		Total:        req.Total,
		Passed:       req.Passed,
		Failed:       req.Failed,
		AvgLatencyMs: req.AvgLatencyMs,
		InputTokens:  req.InputTokens,
		OutputTokens: req.OutputTokens,
		CostMicroUSD: req.CostMicroUSD,
		Report:       req.Report,
	}
	actorID := actor(r)
	if err := h.writeOpsAudit(r.Context(), domainaudit.Record{
		PrincipalID:  actorID,
		Action:       "ai.eval.record.requested",
		ResourceKind: "system",
		Effect:       domainaudit.EffectAllow,
		After: map[string]any{
			"suite": run.Suite, "capability": run.Capability, "version": run.Version,
			"total": run.Total, "passed": run.Passed, "failed": run.Failed,
		},
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "audit_failed", "evaluation audit failed")
		return
	}
	created, err := h.aiOps.RecordEvalRun(r.Context(), run)
	if err != nil {
		_ = h.writeOpsAudit(r.Context(), domainaudit.Record{
			PrincipalID: actorID, Action: "ai.eval.record", ResourceKind: "system",
			Effect: domainaudit.EffectError, Severity: domainaudit.SeverityError,
			After: map[string]any{"suite": run.Suite, "version": run.Version, "error": err.Error()},
		})
		mapAIError(w, err)
		return
	}
	_ = h.writeOpsAudit(r.Context(), domainaudit.Record{
		PrincipalID:  actorID,
		Action:       "ai.eval.record",
		ResourceKind: "system",
		ResourceID:   created.ID,
		Effect:       domainaudit.EffectAllow,
		After: map[string]any{
			"suite": created.Suite, "version": created.Version,
			"total": created.Total, "passed": created.Passed,
			"avg_latency_ms": created.AvgLatencyMs, "cost_micro_usd": created.CostMicroUSD,
		},
	})
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) listAIEvalRuns(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	days := 30
	if raw := query.Get("days"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 365 {
			writeError(w, http.StatusBadRequest, "invalid_days", "days must be between 1 and 365")
			return
		}
		days = parsed
	}
	filter := domainai.EvalRunFilter{
		Suite:      strings.TrimSpace(query.Get("suite")),
		Version:    strings.TrimSpace(query.Get("version")),
		Capability: strings.TrimSpace(query.Get("capability")),
		Since:      time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour),
		Limit:      200,
	}
	runs, err := h.aiOps.ListEvalRuns(r.Context(), filter)
	if err != nil {
		mapAIError(w, err)
		return
	}
	if runs == nil {
		runs = []domainai.EvalRun{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (h *Handler) getAIEvalDashboard(w http.ResponseWriter, r *http.Request) {
	days := 30
	if raw := r.URL.Query().Get("days"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 365 {
			writeError(w, http.StatusBadRequest, "invalid_days", "days must be between 1 and 365")
			return
		}
		days = parsed
	}
	report, err := h.aiOps.EvalDashboard(r.Context(), strings.TrimSpace(r.URL.Query().Get("suite")), days)
	if err != nil {
		mapAIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}
