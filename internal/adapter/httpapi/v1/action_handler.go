package v1

import (
	"context"
	"errors"
	"net/http"
	"strings"

	appsaction "github.com/huzibaile/metaweave/internal/app/action"
	domainaction "github.com/huzibaile/metaweave/internal/domain/action"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
)

// ActionService 是受控业务动作的应用服务。
type ActionService interface {
	RegisterAction(ctx context.Context, a domainaction.Action, actor string) (*domainaction.Action, error)
	ListActions(ctx context.Context, resourceID string) ([]domainaction.Action, error)
	Execute(ctx context.Context, name, idempotencyKey, principalID string, input map[string]any) (*domainaction.Execution, error)
	ListUnpublished(ctx context.Context, limit int) ([]domainaction.Event, error)
	ListDeadLettered(ctx context.Context, limit int) ([]domainaction.Event, error)
	ReplayDeadLetter(ctx context.Context, id string) error
}

func (h *Handler) registerActionRoutes() {
	h.router.HandleFunc("POST /actions", h.registerAction)
	h.router.HandleFunc("GET /actions", h.listActions)
	h.router.HandleFunc("POST /actions/{name}/execute", h.executeAction)
	h.router.HandleFunc("GET /outbox", h.requireOperations(h.listOutbox))
	h.router.HandleFunc("GET /outbox/dead-letter", h.requireOperations(h.listDeadLettered))
	h.router.HandleFunc("POST /outbox/dead-letter/{id}/replay", h.requireOperations(h.replayDeadLetter))
}

func (h *Handler) registerAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		Kind        string `json:"kind"`
		ResourceID  string `json:"resourceId"`
		Permission  string `json:"permission"`
		Description string `json:"description"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	a := domainaction.Action{
		Name:        req.Name,
		Kind:        domainaction.Kind(req.Kind),
		ResourceID:  req.ResourceID,
		Permission:  req.Permission,
		Description: req.Description,
	}
	created, err := h.actions.RegisterAction(r.Context(), a, actor(r))
	if err != nil {
		mapActionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// listActions 返回动作定义，可用 resourceId 查询参数按资源过滤，
// 供前端在受控动作按钮与表单间建立映射。
func (h *Handler) listActions(w http.ResponseWriter, r *http.Request) {
	actions, err := h.actions.ListActions(r.Context(), r.URL.Query().Get("resourceId"))
	if err != nil {
		mapActionError(w, err)
		return
	}
	if actions == nil {
		actions = []domainaction.Action{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"actions": actions})
}

func (h *Handler) executeAction(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Input map[string]any `json:"input"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	idempotencyKey := r.Header.Get("Idempotency-Key")
	if strings.TrimSpace(idempotencyKey) == "" {
		writeError(w, http.StatusBadRequest, "invalid_input", "Idempotency-Key header is required")
		return
	}
	execution, err := h.actions.Execute(r.Context(), name, idempotencyKey, actor(r), req.Input)
	if err != nil {
		mapActionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, execution)
}

func (h *Handler) listOutbox(w http.ResponseWriter, r *http.Request) {
	events, err := h.actions.ListUnpublished(r.Context(), 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (h *Handler) listDeadLettered(w http.ResponseWriter, r *http.Request) {
	events, err := h.actions.ListDeadLettered(r.Context(), 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (h *Handler) replayDeadLetter(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "invalid_input", "event id is required")
		return
	}
	actorID := actor(r)
	if err := h.writeOpsAudit(r.Context(), domainaudit.Record{
		PrincipalID:  actorID,
		Action:       "outbox.replay",
		ResourceKind: "outbox",
		ResourceID:   id,
		Effect:       domainaudit.EffectAllow,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "audit_failed", "replay audit failed")
		return
	}
	if err := h.actions.ReplayDeadLetter(r.Context(), id); err != nil {
		mapActionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func mapActionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, appsaction.ErrActionNotFound):
		writeError(w, http.StatusNotFound, "not_found", "action not found")
	case errors.Is(err, appsaction.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "action not permitted")
	case errors.Is(err, appsaction.ErrAlreadyExists):
		writeError(w, http.StatusConflict, "already_exists", "action already exists")
	case errors.Is(err, appsaction.ErrIdempotencyConflict):
		writeError(w, http.StatusConflict, "idempotency_conflict", "an execution with this key is in progress or failed")
	case errors.Is(err, appsaction.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, appsaction.ErrNoPhysicalTable):
		writeError(w, http.StatusConflict, "not_published", "resource has no published physical table")
	case errors.Is(err, appsaction.ErrDeadLetterNotFound):
		writeError(w, http.StatusNotFound, "not_found", "dead letter event not found")
	case errors.Is(err, appsaction.ErrActionTimeout):
		writeError(w, http.StatusGatewayTimeout, "action_timeout", "action execution exceeded its deadline")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}
