package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"metaweave/internal/platform/id"
	"metaweave/internal/platform/metrics"
)

// requestIDKey 是请求上下文中请求标识的键。
type requestIDKey struct{}

// RequestID 返回当前请求的请求标识；不存在时返回空串。
func RequestID(ctx context.Context) string {
	v, _ := ctx.Value(requestIDKey{}).(string)
	return v
}

// withObservability 为请求附加请求标识、访问日志与
// Prometheus 指标。指标标签只使用路由模板与状态码，
// 避免把路径参数写入高基数标签。
func withObservability(reg *metrics.Registry, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		requestID := r.Header.Get("X-Request-ID")
		if !validRequestID(requestID) {
			requestID = id.New()
		}
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey{}, requestID))
		w.Header().Set("X-Request-ID", requestID)

		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)

		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		method := r.Method
		status := strconv.Itoa(sw.status)
		duration := time.Since(start).Seconds()
		reg.Inc("metaweave_http_requests_total", "HTTP 请求总数",
			map[string]string{"method": method, "route": route, "status": status})
		reg.Observe("metaweave_http_request_duration_seconds", "HTTP 请求耗时（秒）",
			duration, map[string]string{"method": method, "route": route})
		slog.Info("http request",
			"request_id", requestID,
			"method", method,
			"route", route,
			"status", sw.status,
			"duration_ms", float64(time.Since(start).Microseconds())/1000.0,
		)
	})
}

// validRequestID 接受调用方提供的请求标识，但限制长度与
// 字符集，避免把任意头部内容写进日志。
func validRequestID(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-', c == '_', c == '.', c == ':':
		default:
			return false
		}
	}
	return true
}

// statusWriter 记录响应状态码，并把可选的
// 接口透传给底层 ResponseWriter。
type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap 保持 http.ResponseController 的 Flush/Hijack 能力。
func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
