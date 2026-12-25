package v1

import (
	"context"
	"errors"
	"net/http"

	appdesign "github.com/huzibaile/metaweave/internal/app/design"
	domaindesign "github.com/huzibaile/metaweave/internal/domain/design"
)

// DesignDraftService 是可视化设计工作台草稿用例（DEF-034）。
type DesignDraftService interface {
	List(ctx context.Context, actor string, kind domaindesign.Kind) ([]domaindesign.Draft, error)
	Get(ctx context.Context, actor, id string) (domaindesign.Draft, error)
	Create(ctx context.Context, actor string, input appdesign.CreateInput) (domaindesign.Draft, error)
	Save(ctx context.Context, actor, id string, input appdesign.SaveInput) (domaindesign.Draft, error)
	Delete(ctx context.Context, actor, id string) error
	TouchPresence(ctx context.Context, actor, id string) (domaindesign.Draft, error)
	ReleasePresence(ctx context.Context, actor, id string) error
	Export(ctx context.Context, actor, id string) (appdesign.ExportEnvelope, error)
	Import(ctx context.Context, actor string, input appdesign.ImportInput) (domaindesign.Draft, error)
}

// registerDesignDraftRoutes 注册设计草稿端点；未配置服务时不注册。
func (h *Handler) registerDesignDraftRoutes() {
	if h.designDrafts == nil {
		return
	}
	h.router.HandleFunc("GET /design/drafts", h.listDesignDrafts)
	h.router.HandleFunc("POST /design/drafts", h.createDesignDraft)
	h.router.HandleFunc("GET /design/drafts/{id}", h.getDesignDraft)
	h.router.HandleFunc("PUT /design/drafts/{id}", h.saveDesignDraft)
	h.router.HandleFunc("DELETE /design/drafts/{id}", h.deleteDesignDraft)
	h.router.HandleFunc("POST /design/drafts/{id}/presence", h.touchDesignPresence)
	h.router.HandleFunc("DELETE /design/drafts/{id}/presence", h.releaseDesignPresence)
	h.router.HandleFunc("GET /design/drafts/{id}/export", h.exportDesignDraft)
	h.router.HandleFunc("POST /design/drafts/import", h.importDesignDraft)
}

func mapDesignDraftError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domaindesign.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, domaindesign.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "需要设计工作台权限（查看 design.read、编辑 design.write 或兼容别名 design.manage）")
	case errors.Is(err, domaindesign.ErrNotFound):
		writeError(w, http.StatusNotFound, "design_draft_not_found", "设计草稿不存在")
	case errors.Is(err, domaindesign.ErrRevisionConflict):
		writeError(w, http.StatusConflict, "revision_conflict", "草稿已被更新，请重新加载后再保存")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "operation failed")
	}
}

func (h *Handler) listDesignDrafts(w http.ResponseWriter, r *http.Request) {
	kind := domaindesign.Kind(r.URL.Query().Get("kind"))
	drafts, err := h.designDrafts.List(r.Context(), actor(r), kind)
	if err != nil {
		mapDesignDraftError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"drafts": drafts})
}

func (h *Handler) getDesignDraft(w http.ResponseWriter, r *http.Request) {
	draft, err := h.designDrafts.Get(r.Context(), actor(r), r.PathValue("id"))
	if err != nil {
		mapDesignDraftError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, draft)
}

type createDesignDraftRequest struct {
	Kind       domaindesign.Kind `json:"kind"`
	Name       string            `json:"name"`
	Definition map[string]any    `json:"definition"`
}

func (h *Handler) createDesignDraft(w http.ResponseWriter, r *http.Request) {
	var req createDesignDraftRequest
	if !decodeOrFail(w, r, &req) {
		return
	}
	draft, err := h.designDrafts.Create(r.Context(), actor(r), appdesign.CreateInput{
		Kind: req.Kind, Name: req.Name, Definition: req.Definition,
	})
	if err != nil {
		mapDesignDraftError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, draft)
}

type saveDesignDraftRequest struct {
	Name         string         `json:"name"`
	Definition   map[string]any `json:"definition"`
	BaseRevision int            `json:"baseRevision"`
}

func (h *Handler) saveDesignDraft(w http.ResponseWriter, r *http.Request) {
	var req saveDesignDraftRequest
	if !decodeOrFail(w, r, &req) {
		return
	}
	draft, err := h.designDrafts.Save(r.Context(), actor(r), r.PathValue("id"), appdesign.SaveInput{
		Name: req.Name, Definition: req.Definition, BaseRevision: req.BaseRevision,
	})
	if err != nil {
		mapDesignDraftError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, draft)
}

func (h *Handler) deleteDesignDraft(w http.ResponseWriter, r *http.Request) {
	if err := h.designDrafts.Delete(r.Context(), actor(r), r.PathValue("id")); err != nil {
		mapDesignDraftError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// touchDesignPresence 记录「正在编辑」心跳并返回含在线协作者列表的草稿；同时用于轮询他人保存。
func (h *Handler) touchDesignPresence(w http.ResponseWriter, r *http.Request) {
	draft, err := h.designDrafts.TouchPresence(r.Context(), actor(r), r.PathValue("id"))
	if err != nil {
		mapDesignDraftError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, draft)
}

// releaseDesignPresence 移除本人在线状态（离开页面/退出登录时尽力调用）。
func (h *Handler) releaseDesignPresence(w http.ResponseWriter, r *http.Request) {
	if err := h.designDrafts.ReleasePresence(r.Context(), actor(r), r.PathValue("id")); err != nil {
		mapDesignDraftError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// exportDesignDraft 下载可移植 JSON 文档（仅读权限；不含服务端元数据）。
func (h *Handler) exportDesignDraft(w http.ResponseWriter, r *http.Request) {
	envelope, err := h.designDrafts.Export(r.Context(), actor(r), r.PathValue("id"))
	if err != nil {
		mapDesignDraftError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, envelope)
}

// importDesignDraft 从导出文档创建新草稿（写权限；忽略请求中的任何服务端派生字段）。
func (h *Handler) importDesignDraft(w http.ResponseWriter, r *http.Request) {
	var req appdesign.ImportInput
	if !decodeOrFail(w, r, &req) {
		return
	}
	draft, err := h.designDrafts.Import(r.Context(), actor(r), appdesign.ImportInput{
		Format: req.Format, Kind: req.Kind, Name: req.Name, Definition: req.Definition,
	})
	if err != nil {
		mapDesignDraftError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, draft)
}
