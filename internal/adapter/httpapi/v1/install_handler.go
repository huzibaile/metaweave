package v1

import (
	"io"
	"net/http"
	"strings"

	domainmeta "metaweave/internal/domain/metadata"
)

// installRecordResponse is the JSON form of one install journal entry.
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

// installRoutes registers the package installation endpoints (ADR-024).
func (h *Handler) registerInstallRoutes() {
	h.router.HandleFunc("POST /packages/install", h.installPackage)
	h.router.HandleFunc("POST /packages/{namespace}/deactivate", h.deactivatePackage)
	h.router.HandleFunc("POST /packages/{namespace}/reactivate", h.reactivatePackage)
	h.router.HandleFunc("POST /packages/{namespace}/rollback", h.rollbackPackage)
	h.router.HandleFunc("GET /packages/{namespace}/installations", h.listInstallations)
}

// installPackage accepts a package manifest as the request body.
func (h *Handler) installPackage(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusBadRequest, "invalid_input", "content type must be application/json")
		return
	}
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
