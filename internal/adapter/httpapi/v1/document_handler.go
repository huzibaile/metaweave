package v1

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	appsdoc "github.com/huzibaile/metaweave/internal/app/document"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
)

// DocumentSchemaRepository 解析物理表映射。
type DocumentSchemaRepository interface {
	GetTable(ctx context.Context, resourceID, revisionID string) (*domaindoc.ResourceTable, error)
}

// DocumentService 向处理器暴露文档操作。
type DocumentService interface {
	Create(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.CreateInput) (*domaindoc.Record, error)
	Get(ctx context.Context, table *domaindoc.ResourceTable, id string) (*domaindoc.Record, error)
	Update(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.UpdateInput) (*domaindoc.Record, error)
	Delete(ctx context.Context, table *domaindoc.ResourceTable, id, actor string) error
	Submit(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error)
	Cancel(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error)
	Archive(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error)
	Unarchive(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error)
	Restore(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error)
	Batch(ctx context.Context, table *domaindoc.ResourceTable, action string, items []domaindoc.BatchItem, actor string) ([]domaindoc.BatchResult, error)
	List(ctx context.Context, table *domaindoc.ResourceTable, query domaindoc.ListQuery) (*domaindoc.ListResult, error)
	Aggregate(ctx context.Context, table *domaindoc.ResourceTable, query domaindoc.AggregateQuery) (*domaindoc.AggregateResult, error)
}

func (h *Handler) registerDocumentRoutes() {
	h.router.HandleFunc("POST /data/{namespace}/{resource}", h.createDocument)
	h.router.HandleFunc("GET /data/{namespace}/{resource}", h.listDocuments)
	h.router.HandleFunc("GET /data/{namespace}/{resource}/aggregate", h.aggregateDocuments)
	h.router.HandleFunc("GET /data/{namespace}/{resource}/{id}", h.getDocument)
	h.router.HandleFunc("PUT /data/{namespace}/{resource}/{id}", h.updateDocument)
	h.router.HandleFunc("DELETE /data/{namespace}/{resource}/{id}", h.deleteDocument)
	h.router.HandleFunc("POST /data/{namespace}/{resource}/{id}/submit", h.lifecycleDocument("submit"))
	h.router.HandleFunc("POST /data/{namespace}/{resource}/{id}/cancel", h.lifecycleDocument("cancel"))
	h.router.HandleFunc("POST /data/{namespace}/{resource}/{id}/archive", h.lifecycleDocument("archive"))
	h.router.HandleFunc("POST /data/{namespace}/{resource}/{id}/unarchive", h.lifecycleDocument("unarchive"))
	h.router.HandleFunc("POST /data/{namespace}/{resource}/{id}/restore", h.lifecycleDocument("restore"))
	h.router.HandleFunc("POST /data/{namespace}/{resource}/batch", h.batchDocument)
}

type createDocumentRequest struct {
	Data map[string]any `json:"data"`
}

