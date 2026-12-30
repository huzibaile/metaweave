package v1

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	domaindms "github.com/huzibaile/metaweave/internal/domain/dms"
)

// DMSService 是文档多版本管理应用服务。
type DMSService interface {
	CreateNode(ctx context.Context, in appdms.CreateNodeInput) (*domaindms.Node, error)
	ListTree(ctx context.Context, principalID string) ([]domaindms.Node, error)
	DeleteNode(ctx context.Context, nodeID, actor string) error
	CreateDocument(ctx context.Context, in appdms.CreateDocumentInput) (*domaindms.Document, error)
	GetDocument(ctx context.Context, docID, principalID string) (*domaindms.Document, error)
	ListDocuments(ctx context.Context, nodeID, principalID string) ([]domaindms.Document, error)
	LinkDocument(ctx context.Context, docID, nodeID, actor string) (*domaindms.DocumentLink, error)
	UnlinkDocument(ctx context.Context, docID, nodeID, actor string) error
	ListDocumentLinks(ctx context.Context, docID, principalID string) ([]domaindms.DocumentLink, error)
	RenameDocument(ctx context.Context, docID, title, actor string) (*domaindms.Document, error)
	UploadVersion(ctx context.Context, docID string, in appdms.UploadVersionInput) (*domaindms.Version, error)
	ListVersions(ctx context.Context, docID, principalID string) ([]domaindms.Version, error)
	OpenVersion(ctx context.Context, docID string, versionNo int, principalID string) (*domaindms.Version, io.ReadCloser, error)
	OpenCurrent(ctx context.Context, docID, principalID string) (*domaindms.Version, io.ReadCloser, error)
	Rollback(ctx context.Context, docID string, versionNo int, comment, actor string) (*domaindms.Version, error)
	Lock(ctx context.Context, docID, actor string) (*domaindms.Document, error)
	Unlock(ctx context.Context, docID, actor string, force bool) (*domaindms.Document, error)
	Finalize(ctx context.Context, docID, actor string) (*domaindms.Document, error)
	Reopen(ctx context.Context, docID, reason, actor string) (*domaindms.Document, error)
	CreateTemplate(ctx context.Context, docType, name, actor string) (*domaindms.Template, error)
	ListTemplates(ctx context.Context, principalID string) ([]domaindms.Template, error)
	UploadTemplateVersion(ctx context.Context, templateID, filename, contentType string, reader io.Reader, actor string) (*domaindms.TemplateVersion, error)
	ListTemplateVersions(ctx context.Context, templateID, principalID string) ([]domaindms.TemplateVersion, error)
	OpenTemplateVersion(ctx context.Context, templateID string, versionNo int, principalID string) (*domaindms.TemplateVersion, io.ReadCloser, error)
	SearchDocuments(ctx context.Context, query string, limit int, principalID string) ([]domaindms.SearchHit, error)
	ReindexSearch(ctx context.Context, actor string) (*appdms.ReindexReport, error)
	MaxUpload() int64
}

// registerDMSRoutes 注册文档多版本管理端点。
func (h *Handler) registerDMSRoutes() {
	h.router.HandleFunc("GET /dms/tree", h.listDMSNodes)
	h.router.HandleFunc("POST /dms/nodes", h.createDMSNode)
	h.router.HandleFunc("DELETE /dms/nodes/{id}", h.deleteDMSNode)
	h.router.HandleFunc("GET /dms/documents", h.listDMSDocuments)
	h.router.HandleFunc("POST /dms/documents", h.createDMSDocument)
	h.router.HandleFunc("GET /dms/documents/{id}", h.getDMSDocument)
	h.router.HandleFunc("PATCH /dms/documents/{id}", h.renameDMSDocument)
	h.router.HandleFunc("GET /dms/documents/{id}/links", h.listDMSDocumentLinks)
	h.router.HandleFunc("POST /dms/documents/{id}/links", h.linkDMSDocument)
	h.router.HandleFunc("DELETE /dms/documents/{id}/links/{nodeId}", h.unlinkDMSDocument)
	h.router.HandleFunc("GET /dms/documents/{id}/download", h.downloadDMSCurrent)
	h.router.HandleFunc("GET /dms/documents/{id}/versions", h.listDMSVersions)
	h.router.HandleFunc("POST /dms/documents/{id}/versions", h.uploadDMSVersion)
	h.router.HandleFunc("GET /dms/documents/{id}/versions/{no}/download", h.downloadDMSVersion)
	h.router.HandleFunc("POST /dms/documents/{id}/rollback", h.rollbackDMSDocument)
	h.router.HandleFunc("POST /dms/documents/{id}/lock", h.lockDMSDocument)
	h.router.HandleFunc("POST /dms/documents/{id}/unlock", h.unlockDMSDocument)
	h.router.HandleFunc("POST /dms/documents/{id}/finalize", h.finalizeDMSDocument)
	h.router.HandleFunc("POST /dms/documents/{id}/reopen", h.reopenDMSDocument)
	h.router.HandleFunc("GET /dms/templates", h.listDMSTemplates)
	h.router.HandleFunc("POST /dms/templates", h.createDMSTemplate)
	h.router.HandleFunc("GET /dms/templates/{id}/versions", h.listDMSTemplateVersions)
	h.router.HandleFunc("POST /dms/templates/{id}/versions", h.uploadDMSTemplateVersion)
	h.router.HandleFunc("GET /dms/templates/{id}/versions/{no}/download", h.downloadDMSTemplateVersion)
	h.router.HandleFunc("GET /dms/search", h.searchDMSDocuments)
	h.router.HandleFunc("POST /dms/search/reindex", h.reindexDMSSearch)
}

