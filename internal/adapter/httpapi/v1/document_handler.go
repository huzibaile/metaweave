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
	Delete(ctx context.Context, table *domaindoc.ResourceTable, id string) error
}

func (h *Handler) registerDocumentRoutes() {
	h.router.HandleFunc("POST /data/{namespace}/{resource}", h.createDocument)
	h.router.HandleFunc("GET /data/{namespace}/{resource}/{id}", h.getDocument)
	h.router.HandleFunc("PUT /data/{namespace}/{resource}/{id}", h.updateDocument)
	h.router.HandleFunc("DELETE /data/{namespace}/{resource}/{id}", h.deleteDocument)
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

	if err := h.documents.Service.Delete(ctx, table, id); err != nil {
		mapDocumentError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func mapDocumentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, appsdoc.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, "not_found", "record not found")
	case errors.Is(err, appsdoc.ErrVersionConflict):
		writeError(w, http.StatusConflict, "version_conflict", "record was modified by another request")
	case errors.Is(err, appsdoc.ErrUnknownField),
		errors.Is(err, appsdoc.ErrRequiredField),
		errors.Is(err, appsdoc.ErrInvalidFormula):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}
