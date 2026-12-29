package v1

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	appautomation "github.com/huzibaile/metaweave/internal/app/automation"
	domainautomation "github.com/huzibaile/metaweave/internal/domain/automation"
)

// AutomationService 是受控 DSL 异步 Job 的 HTTP 端口。实现由
// app/automation.Service 提供；这里使用接口是为了让 HTTP 层可单独测试，
// 也避免在 central wiring 尚未完成时要求 Handler 增加字段。
type AutomationService interface {
	Submit(ctx context.Context, principalID, idempotencyKey string, request appautomation.SubmitRequest) (*domainautomation.Job, error)
	Get(ctx context.Context, principalID, jobID string) (*domainautomation.Job, error)
	List(ctx context.Context, principalID string, filter domainautomation.ListFilter) ([]domainautomation.Job, error)
	Cancel(ctx context.Context, principalID, jobID string) (*domainautomation.Job, error)
}

// registerAutomationRoutes 注册 /api/v1 内的自动化 Job 路由。传入的 svc 为 nil
// 时保持已有路由不变，便于调用方在功能开关关闭时直接跳过接线。
//
// 本方法不读取或要求 Handler 上存在 automation 字段，因此不修改 handler.go
// 也能编译；集成时由 Handler 构造函数或装配代码调用。
func (h *Handler) registerAutomationRoutes(svc AutomationService) {
	if svc == nil {
		return
	}
	h.router.HandleFunc("POST /automation/jobs", func(w http.ResponseWriter, r *http.Request) {
		h.submitAutomationJob(w, r, svc)
	})
	h.router.HandleFunc("GET /automation/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		h.getAutomationJob(w, r, svc)
	})
	h.router.HandleFunc("POST /automation/jobs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		h.cancelAutomationJob(w, r, svc)
	})
	h.router.HandleFunc("GET /automation/jobs", func(w http.ResponseWriter, r *http.Request) {
		h.listAutomationJobs(w, r, svc)
	})
}

func (h *Handler) submitAutomationJob(w http.ResponseWriter, r *http.Request, svc AutomationService) {
	principalID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var request appautomation.SubmitRequest
	if !decodeAutomationRequest(w, r, &request) {
		return
	}
	job, err := svc.Submit(r.Context(), principalID, strings.TrimSpace(r.Header.Get("Idempotency-Key")), request)
	if err != nil {
		mapAutomationError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (h *Handler) getAutomationJob(w http.ResponseWriter, r *http.Request, svc AutomationService) {
	principalID, ok := requireActor(w, r)
	if !ok {
		return
	}
	job, err := svc.Get(r.Context(), principalID, r.PathValue("id"))
	if err != nil {
		mapAutomationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *Handler) cancelAutomationJob(w http.ResponseWriter, r *http.Request, svc AutomationService) {
	principalID, ok := requireActor(w, r)
	if !ok {
		return
	}
	job, err := svc.Cancel(r.Context(), principalID, r.PathValue("id"))
	if err != nil {
		mapAutomationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h *Handler) listAutomationJobs(w http.ResponseWriter, r *http.Request, svc AutomationService) {
	principalID, ok := requireActor(w, r)
	if !ok {
		return
	}
	filter, ok := parseAutomationListFilter(w, r)
	if !ok {
		return
	}
	jobs, err := svc.List(r.Context(), principalID, filter)
	if err != nil {
		mapAutomationError(w, err)
		return
	}
	if jobs == nil {
		jobs = []domainautomation.Job{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": jobs})
}

// decodeAutomationRequest 在现有 JSON 约定之上收紧入口：拒绝未知顶层字段、
// 多个 JSON 值和超限请求体。DSL 步骤内部的未知字段仍由领域静态校验拒绝。
func decodeAutomationRequest(w http.ResponseWriter, r *http.Request, dst any) bool {
	if !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusBadRequest, "invalid_input", "Content-Type must be application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
		return false
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_input", "request body must contain a single JSON object")
		return false
	}
	return true
}

func parseAutomationListFilter(w http.ResponseWriter, r *http.Request) (domainautomation.ListFilter, bool) {
	query := r.URL.Query()
	var filter domainautomation.ListFilter
	status, err := domainautomation.ParseStatus(query.Get("status"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return filter, false
	}
	filter.Status = status
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "limit must be an integer")
			return filter, false
		}
		filter.Limit = limit
	}
	if raw := query.Get("offset"); raw != "" {
		offset, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "offset must be an integer")
			return filter, false
		}
		filter.Offset = offset
	}
	normalized, err := filter.Normalize()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return filter, false
	}
	return normalized, true
}

func mapAutomationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domainautomation.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, domainautomation.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "automation job belongs to another principal")
	case errors.Is(err, domainautomation.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "automation job not found")
	case errors.Is(err, domainautomation.ErrIdempotencyConflict):
		writeError(w, http.StatusConflict, "idempotency_conflict", "idempotency key was already used with a different request")
	case errors.Is(err, domainautomation.ErrQuotaExceeded):
		writeError(w, http.StatusTooManyRequests, "quota_exceeded", "too many active automation jobs")
	default:
		// 数据库错误、租约错误等内部细节不暴露给客户端。
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}
