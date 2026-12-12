package v1

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	appswf "github.com/huzibaile/metaweave/internal/app/workflow"
	domainwf "github.com/huzibaile/metaweave/internal/domain/workflow"
)

// WorkflowService 是工作流操作的应用服务。
type WorkflowService interface {
	RegisterDefinition(ctx context.Context, def domainwf.Definition, actor string) (*domainwf.Definition, error)
	ListDefinitionsByResource(ctx context.Context, resourceID string) ([]domainwf.Definition, error)
	Start(ctx context.Context, workflowID, documentID, actor string) (*domainwf.Instance, error)
	Transition(ctx context.Context, instanceID, action, actor, idempotencyKey string) (*domainwf.Instance, *domainwf.History, error)
	GetInstance(ctx context.Context, instanceID string) (*domainwf.Instance, error)
	History(ctx context.Context, instanceID string) ([]domainwf.History, error)
}

func (h *Handler) registerWorkflowRoutes() {
	h.router.HandleFunc("POST /workflows", h.registerWorkflow)
	h.router.HandleFunc("GET /workflows", h.listWorkflows)
	h.router.HandleFunc("POST /workflows/{id}/instances", h.startWorkflow)
	h.router.HandleFunc("GET /workflows/instances/{id}", h.getWorkflowInstance)
	h.router.HandleFunc("GET /workflows/instances/{id}/history", h.listWorkflowHistory)
	h.router.HandleFunc("POST /workflows/instances/{id}/transitions", h.transitionWorkflow)
}

func (h *Handler) registerWorkflow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ResourceID   string                `json:"resourceId"`
		LogicalID    string                `json:"logicalId"`
		Name         string                `json:"name"`
		InitialState string                `json:"initialState"`
		States       []domainwf.State      `json:"states"`
		Transitions  []domainwf.Transition `json:"transitions"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	def, err := h.workflows.RegisterDefinition(r.Context(), domainwf.Definition{
		ResourceID:   req.ResourceID,
		LogicalID:    req.LogicalID,
		Name:         req.Name,
		InitialState: req.InitialState,
		States:       req.States,
		Transitions:  req.Transitions,
	}, actor(r))
	if err != nil {
		mapWorkflowError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, def)
}

func (h *Handler) listWorkflows(w http.ResponseWriter, r *http.Request) {
	resourceID := r.URL.Query().Get("resourceId")
	defs, err := h.workflows.ListDefinitionsByResource(r.Context(), resourceID)
	if err != nil {
		mapWorkflowError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflows": defs})
}

func (h *Handler) startWorkflow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DocumentID string `json:"documentId"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	a, ok := requireActor(w, r)
	if !ok {
		return
	}
	inst, err := h.workflows.Start(r.Context(), r.PathValue("id"), req.DocumentID, a)
	if err != nil {
		mapWorkflowError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, inst)
}

func (h *Handler) getWorkflowInstance(w http.ResponseWriter, r *http.Request) {
	inst, err := h.workflows.GetInstance(r.Context(), r.PathValue("id"))
	if err != nil {
		mapWorkflowError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inst)
}

func (h *Handler) listWorkflowHistory(w http.ResponseWriter, r *http.Request) {
	history, err := h.workflows.History(r.Context(), r.PathValue("id"))
	if err != nil {
		mapWorkflowError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": history})
}

func (h *Handler) transitionWorkflow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	a, ok := requireActor(w, r)
	if !ok {
		return
	}
	inst, history, err := h.workflows.Transition(r.Context(), r.PathValue("id"), req.Action, a, r.Header.Get("Idempotency-Key"))
	if err != nil {
		slog.Error("workflow transition failed", "instance", r.PathValue("id"), "action", req.Action, "actor", actor(r), "error", err)
		mapWorkflowError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"instance": inst, "history": history})
}

func mapWorkflowError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domainwf.ErrDefinitionNotFound), errors.Is(err, domainwf.ErrInstanceNotFound):
		writeError(w, http.StatusNotFound, "not_found", "workflow not found")
	case errors.Is(err, domainwf.ErrDefinitionExists):
		writeError(w, http.StatusConflict, "conflict", "workflow definition already exists")
	case errors.Is(err, domainwf.ErrInvalidTransition):
		writeError(w, http.StatusConflict, "invalid_transition", "transition not allowed from current state")
	case errors.Is(err, domainwf.ErrInstanceDisposed):
		writeError(w, http.StatusConflict, "instance_disposed", "workflow instance is disposed because the document is deleted")
	case errors.Is(err, domainwf.ErrConcurrentUpdate):
		writeError(w, http.StatusConflict, "version_conflict", "instance was updated concurrently")
	case errors.Is(err, appswf.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "transition forbidden")
	case errors.Is(err, appswf.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}
