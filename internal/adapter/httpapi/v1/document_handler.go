package v1

import (
	"context"
	"errors"
	"net/http"

	appsdoc "metaweave/internal/app/document"
	domaindoc "metaweave/internal/domain/document"
)

// DocumentSchemaRepository resolves physical table mappings.
type DocumentSchemaRepository interface {
	GetTable(ctx context.Context, resourceID, revisionID string) (*domaindoc.ResourceTable, error)
}

// DocumentService exposes document operations to handlers.
type DocumentService interface {
	Create(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.CreateInput) (*domaindoc.Record, error)
	Get(ctx context.Context, table *domaindoc.ResourceTable, id string) (*domaindoc.Record, error)
	Update(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.UpdateInput) (*domaindoc.Record, error)
	Delete(ctx context.Context, table *domaindoc.ResourceTable, id, actor string) error
	Submit(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error)
	Cancel(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error)
	Archive(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error)
	Unarchive(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error)
	Batch(ctx context.Context, table *domaindoc.ResourceTable, action string, items []domaindoc.BatchItem, actor string) ([]domaindoc.BatchResult, error)
}

func (h *Handler) registerDocumentRoutes() {
	h.router.HandleFunc("POST /data/{namespace}/{resource}", h.createDocument)
	h.router.HandleFunc("GET /data/{namespace}/{resource}/{id}", h.getDocument)
	h.router.HandleFunc("PUT /data/{namespace}/{resource}/{id}", h.updateDocument)
	h.router.HandleFunc("DELETE /data/{namespace}/{resource}/{id}", h.deleteDocument)
	h.router.HandleFunc("POST /data/{namespace}/{resource}/{id}/submit", h.lifecycleDocument("submit"))
	h.router.HandleFunc("POST /data/{namespace}/{resource}/{id}/cancel", h.lifecycleDocument("cancel"))
	h.router.HandleFunc("POST /data/{namespace}/{resource}/{id}/archive", h.lifecycleDocument("archive"))
	h.router.HandleFunc("POST /data/{namespace}/{resource}/{id}/unarchive", h.lifecycleDocument("unarchive"))
	h.router.HandleFunc("POST /data/{namespace}/{resource}/batch", h.batchDocument)
}

type createDocumentRequest struct {
	Data map[string]any `json:"data"`
}

