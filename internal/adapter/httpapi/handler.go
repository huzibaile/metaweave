// Package httpapi 组装 HTTP 路由、健康检查以及 v1 API 路由。
package httpapi

import (
	"context"
	_ "embed"
	"net/http"
	"time"

	"metaweave/internal/adapter/httpapi/v1"
)

//go:embed console.html
var consoleHTML []byte

const defaultReadinessTimeout = 2 * time.Second

// Pinger 检查所需依赖是否可用。
type Pinger interface {
	Ping(context.Context) error
}

// Services 持有注入 HTTP 处理器的应用服务。
type Services = v1.Services

// NewHandler 返回包含健康检查、就绪检查和 API 路由的服务 HTTP 处理器。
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

	mux.HandleFunc("GET /console", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'")
		_, _ = w.Write(consoleHTML)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/console", http.StatusFound)
	})

	api := v1.NewHandler(services)
	mux.Handle("/api/v1/", http.StripPrefix("/api/v1", api))

	return mux
}
