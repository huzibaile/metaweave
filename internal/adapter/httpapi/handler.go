package httpapi

import (
	"context"
	"net/http"
	"time"

	"metaweave/internal/adapter/httpapi/v1"
)

const defaultReadinessTimeout = 2 * time.Second

// Pinger checks whether a required dependency is available.
type Pinger interface {
	Ping(context.Context) error
}

// Services holds the application services wired into HTTP handlers.
type Services struct {
	Metadata   v1.MetadataService
	Permission v1.PermissionService
	Documents  v1.DocumentServices
	Actions    v1.ActionService
	Workflows  v1.WorkflowService
}

// NewHandler returns the service HTTP handler with health, readiness and API routes.
func NewHandler(database Pinger, services Services) http.Handler {
	return newHandler(database, services, defaultReadinessTimeout)
}

func newHandler(database Pinger, services Services, readinessTimeout time.Duration) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, statusResponse{Status: "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if database == nil {
			writeJSON(w, http.StatusServiceUnavailable, statusResponse{Status: "not_ready", Error: "database_unavailable"})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), readinessTimeout)
		defer cancel()
		if err := database.Ping(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, statusResponse{Status: "not_ready", Error: "database_unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, statusResponse{Status: "ready"})
	})

	api := v1.NewHandler(services.Metadata, services.Permission, services.Documents, services.Actions, services.Workflows)
	mux.Handle("/api/v1/", http.StripPrefix("/api/v1", api))

	return mux
}
