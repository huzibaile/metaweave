package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

func TestObservabilityGeneratesAndPropagatesRequestID(t *testing.T) {
	reg := metrics.NewRegistry()
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if RequestID(r.Context()) == "" {
			t.Error("request id missing from context")
		}
		w.WriteHeader(http.StatusTeapot)
	})
	h := withObservability(reg, next)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/anything", nil))
	if !called {
		t.Fatal("next handler not called")
	}
	if got := rec.Header().Get("X-Request-ID"); got == "" {
		t.Fatal("response missing X-Request-ID")
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/anything", nil)
	req.Header.Set("X-Request-ID", "client-request-1")
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Request-ID"); got != "client-request-1" {
		t.Fatalf("request id not propagated: %q", got)
	}

	// 非法的调用方请求标识被丢弃，改用服务端生成值。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/anything", nil)
	req.Header.Set("X-Request-ID", strings.Repeat("x", 200))
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Request-ID"); got == "" || got == strings.Repeat("x", 200) {
		t.Fatalf("invalid request id not replaced: %q", got)
	}

	var buf strings.Builder
	if err := reg.Write(io.Writer(&buf)); err != nil {
		t.Fatalf("write metrics: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, `metaweave_http_requests_total{method="GET",route="unmatched",status="418"} 3`) {
		t.Fatalf("status/route counter missing:\n%s", out)
	}
	if !strings.Contains(out, `metaweave_http_request_duration_seconds_count{method="GET",route="unmatched"} 3`) {
		t.Fatalf("histogram missing:\n%s", out)
	}
}

func TestHandlerServesMetricsEndpoint(t *testing.T) {
	h := newHandler(nil, Services{}, defaultReadinessTimeout)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "metaweave_http_requests_total") || !strings.Contains(body, "metaweave_http_request_duration_seconds") {
		t.Fatalf("metrics body unexpected:\n%s", body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("content type = %q", ct)
	}
}