func (h *Handler) createDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ns := r.PathValue("namespace")
	resLogicalID := r.PathValue("resource")

	schema, err := h.metadata.GetPublishedResourceSchema(ctx, ns, resLogicalID)
	if err != nil {
		mapMetadataError(w, err)
		return
	}

	table, err := h.documents.Schema.GetTable(ctx, schema.ResourceID, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "lookup table failed")
		return
	}
	if table == nil {
		writeError(w, http.StatusNotFound, "not_found", "resource table not found")
		return
	}

	var req createDocumentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
		return
	}

	rec, err := h.documents.Service.Create(ctx, table, domaindoc.CreateInput{
		Data:  req.Data,
		Actor: actor(r),
	})
	if err != nil {
		mapDocumentError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (h *Handler) getDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ns := r.PathValue("namespace")
	resLogicalID := r.PathValue("resource")
	id := r.PathValue("id")

	schema, err := h.metadata.GetPublishedResourceSchema(ctx, ns, resLogicalID)
	if err != nil {
		mapMetadataError(w, err)
		return
	}

	table, err := h.documents.Schema.GetTable(ctx, schema.ResourceID, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "lookup table failed")
		return
	}
	if table == nil {
		writeError(w, http.StatusNotFound, "not_found", "resource table not found")
		return
	}

	rec, err := h.documents.Service.Get(ctx, table, id)
	if err != nil {
		mapDocumentError(w, err)
		return
	}
	if rec == nil {
		writeError(w, http.StatusNotFound, "not_found", "record not found")
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

type updateDocumentRequest struct {
	Data    map[string]any `json:"data"`
	Version int64          `json:"version"`
}

func (h *Handler) updateDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ns := r.PathValue("namespace")
	resLogicalID := r.PathValue("resource")
	id := r.PathValue("id")

	schema, err := h.metadata.GetPublishedResourceSchema(ctx, ns, resLogicalID)
	if err != nil {
		mapMetadataError(w, err)
		return
	}

	table, err := h.documents.Schema.GetTable(ctx, schema.ResourceID, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "lookup table failed")
		return
	}
	if table == nil {
		writeError(w, http.StatusNotFound, "not_found", "resource table not found")
		return
	}

	var req updateDocumentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
		return
	}

	rec, err := h.documents.Service.Update(ctx, table, domaindoc.UpdateInput{
		ID:      id,
		Data:    req.Data,
		Version: req.Version,
		Actor:   actor(r),
	})
	if err != nil {
		mapDocumentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (h *Handler) deleteDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ns := r.PathValue("namespace")
	resLogicalID := r.PathValue("resource")
	id := r.PathValue("id")

	schema, err := h.metadata.GetPublishedResourceSchema(ctx, ns, resLogicalID)
	if err != nil {
		mapMetadataError(w, err)
		return
	}

	table, err := h.documents.Schema.GetTable(ctx, schema.ResourceID, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "lookup table failed")
		return
	}
	if table == nil {
		writeError(w, http.StatusNotFound, "not_found", "resource table not found")
		return
	}

	if err := h.documents.Service.Delete(ctx, table, id, actor(r)); err != nil {
		mapDocumentError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type lifecycleDocumentRequest struct {
	Version int64 `json:"version"`
}

func (h *Handler) lifecycleDocument(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		table, ok := h.documentTable(w, r)
		if !ok {
			return
		}
		var req lifecycleDocumentRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
			return
		}
		id := r.PathValue("id")
		act := actor(r)
		var (
			rec *domaindoc.Record
			err error
		)
		switch action {
		case "submit":
			rec, err = h.documents.Service.Submit(ctx, table, id, req.Version, act)
		case "cancel":
			rec, err = h.documents.Service.Cancel(ctx, table, id, req.Version, act)
		case "archive":
			rec, err = h.documents.Service.Archive(ctx, table, id, req.Version, act)
		case "unarchive":
			rec, err = h.documents.Service.Unarchive(ctx, table, id, req.Version, act)
		}
		if err != nil {
			mapDocumentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, rec)
	}
}

type batchDocumentRequest struct {
	Action string                `json:"action"`
	Items  []domaindoc.BatchItem `json:"items"`
}

type batchDocumentResult struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type batchDocumentResponse struct {
	Results []batchDocumentResult `json:"results"`
}

func (h *Handler) batchDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	table, ok := h.documentTable(w, r)
	if !ok {
		return
	}
	var req batchDocumentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
		return
	}
	results, err := h.documents.Service.Batch(ctx, table, req.Action, req.Items, actor(r))
	if err != nil {
		mapDocumentError(w, err)
		return
	}
	resp := batchDocumentResponse{Results: make([]batchDocumentResult, 0, len(results))}
	for _, res := range results {
		resp.Results = append(resp.Results, batchDocumentResult{ID: res.ID, OK: res.OK, Error: res.Error})
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) documentTable(w http.ResponseWriter, r *http.Request) (*domaindoc.ResourceTable, bool) {
	ctx := r.Context()
	schema, err := h.metadata.GetPublishedResourceSchema(ctx, r.PathValue("namespace"), r.PathValue("resource"))
	if err != nil {
		mapMetadataError(w, err)
		return nil, false
	}
	table, err := h.documents.Schema.GetTable(ctx, schema.ResourceID, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "lookup table failed")
		return nil, false
	}
	if table == nil {
		writeError(w, http.StatusNotFound, "not_found", "resource table not found")
		return nil, false
	}
	return table, true
}

func mapDocumentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, appsdoc.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, "not_found", "record not found")
	case errors.Is(err, appsdoc.ErrVersionConflict):
		writeError(w, http.StatusConflict, "version_conflict", "record was modified by another request")
	case errors.Is(err, appsdoc.ErrInvalidState):
		writeError(w, http.StatusConflict, "invalid_state", "document lifecycle state does not allow this operation")
	case errors.Is(err, appsdoc.ErrArchived):
		writeError(w, http.StatusConflict, "archived", "document is archived")
	case errors.Is(err, appsdoc.ErrBatchTooLarge),
		errors.Is(err, appsdoc.ErrInvalidBatchAction):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, appsdoc.ErrUnknownField),
		errors.Is(err, appsdoc.ErrRequiredField),
		errors.Is(err, appsdoc.ErrInvalidFormula):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}
