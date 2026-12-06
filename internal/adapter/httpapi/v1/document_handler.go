package v1

import (
	"context"
	"encoding/json"
	"net/http"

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
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
		return
	}

	rec, err := h.documents.Service.Create(ctx, table, domaindoc.CreateInput{
		Data:  req.Data,
		Actor: actor(r),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "create failed")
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
		writeError(w, http.StatusInternalServerError, "internal_error", "get failed")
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
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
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
		writeError(w, http.StatusInternalServerError, "internal_error", "update failed")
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
		writeError(w, http.StatusInternalServerError, "internal_error", "delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
