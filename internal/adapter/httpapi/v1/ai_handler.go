package v1

import (
	"context"
	"errors"
	"net/http"
	"strings"

	appai "github.com/huzibaile/metaweave/internal/app/ai"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
)

// AIService 是受控 AI 动作的应用服务。
type AIService interface {
	RegisterAction(ctx context.Context, definition domainai.Definition, actor string) (*domainai.Definition, error)
	GetAction(ctx context.Context, name string) (*domainai.Definition, error)
	ListActions(ctx context.Context, limit int) ([]domainai.Definition, error)
	Invoke(ctx context.Context, name, idempotencyKey, principalID string, input map[string]any, confirmed bool) (*domainai.Invocation, error)
	GetInvocation(ctx context.Context, invocationID string) (*domainai.Invocation, error)
}

func (h *Handler) registerAIRoutes() {
	h.router.HandleFunc("POST /ai/actions", h.registerAIAction)
	h.router.HandleFunc("GET /ai/actions", h.listAIActions)
	h.router.HandleFunc("GET /ai/actions/{name}", h.getAIAction)
	h.router.HandleFunc("POST /ai/actions/{name}/invoke", h.invokeAIAction)
	h.router.HandleFunc("GET /ai/invocations/{id}", h.getAIInvocation)
}

type registerAIActionRequest struct {
	Name                 string         `json:"name"`
	Description          string         `json:"description"`
	PackageID            string         `json:"packageId"`
	PromptVersion        string         `json:"promptVersion"`
	PromptTemplate       string         `json:"promptTemplate"`
	Capability           string         `json:"capability"`
	InputSchema          map[string]any `json:"inputSchema"`
	OutputSchema         map[string]any `json:"outputSchema"`
	Tools                []string       `json:"tools"`
	Permission           string         `json:"permission"`
	ResourceID           string         `json:"resourceId"`
	DataClassification   string         `json:"dataClassification"`
	RequiresConfirmation bool           `json:"requiresConfirmation"`
	MaxContextTokens     int            `json:"maxContextTokens"`
	TimeoutMillis        int            `json:"timeoutMillis"`
	MaxRetries           *int           `json:"maxRetries"`
	QuotaPerMinute       int            `json:"quotaPerMinute"`
	Fallback             string         `json:"fallback"`
	Enabled              *bool          `json:"enabled"`
}

func (h *Handler) registerAIAction(w http.ResponseWriter, r *http.Request) {
	if !h.requireAI(w) {
		return
	}
	if _, ok := requireActor(w, r); !ok {
		return
	}
	var req registerAIActionRequest
	if !decodeOrFail(w, r, &req) {
		return
	}
	retries := 1
	if req.MaxRetries != nil {
		retries = *req.MaxRetries
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	definition := domainai.Definition{
		Name:                 req.Name,
		Description:          req.Description,
		PackageID:            req.PackageID,
		PromptVersion:        req.PromptVersion,
		PromptTemplate:       req.PromptTemplate,
		Capability:           req.Capability,
		InputSchema:          req.InputSchema,
		OutputSchema:         req.OutputSchema,
		Tools:                req.Tools,
		Permission:           req.Permission,
		ResourceID:           req.ResourceID,
		DataClassification:   domainai.DataClassification(req.DataClassification),
		RequiresConfirmation: req.RequiresConfirmation,
		MaxContextTokens:     req.MaxContextTokens,
		TimeoutMillis:        req.TimeoutMillis,
		MaxRetries:           retries,
		QuotaPerMinute:       req.QuotaPerMinute,
		Fallback:             req.Fallback,
		Enabled:              enabled,
	}
	created, err := h.ai.RegisterAction(r.Context(), definition, actor(r))
	if err != nil {
		mapAIError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) listAIActions(w http.ResponseWriter, r *http.Request) {
	if !h.requireAI(w) {
		return
	}
	actions, err := h.ai.ListActions(r.Context(), 100)
	if err != nil {
		mapAIError(w, err)
		return
	}
	if actions == nil {
		actions = []domainai.Definition{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"actions": actions})
}

func (h *Handler) getAIAction(w http.ResponseWriter, r *http.Request) {
	if !h.requireAI(w) {
		return
	}
	definition, err := h.ai.GetAction(r.Context(), r.PathValue("name"))
	if err != nil {
		mapAIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, definition)
}

func (h *Handler) invokeAIAction(w http.ResponseWriter, r *http.Request) {
	if !h.requireAI(w) {
		return
	}
	principal, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req struct {
		Input     map[string]any `json:"input"`
		Confirmed bool           `json:"confirmed"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	invocation, err := h.ai.Invoke(r.Context(), r.PathValue("name"), idempotencyKey, principal, req.Input, req.Confirmed)
	if err != nil {
		mapAIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, invocation)
}

func (h *Handler) getAIInvocation(w http.ResponseWriter, r *http.Request) {
	if !h.requireAI(w) {
		return
	}
	invocation, err := h.ai.GetInvocation(r.Context(), r.PathValue("id"))
	if err != nil {
		mapAIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, invocation)
}

func (h *Handler) requireAI(w http.ResponseWriter) bool {
	if h.ai == nil {
		writeError(w, http.StatusServiceUnavailable, "ai_unavailable", "AI gateway is not configured")
		return false
	}
	return true
}

func mapAIError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domainai.ErrNotFound):
		writeError(w, http.StatusNotFound, "ai_action_not_found", "ai action not found")
	case errors.Is(err, domainai.ErrInvocationNotFound):
		writeError(w, http.StatusNotFound, "ai_invocation_not_found", "ai invocation not found")
	case errors.Is(err, domainai.ErrJobNotFound):
		writeError(w, http.StatusNotFound, "ai_job_not_found", "ai async job not found")
	case errors.Is(err, appai.ErrOperationsUnavailable):
		writeError(w, http.StatusServiceUnavailable, "ai_operations_unavailable", "ai operations storage is not configured")
	case errors.Is(err, domainai.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "ai action not permitted")
	case errors.Is(err, domainai.ErrDisabled):
		writeError(w, http.StatusConflict, "ai_action_disabled", "ai action is disabled")
	case errors.Is(err, domainai.ErrAlreadyExists):
		writeError(w, http.StatusConflict, "already_exists", "ai action already exists")
	case errors.Is(err, domainai.ErrQuotaExceeded):
		writeError(w, http.StatusTooManyRequests, "quota_exceeded", "ai action quota exceeded")
	case errors.Is(err, domainai.ErrConfirmationRequired):
		writeError(w, http.StatusConflict, "confirmation_required", "ai action requires human confirmation")
	case errors.Is(err, domainai.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, domainai.ErrIdempotencyConflict):
		writeError(w, http.StatusConflict, "idempotency_conflict", "an invocation with this key already exists")
	case errors.Is(err, domainai.ErrOutputInvalid), errors.Is(err, domainai.ErrInvalidResponse):
		writeError(w, http.StatusBadGateway, "ai_output_invalid", "model output failed schema validation")
	case errors.Is(err, domainai.ErrTimeout):
		writeError(w, http.StatusGatewayTimeout, "ai_timeout", "ai provider timed out")
	case errors.Is(err, domainai.ErrNoRoute), errors.Is(err, domainai.ErrUnavailable), errors.Is(err, domainai.ErrRateLimited):
		writeError(w, http.StatusServiceUnavailable, "ai_unavailable", "no ai provider available")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}
