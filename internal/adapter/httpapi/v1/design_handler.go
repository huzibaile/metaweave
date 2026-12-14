package v1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
)

// AIDesignService 是设计态 AI 草案服务的最小接口。
type AIDesignService interface {
	GenerateDraft(ctx context.Context, namespace, prompt, actor string) (*domainai.DesignDraft, error)
	GetDraft(ctx context.Context, id string) (*domainai.DesignDraft, error)
	DecideDraft(ctx context.Context, draftID, actor string, approve bool, comment, expectedHash string) (*domainai.DesignDraft, error)
	ApplyDraft(ctx context.Context, draftID, actor string) (*domainai.DesignDraft, error)
}

func (h *Handler) registerAIDesignRoutes() {
	h.router.HandleFunc("POST /ai/design-drafts", h.generateAIDesignDraft)
	h.router.HandleFunc("GET /ai/design-drafts/{id}", h.getAIDesignDraft)
	h.router.HandleFunc("POST /ai/design-drafts/{id}/decision", h.decideAIDesignDraft)
	h.router.HandleFunc("POST /ai/design-drafts/{id}/apply", h.applyAIDesignDraft)
}

type generateAIDesignDraftRequest struct {
	Namespace string `json:"namespace"`
	Prompt    string `json:"prompt"`
}

type decideAIDesignDraftRequest struct {
	Approve      *bool  `json:"approve"`
	Comment      string `json:"comment"`
	ProposalHash string `json:"proposalHash"`
}

func (h *Handler) requireAIDesign(w http.ResponseWriter) bool {
	if h.aiDesign == nil {
		writeError(w, http.StatusServiceUnavailable, "ai_design_unavailable", "AI design service is not configured")
		return false
	}
	return true
}

func (h *Handler) generateAIDesignDraft(w http.ResponseWriter, r *http.Request) {
	if !h.requireAIDesign(w) {
		return
	}
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req generateAIDesignDraftRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		return
	}
	draft, err := h.aiDesign.GenerateDraft(r.Context(), req.Namespace, req.Prompt, actorID)
	if err != nil {
		mapAIDesignError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, draft)
}

func (h *Handler) getAIDesignDraft(w http.ResponseWriter, r *http.Request) {
	if !h.requireAIDesign(w) {
		return
	}
	draft, err := h.aiDesign.GetDraft(r.Context(), r.PathValue("id"))
	if err != nil {
		mapAIDesignError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, draft)
}

func (h *Handler) decideAIDesignDraft(w http.ResponseWriter, r *http.Request) {
	if !h.requireAIDesign(w) {
		return
	}
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req decideAIDesignDraftRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		return
	}
	if req.Approve == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "approve is required")
		return
	}
	draft, err := h.aiDesign.DecideDraft(r.Context(), r.PathValue("id"), actorID, *req.Approve, req.Comment, req.ProposalHash)
	if err != nil {
		mapAIDesignError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, draft)
}

func (h *Handler) applyAIDesignDraft(w http.ResponseWriter, r *http.Request) {
	if !h.requireAIDesign(w) {
		return
	}
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	draft, err := h.aiDesign.ApplyDraft(r.Context(), r.PathValue("id"), actorID)
	if err != nil {
		mapAIDesignError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, draft)
}

func mapAIDesignError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domainai.ErrDesignNotFound):
		writeError(w, http.StatusNotFound, "ai_design_not_found", "design draft not found")
	case errors.Is(err, domainai.ErrDesignForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "design draft not permitted")
	case errors.Is(err, domainai.ErrDesignConflict):
		writeError(w, http.StatusConflict, "ai_design_conflict", err.Error())
	case errors.Is(err, domainai.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, domainai.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "ai_unavailable", "model gateway unavailable")
	case errors.Is(err, domainai.ErrNoRoute):
		writeError(w, http.StatusServiceUnavailable, "ai_no_route", "no model route for design.package")
	case errors.Is(err, domainai.ErrTimeout):
		writeError(w, http.StatusGatewayTimeout, "ai_timeout", "model invocation timed out")
	case errors.Is(err, domainai.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, "ai_rate_limited", "model provider rate limited")
	case errors.Is(err, domainai.ErrInvalidResponse):
		writeError(w, http.StatusBadGateway, "ai_invalid_response", "model returned invalid JSON")
	case errors.Is(err, appsvc.ErrAlreadyExists), errors.Is(err, appsvc.ErrNotPublished):
		writeError(w, http.StatusConflict, "install_conflict", err.Error())
	case errors.Is(err, appsvc.ErrInvalidInput), errors.Is(err, appsvc.ErrValidation):
		writeError(w, http.StatusBadRequest, "invalid_manifest", err.Error())
	case errors.Is(err, appsvc.ErrNotFound):
		writeError(w, http.StatusNotFound, "metadata_not_found", "metadata not found")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}
