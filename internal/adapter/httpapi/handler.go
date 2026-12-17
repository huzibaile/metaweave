// Package httpapi 组装 HTTP 路由、健康检查以及 v1 API 路由。
package httpapi

import (
	"context"
	_ "embed"
	"net/http"
	"time"

	"github.com/huzibaile/metaweave/internal/adapter/httpapi/v1"
	"github.com/huzibaile/metaweave/internal/adapter/httpapi/webui"
	"github.com/huzibaile/metaweave/internal/platform/auth"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

//go:embed console.html
var consoleHTML []byte

//go:embed dms.html
var dmsHTML []byte

const defaultReadinessTimeout = 2 * time.Second

// Pinger 检查所需依赖是否可用。
type Pinger interface {
	Ping(context.Context) error
}

// Services 持有注入 HTTP 处理器的应用服务。
type Services = v1.Services

// Option 配置 HTTP 处理器的可选行为。
type Option func(*handlerConfig)

type handlerConfig struct {
	collectors      []func(*metrics.Registry)
	registry        *metrics.Registry
	authenticator   auth.Authenticator
	operationsToken string
}

// WithAuthenticator 启用 v1 API 的 Bearer 令牌认证；
// 健康检查、就绪检查与指标端点保持匿名。
func WithAuthenticator(authenticator auth.Authenticator) Option {
	return func(c *handlerConfig) {
		c.authenticator = authenticator
	}
}

// WithOperationsToken 设置 /retention 与 /outbox 运维接口令牌。
func WithOperationsToken(token string) Option {
	return func(c *handlerConfig) {
		c.operationsToken = token
	}
}

// WithRegistry 使用外部指标登记表，使同一登记表可同时暴露
// 应用服务（如 AI 网关）与数据库连接池指标。
func WithRegistry(registry *metrics.Registry) Option {
	return func(c *handlerConfig) {
		if registry != nil {
			c.registry = registry
		}
	}
}

// WithCollectors 注册在抓取 /metrics 时求值的额外指标
// （例如数据库连接池状态）。
func WithCollectors(collectors ...func(*metrics.Registry)) Option {
	return func(c *handlerConfig) {
		c.collectors = append(c.collectors, collectors...)
	}
}

// NewHandler 返回包含健康检查、就绪检查、指标与 API 路由的服务 HTTP 处理器。
func NewHandler(database Pinger, services Services, opts ...Option) http.Handler {
	return newHandler(database, services, defaultReadinessTimeout, opts...)
}

func newHandler(database Pinger, services Services, readinessTimeout time.Duration, opts ...Option) http.Handler {
	cfg := handlerConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	registry := cfg.registry
	if registry == nil {
		registry = metrics.NewRegistry()
	}
	for _, collect := range cfg.collectors {
		collect(registry)
	}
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
	mux.HandleFunc("GET /dms", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'")
		_, _ = w.Write(dmsHTML)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/app/", http.StatusFound)
	})

	// 新的元数据驱动控制台（Vue 单页应用）通过 go:embed 同源提供，不引入第二个服务。
	mux.Handle("GET /app/", http.StripPrefix("/app/", webui.Handler()))

	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		if err := registry.Write(w); err != nil {
			http.Error(w, "metrics unavailable", http.StatusInternalServerError)
		}
	})

	var apiOptions []v1.Option
	if cfg.authenticator != nil {
		apiOptions = append(apiOptions, v1.WithAuthenticator(cfg.authenticator))
	}
	apiOptions = append(apiOptions, v1.WithOperationsToken(cfg.operationsToken))
	api := v1.NewHandler(services, apiOptions...)
	mux.Handle("/api/v1/", http.StripPrefix("/api/v1", api))

	return withObservability(registry, mux)
}
