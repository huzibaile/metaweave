package v1

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	domaindms "github.com/huzibaile/metaweave/internal/domain/dms"
)

// DMSPreviewService 是文档只读在线预览应用服务。
type DMSPreviewService interface {
	Preview(ctx context.Context, docID, principalID string) (*appdms.PreviewInfo, error)
	OpenPreview(ctx context.Context, docID, principalID string) (io.ReadCloser, *appdms.PreviewInfo, error)
}

// 编译期确认应用层默认实现满足 HTTP 预览契约。
var (
	_ DMSPreviewService = (*appdms.PreviewService)(nil)
	_ DMSPreviewService = (*appdms.Service)(nil)
)

// registerDMSPreviewRoutes 在 /api/v1 路由器上注册只读预览端点。
// 由 NewHandler 接入具体服务；svc 为空时不注册，保持端点不存在。
func (h *Handler) registerDMSPreviewRoutes(svc DMSPreviewService) {
	if h == nil || h.router == nil || svc == nil {
		return
	}
	h.router.HandleFunc("GET /dms/documents/{id}/preview/meta", func(w http.ResponseWriter, r *http.Request) {
		getDMSPreviewMeta(w, r, svc)
	})
	h.router.HandleFunc("GET /dms/documents/{id}/preview", func(w http.ResponseWriter, r *http.Request) {
		openDMSPreview(w, r, svc)
	})
}

// getDMSPreviewMeta 返回当前版本的预览元数据；格式不支持时仍返回 200 与 status=unsupported。
func getDMSPreviewMeta(w http.ResponseWriter, r *http.Request, svc DMSPreviewService) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	info, err := svc.Preview(r.Context(), r.PathValue("id"), actorID)
	if err != nil && !errors.Is(err, appdms.ErrPreviewUnsupported) {
		mapDMSPreviewError(w, err)
		return
	}
	if info == nil {
		mapDMSPreviewError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// openDMSPreview 返回 application/pdf 内联流，并附带禁止脚本执行的响应头。
func openDMSPreview(w http.ResponseWriter, r *http.Request, svc DMSPreviewService) {
	actorID, ok := requireActor(w, r)
	if !ok {
		return
	}
	reader, info, err := svc.OpenPreview(r.Context(), r.PathValue("id"), actorID)
	if err != nil {
		if reader != nil {
			_ = reader.Close()
		}
		mapDMSPreviewError(w, err)
		return
	}
	if reader == nil {
		mapDMSPreviewError(w, errors.New("preview reader is nil"))
		return
	}
	defer func() { _ = reader.Close() }()

	filename := "preview.pdf"
	var size int64
	var sourceSHA string
	if info != nil {
		if info.Filename != "" {
			filename = info.Filename
		}
		size = info.Size
		sourceSHA = info.SHA256
	}
	extendDMSDeadline(w)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", "inline; filename*=UTF-8''"+url.PathEscape(filename))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, no-store")
	if sourceSHA != "" {
		w.Header().Set("X-Preview-Source-SHA256", sourceSHA)
	}
	if size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
	if _, copyErr := io.Copy(w, reader); copyErr != nil {
		slog.WarnContext(r.Context(), "dms preview stream interrupted",
			"documentId", r.PathValue("id"), "error", copyErr)
	}
}

func mapDMSPreviewError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domaindms.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "文档或版本不存在")
	case errors.Is(err, domaindms.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "无权查看该文档")
	case errors.Is(err, domaindms.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", "预览请求不合法")
	case errors.Is(err, appdms.ErrPreviewUnsupported):
		writeError(w, http.StatusUnsupportedMediaType, "preview_unsupported", "该文档格式不支持在线预览")
	case errors.Is(err, appdms.ErrPreviewTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "preview_too_large", "预览文件超过大小上限")
	case errors.Is(err, appdms.ErrPreviewUnavailable),
		errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, context.Canceled):
		writeError(w, http.StatusServiceUnavailable, "preview_unavailable", "在线预览转换服务暂时不可用，请稍后重试")
	default:
		writeError(w, http.StatusInternalServerError, "preview_failed", "文档预览生成失败")
	}
}