func (h *Handler) createDMSNode(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req struct {
		ParentID string `json:"parentId"`
		Type     string `json:"type"`
		Name     string `json:"name"`
		Sequence int    `json:"sequence"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	node, err := h.dms.CreateNode(r.Context(), appdms.CreateNodeInput{
		Actor:    actorID,
		ParentID: req.ParentID,
		Type:     domaindms.NodeType(req.Type),
		Name:     req.Name,
		Sequence: req.Sequence,
	})
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, node)
}

func (h *Handler) listDMSNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := h.dms.ListTree(r.Context(), actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}

func (h *Handler) deleteDMSNode(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	if err := h.dms.DeleteNode(r.Context(), r.PathValue("id"), actorID); err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": r.PathValue("id")})
}

func (h *Handler) createDMSDocument(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req struct {
		NodeID     string `json:"nodeId"`
		DocType    string `json:"docType"`
		Title      string `json:"title"`
		TemplateID string `json:"templateId"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	doc, err := h.dms.CreateDocument(r.Context(), appdms.CreateDocumentInput{
		Actor:      actorID,
		NodeID:     req.NodeID,
		DocType:    req.DocType,
		Title:      req.Title,
		TemplateID: req.TemplateID,
	})
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, doc)
}

func (h *Handler) listDMSDocuments(w http.ResponseWriter, r *http.Request) {
	nodeID := r.URL.Query().Get("nodeId")
	if nodeID == "" {
		writeError(w, http.StatusBadRequest, "invalid_input", "nodeId 不能为空")
		return
	}
	docs, err := h.dms.ListDocuments(r.Context(), nodeID, actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
}

func (h *Handler) getDMSDocument(w http.ResponseWriter, r *http.Request) {
	doc, err := h.dms.GetDocument(r.Context(), r.PathValue("id"), actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handler) listDMSDocumentLinks(w http.ResponseWriter, r *http.Request) {
	links, err := h.dms.ListDocumentLinks(r.Context(), r.PathValue("id"), actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"links": links})
}

func (h *Handler) linkDMSDocument(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req struct {
		NodeID string `json:"nodeId"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.NodeID) == "" {
		writeError(w, http.StatusBadRequest, "invalid_input", "nodeId 不能为空")
		return
	}
	link, err := h.dms.LinkDocument(r.Context(), r.PathValue("id"), req.NodeID, actorID)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, link)
}

func (h *Handler) unlinkDMSDocument(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	docID, nodeID := r.PathValue("id"), r.PathValue("nodeId")
	if err := h.dms.UnlinkDocument(r.Context(), docID, nodeID, actorID); err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unlinked": true, "documentId": docID, "nodeId": nodeID})
}

func (h *Handler) renameDMSDocument(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req struct {
		Title string `json:"title"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	doc, err := h.dms.RenameDocument(r.Context(), r.PathValue("id"), req.Title, actorID)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handler) uploadDMSVersion(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	extendDMSDeadline(w)
	file, filename, contentType, form, ok := parseDMSUpload(w, r, h.dms.MaxUpload())
	if !ok {
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	defer file.Close()
	input := appdms.UploadVersionInput{
		Actor:       actorID,
		Filename:    filename,
		ContentType: contentType,
		Label:       form.Get("label"),
		Comment:     form.Get("comment"),
		Reader:      file,
	}
	if raw := form.Get("baseVersion"); raw != "" {
		base, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "baseVersion 必须是整数")
			return
		}
		input.BaseVersion = &base
	}
	version, err := h.dms.UploadVersion(r.Context(), r.PathValue("id"), input)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, version)
}

