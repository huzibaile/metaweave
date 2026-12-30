package v1

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"

	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

// installRecordResponse 是一条安装日志记录的 JSON 形式。
type installRecordResponse struct {
	ID          string `json:"id"`
	PackageID   string `json:"packageId"`
	Operation   string `json:"operation"`
	FromVersion string `json:"fromVersion"`
	ToVersion   string `json:"toVersion"`
	RevisionID  string `json:"revisionId,omitempty"`
	Outcome     string `json:"outcome"`
	Message     string `json:"message,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

// installRoutes 注册包安装相关端点（ADR-024）。
func (h *Handler) registerInstallRoutes() {
	h.router.HandleFunc("POST /packages/install", h.requirePlatformPermission(permsvc.ActionPackageManage, h.installPackage))
	h.router.HandleFunc("POST /packages/{namespace}/deactivate", h.requirePlatformPermission(permsvc.ActionPackageManage, h.deactivatePackage))
	h.router.HandleFunc("POST /packages/{namespace}/reactivate", h.requirePlatformPermission(permsvc.ActionPackageManage, h.reactivatePackage))
	h.router.HandleFunc("POST /packages/{namespace}/rollback", h.requirePlatformPermission(permsvc.ActionPackageManage, h.rollbackPackage))
	h.router.HandleFunc("GET /packages/{namespace}/installations", h.listInstallations)
	h.router.HandleFunc("GET /apps/{namespace}/assets/{path...}", h.getPackageAsset)
}

// installPackage 接收包清单或目录制品（ZIP）。
func (h *Handler) installPackage(w http.ResponseWriter, r *http.Request) {
	contentType := r.Header.Get("Content-Type")
	switch {
	case strings.Contains(contentType, "application/json"):
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "cannot read manifest body")
			return
		}
		rec, err := h.metadata.InstallPackage(r.Context(), body, actor(r))
		if err != nil {
			mapMetadataError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, toInstallRecordResponse(rec))
	case strings.Contains(contentType, "application/zip") || strings.Contains(contentType, "application/x-zip-compressed"):
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPackageArchiveBytes+1))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_input", "cannot read package archive")
			return
		}
		manifest, assets, err := readPackageArchive(body)
		if err != nil {
			if errors.Is(err, ErrInvalidArchive) {
				writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
				return
			}
			writeError(w, http.StatusBadRequest, "invalid_input", "invalid package archive")
			return
		}
		rec, err := h.metadata.InstallPackageWithAssets(r.Context(), manifest, assets, actor(r))
		if err != nil {
			mapMetadataError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, toInstallRecordResponse(rec))
	default:
		writeError(w, http.StatusBadRequest, "invalid_input", "content type must be application/json or application/zip")
	}
}

// getPackageAsset 返回已发布版本的只读资产文件。
func (h *Handler) getPackageAsset(w http.ResponseWriter, r *http.Request) {
	assetPath := "assets/" + r.PathValue("path")
	asset, err := h.metadata.GetPackageAsset(r.Context(), r.PathValue("namespace"), assetPath)
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	etag := `"` + asset.SHA256 + `"`
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", asset.MediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("ETag", etag)
	disposition := "attachment"
	if strings.HasPrefix(asset.MediaType, "image/") {
		disposition = "inline"
	}
	if value := mime.FormatMediaType(disposition, map[string]string{"filename": path.Base(asset.Path)}); value != "" {
		w.Header().Set("Content-Disposition", value)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(asset.Content)
}

func (h *Handler) deactivatePackage(w http.ResponseWriter, r *http.Request) {
	rec, err := h.metadata.DeactivatePackage(r.Context(), r.PathValue("namespace"), actor(r))
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toInstallRecordResponse(rec))
}

func (h *Handler) reactivatePackage(w http.ResponseWriter, r *http.Request) {
	rec, err := h.metadata.ReactivatePackage(r.Context(), r.PathValue("namespace"), actor(r))
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toInstallRecordResponse(rec))
}

func (h *Handler) rollbackPackage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RevisionID string `json:"revisionId"`
	}
	if !decodeOrFail(w, r, &req) {
		return
	}
	rec, err := h.metadata.RollbackPackage(r.Context(), r.PathValue("namespace"), req.RevisionID, actor(r))
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toInstallRecordResponse(rec))
}

func (h *Handler) listInstallations(w http.ResponseWriter, r *http.Request) {
	records, err := h.metadata.ListInstallRecords(r.Context(), r.PathValue("namespace"))
	if err != nil {
		mapMetadataError(w, err)
		return
	}
	out := make([]installRecordResponse, 0, len(records))
	for i := range records {
		out = append(out, toInstallRecordResponse(&records[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": out})
}

func toInstallRecordResponse(rec *domainmeta.InstallRecord) installRecordResponse {
	return installRecordResponse{
		ID:          rec.ID,
		PackageID:   rec.PackageID,
		Operation:   string(rec.Operation),
		FromVersion: rec.FromVersion,
		ToVersion:   rec.ToVersion,
		RevisionID:  rec.RevisionID,
		Outcome:     string(rec.Outcome),
		Message:     rec.Message,
		CreatedAt:   rec.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
	}
}