func (h *Handler) createDocument(w http.ResponseWriter, r *http.Request) {
	table, ok := h.documentTable(w, r)
	if !ok {
		return
	}

	var req createDocumentRequest
	if !decodeDocumentOrFail(w, r, &req) {
		return
	}

	rec, err := h.documents.Service.Create(documentContext(r), table, domaindoc.CreateInput{
		Data:  req.Data,
		Actor: actor(r),
	})
	if err != nil {
		mapDocumentError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (h *Handler) aggregateDocuments(w http.ResponseWriter, r *http.Request) {
	table, ok := h.documentTable(w, r)
	if !ok {
		return
	}
	values := r.URL.Query()
	query := domaindoc.AggregateQuery{
		Agg:     values.Get("agg"),
		Field:   values.Get("field"),
		GroupBy: values.Get("groupBy"),
		Deleted: values.Get("deleted"),
	}
	if raw := values.Get("status"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "status must be an integer")
			return
		}
		query.Status = &parsed
	}
	for key, vals := range values {
		if !strings.HasPrefix(key, "filter.") || len(vals) == 0 {
			continue
		}
		if query.Filters == nil {
			query.Filters = make(map[string]string)
		}
		query.Filters[strings.TrimPrefix(key, "filter.")] = vals[len(vals)-1]
	}
	result, err := h.documents.Service.Aggregate(documentContext(r), table, query)
	if err != nil {
		mapDocumentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) listDocuments(w http.ResponseWriter, r *http.Request) {
	table, ok := h.documentTable(w, r)
	if !ok {
		return
	}

	query := domaindoc.ListQuery{}
	values := r.URL.Query()
	if raw := values.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "limit must be an integer")
			return
		}
		query.Limit = parsed
	}
	if raw := values.Get("offset"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "offset must be an integer")
			return
		}
		query.Offset = parsed
	}
	if raw := values.Get("status"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "status must be an integer")
			return
		}
		query.Status = &parsed
	}
	query.Sort = values.Get("sort")
	query.Deleted = values.Get("deleted")
	for key, vals := range values {
		if !strings.HasPrefix(key, "filter.") || len(vals) == 0 {
			continue
		}
		if query.Filters == nil {
			query.Filters = make(map[string]string)
		}
		query.Filters[strings.TrimPrefix(key, "filter.")] = vals[len(vals)-1]
	}

	result, err := h.documents.Service.List(documentContext(r), table, query)
	if err != nil {
		mapDocumentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) getDocument(w http.ResponseWriter, r *http.Request) {
	table, ok := h.documentTable(w, r)
	if !ok {
		return
	}
	rec, err := h.documents.Service.Get(documentContext(r), table, r.PathValue("id"))
	if err != nil {
		mapDocumentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

type updateDocumentRequest struct {
	Data    map[string]any `json:"data"`
	Version int64          `json:"version"`
}

func (h *Handler) updateDocument(w http.ResponseWriter, r *http.Request) {
	table, ok := h.documentTable(w, r)
	if !ok {
		return
	}

	var req updateDocumentRequest
	if !decodeDocumentOrFail(w, r, &req) {
		return
	}

	rec, err := h.documents.Service.Update(documentContext(r), table, domaindoc.UpdateInput{
		ID:      r.PathValue("id"),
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
	table, ok := h.documentTable(w, r)
	if !ok {
		return
	}
	if err := h.documents.Service.Delete(documentContext(r), table, r.PathValue("id"), actor(r)); err != nil {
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
		ctx := documentContext(r)
		table, ok := h.documentTable(w, r)
		if !ok {
			return
		}
		var req lifecycleDocumentRequest
		if !decodeOrFail(w, r, &req) {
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
		case "restore":
			rec, err = h.documents.Service.Restore(ctx, table, id, req.Version, act)
		default:
			writeError(w, http.StatusNotFound, "not_found", "unknown lifecycle action")
			return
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

type batchDocumentResponse struct {
	Results []domaindoc.BatchResult `json:"results"`
}

func (h *Handler) batchDocument(w http.ResponseWriter, r *http.Request) {
	ctx := documentContext(r)
	table, ok := h.documentTable(w, r)
	if !ok {
		return
	}
	var req batchDocumentRequest
	if !decodeDocumentOrFail(w, r, &req) {
		return
	}
	results, err := h.documents.Service.Batch(ctx, table, req.Action, req.Items, actor(r))
	if err != nil {
		mapDocumentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, batchDocumentResponse{Results: results})
}

// documentContext 把已认证主体注入上下文，供字段级权限判定。
func documentContext(r *http.Request) context.Context {
	return domaindoc.WithPrincipal(r.Context(), actor(r))
}

func (h *Handler) documentTable(w http.ResponseWriter, r *http.Request) (*domaindoc.ResourceTable, bool) {
	ctx := documentContext(r)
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
	case errors.Is(err, appsdoc.ErrDuplicateValue):
		writeError(w, http.StatusConflict, "duplicate_value", "a unique field value already exists")
	case errors.Is(err, appsdoc.ErrArchived):
		writeError(w, http.StatusConflict, "archived", "document is archived")
	case errors.Is(err, appsdoc.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "access denied by policy")
	case errors.Is(err, appsdoc.ErrFieldForbidden):
		writeError(w, http.StatusForbidden, "field_forbidden", "field access denied by policy")
	case errors.Is(err, appsdoc.ErrBatchTooLarge),
		errors.Is(err, appsdoc.ErrInvalidBatchAction),
		errors.Is(err, appsdoc.ErrInvalidQuery),
		errors.Is(err, appsdoc.ErrActorRequired):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, appsdoc.ErrHasChildren):
		writeError(w, http.StatusConflict, "has_children", "document has live child documents")
	case errors.Is(err, appsdoc.ErrReferenced):
		writeError(w, http.StatusConflict, "referenced", "document is referenced by another document")
	case errors.Is(err, appsdoc.ErrUnknownField),
		errors.Is(err, appsdoc.ErrRequiredField),
		errors.Is(err, appsdoc.ErrInvalidFormula),
		errors.Is(err, appsdoc.ErrReferenceMissing),
		errors.Is(err, appsdoc.ErrInvalidChildren),
		errors.Is(err, appsdoc.ErrInvalidReference):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}