func (h *Handler) listDMSVersions(w http.ResponseWriter, r *http.Request) {
	versions, err := h.dms.ListVersions(r.Context(), r.PathValue("id"), actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": versions})
}

func (h *Handler) downloadDMSVersion(w http.ResponseWriter, r *http.Request) {
	versionNo, err := strconv.Atoi(r.PathValue("no"))
	if err != nil || versionNo < 1 {
		writeError(w, http.StatusBadRequest, "invalid_input", "版本号必须是正整数")
		return
	}
	version, reader, err := h.dms.OpenVersion(r.Context(), r.PathValue("id"), versionNo, actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeDMSAttachment(w, version.Filename, version.ContentType, version.SHA256, reader)
}

func (h *Handler) downloadDMSCurrent(w http.ResponseWriter, r *http.Request) {
	version, reader, err := h.dms.OpenCurrent(r.Context(), r.PathValue("id"), actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeDMSAttachment(w, version.Filename, version.ContentType, version.SHA256, reader)
}

func (h *Handler) rollbackDMSDocument(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req struct {
		VersionNo int    `json:"versionNo"`
		Comment   string `json:"comment"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	version, err := h.dms.Rollback(r.Context(), r.PathValue("id"), req.VersionNo, req.Comment, actorID)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, version)
}

func (h *Handler) lockDMSDocument(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	doc, err := h.dms.Lock(r.Context(), r.PathValue("id"), actorID)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handler) unlockDMSDocument(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req struct {
		Force bool `json:"force"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	doc, err := h.dms.Unlock(r.Context(), r.PathValue("id"), actorID, req.Force)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handler) finalizeDMSDocument(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	doc, err := h.dms.Finalize(r.Context(), r.PathValue("id"), actorID)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handler) reopenDMSDocument(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	doc, err := h.dms.Reopen(r.Context(), r.PathValue("id"), req.Reason, actorID)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handler) listDMSTemplates(w http.ResponseWriter, r *http.Request) {
	templates, err := h.dms.ListTemplates(r.Context(), actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": templates})
}

func (h *Handler) createDMSTemplate(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	var req struct {
		DocType string `json:"docType"`
		Name    string `json:"name"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	template, err := h.dms.CreateTemplate(r.Context(), req.DocType, req.Name, actorID)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, template)
}

func (h *Handler) uploadDMSTemplateVersion(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	extendDMSDeadline(w)
	file, filename, contentType, _, ok := parseDMSUpload(w, r, h.dms.MaxUpload())
	if !ok {
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	defer file.Close()
	version, err := h.dms.UploadTemplateVersion(r.Context(), r.PathValue("id"), filename, contentType, file, actorID)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, version)
}

func (h *Handler) listDMSTemplateVersions(w http.ResponseWriter, r *http.Request) {
	versions, err := h.dms.ListTemplateVersions(r.Context(), r.PathValue("id"), actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": versions})
}

func (h *Handler) downloadDMSTemplateVersion(w http.ResponseWriter, r *http.Request) {
	versionNo, err := strconv.Atoi(r.PathValue("no"))
	if err != nil || versionNo < 1 {
		writeError(w, http.StatusBadRequest, "invalid_input", "版本号必须是正整数")
		return
	}
	version, reader, err := h.dms.OpenTemplateVersion(r.Context(), r.PathValue("id"), versionNo, actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeDMSAttachment(w, version.Filename, version.ContentType, version.SHA256, reader)
}

// searchDMSDocuments 按关键词检索文档当前版本；无权读取的主体由服务层返回 403。
func (h *Handler) searchDMSDocuments(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			writeError(w, http.StatusBadRequest, "invalid_input", "limit 必须是正整数")
			return
		}
		limit = parsed
	}
	hits, err := h.dms.SearchDocuments(r.Context(), query, limit, actor(r))
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": hits, "query": query})
}

// reindexDMSSearch 重建全部文档的检索索引，仅 dms.admin 可执行。
func (h *Handler) reindexDMSSearch(w http.ResponseWriter, r *http.Request) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	report, err := h.dms.ReindexSearch(r.Context(), actorID)
	if err != nil {
		mapDMSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// extendDMSDeadline 为文件上传/下载放宽全局 HTTP 超时；
// 体积由 MaxBytesReader 约束，避免大文件被 15 秒读写超时截断。
func extendDMSDeadline(w http.ResponseWriter) {
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(5 * time.Minute)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
}

// parseDMSUpload 解析 multipart 上传；失败时已写出响应。
func parseDMSUpload(w http.ResponseWriter, r *http.Request, maxBytes int64) (io.ReadCloser, string, string, url.Values, bool) {
	if maxBytes <= 0 {
		maxBytes = 200 << 20
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+(4<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		if strings.Contains(err.Error(), "too large") {
			writeError(w, http.StatusRequestEntityTooLarge, "file_too_large", "上传文件超过大小上限")
			return nil, "", "", nil, false
		}
		writeError(w, http.StatusBadRequest, "invalid_input", "无效的 multipart 上传")
		return nil, "", "", nil, false
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "缺少 file 字段")
		return nil, "", "", nil, false
	}
	contentType := header.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return file, header.Filename, contentType, r.MultipartForm.Value, true
}

func writeDMSAttachment(w http.ResponseWriter, filename, contentType, sha string, reader io.ReadCloser) {
	defer func() { _ = reader.Close() }()
	extendDMSDeadline(w)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(filename)))
	w.Header().Set("X-Content-SHA256", sha)
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, reader)
}

func mapDMSError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domaindms.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, domaindms.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, domaindms.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "file_too_large", err.Error())
	case errors.Is(err, domaindms.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, domaindms.ErrLocked):
		writeError(w, http.StatusConflict, "locked", err.Error())
	case errors.Is(err, domaindms.ErrFinalized):
		writeError(w, http.StatusConflict, "finalized", err.Error())
	case errors.Is(err, domaindms.ErrNodeNotEmpty):
		writeError(w, http.StatusConflict, "node_not_empty", err.Error())
	case errors.Is(err, domaindms.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", forbiddenMessage)
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}
