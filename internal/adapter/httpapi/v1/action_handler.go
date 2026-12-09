package v1

import (
	"context"
	"errors"
	"net/http"
	"strings"

	appsaction "metaweave/internal/app/action"
	domainaction "metaweave/internal/domain/action"
)

// ActionService is the application service for controlled business actions.
type ActionService interface {
	RegisterAction(ctx context.Context, a domainaction.Action, actor string) (*domainaction.Action, error)
	Execute(ctx context.Context, name, idempotencyKey, principalID string, input map[string]any) (*domainaction.Execution, error)
	ListUnpublished(ctx context.Context, limit int) ([]domainaction.Event, error)
}

func (h *Handler) registerActionRoutes() {
	h.router.HandleFunc("POST /actions", h.registerAction)
	h.router.HandleFunc("POST /actions/{name}/execute", h.executeAction)
	h.router.HandleFunc("GET /outbox", h.listOutbox)
}

func (h *Handler) registerAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		Kind        string `json:"kind"`
		ResourceID  string `json:"resourceId"`
		Permission  string `json:"permission"`
		Description string `json:"description"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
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

func (h *Handler) executeAction(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Input map[string]any `json:"input"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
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

func mapActionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, appsaction.ErrActionNotFound):
		writeError(w, http.StatusNotFound, "not_found", "action not found")
	case errors.Is(err, appsaction.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "action not permitted")
	case errors.Is(err, appsaction.ErrIdempotencyConflict):
		writeError(w, http.StatusConflict, "idempotency_conflict", "an execution with this key is in progress or failed")
	case errors.Is(err, appsaction.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, appsaction.ErrNoPhysicalTable):
		writeError(w, http.StatusConflict, "not_published", "resource has no published physical table")
	case errors.Is(err, appsaction.ErrActionTimeout):
		writeError(w, http.StatusGatewayTimeout, "action_timeout", "action execution exceeded its deadline")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}
