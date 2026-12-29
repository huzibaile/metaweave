package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

type recordedEmbeddingRequest struct {
	Model         string
	Input         []string
	Authorization string
}

// fakeEmbeddingProvider 是内置在测试进程里的 OpenAI 兼容 HTTP 假提供方，
// 走真实的 embedding.Client → HTTP → 反向代理链路，不依赖外部服务。
type fakeEmbeddingProvider struct {
	server   *httptest.Server
	mu       sync.Mutex
	requests []recordedEmbeddingRequest
	handler  func(w http.ResponseWriter, r *http.Request, req recordedEmbeddingRequest, call int)
}

func newFakeEmbeddingProvider(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, req recordedEmbeddingRequest, call int)) *fakeEmbeddingProvider {
	t.Helper()
	provider := &fakeEmbeddingProvider{handler: handler}
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&body); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		req := recordedEmbeddingRequest{Model: body.Model, Input: body.Input, Authorization: r.Header.Get("Authorization")}
		provider.mu.Lock()
		provider.requests = append(provider.requests, req)
		call := len(provider.requests)
		provider.mu.Unlock()
		if provider.handler != nil {
			provider.handler(w, r, req, call)
			return
		}
		writeFakeEmbedding(w, req.Input, 3, 1)
	}))
	t.Cleanup(provider.server.Close)
	return provider
}

func (p *fakeEmbeddingProvider) baseURL() string { return p.server.URL + "/v1" }

func (p *fakeEmbeddingProvider) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

func (p *fakeEmbeddingProvider) lastRequest() recordedEmbeddingRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) == 0 {
		return recordedEmbeddingRequest{}
	}
	return p.requests[len(p.requests)-1]
}

func (p *fakeEmbeddingProvider) batchSizes() []int {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]int, len(p.requests))
	for i, req := range p.requests {
		out[i] = len(req.Input)
	}
	return out
}

// writeFakeEmbedding 返回 index 对齐的 OpenAI 兼容响应；首维携带 scale 与文本长度，
// 便于断言实际命中的提供方以及向量顺序。
func writeFakeEmbedding(w http.ResponseWriter, texts []string, dim int, scale float32) {
	type item struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	}
	data := make([]item, len(texts))
	for i, text := range texts {
		vector := make([]float32, dim)
		if dim > 0 {
			vector[0] = scale + float32(len(text))
		}
		if dim > 1 {
			vector[1] = float32(len(text))
		}
		data[i] = item{Index: i, Embedding: vector}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data, "model": "fake"})
}

func mustRouter(t *testing.T, cfg RouterConfig, opts ...RouterOption) *Router {
	t.Helper()
	cfg.RetryBaseDelay = defaultRetryBaseDelay
	cfg.RetryMaxDelay = defaultRetryMaxDelay
	if cfg.RetryBaseDelay == 0 {
		cfg.RetryBaseDelay = time.Millisecond
	}
	router, err := NewRouter(cfg, opts...)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return router
}

func TestRouterClassIsolationPriorityAndDefaultClass(t *testing.T) {
	external := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, 3, 100)
	})
	local := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, 3, 1)
	})
	router := mustRouter(t, RouterConfig{
		Providers: []ProviderConfig{
			{
				Name: "external", Provider: "openai-compatible", BaseURL: external.baseURL(), APIKey: "ext-secret",
				Model: "shared-model", EmbeddingSpace: "shared-space", Dim: 3, Priority: 100, Enabled: true,
				AllowedDataClasses: []string{"public"},
			},
			{
				Name: "local", Provider: "ollama", BaseURL: local.baseURL(),
				Model: "shared-model", EmbeddingSpace: "shared-space", Dim: 3, Priority: 10, Enabled: true,
			},
		},
		Limits: Limits{MaxBatchSize: 32, MaxTextBytes: 4096, MaxBatchBytes: 16384},
	})
	ctx := context.Background()

	internalText := "internal note"
	vectors, err := router.Embed(ctx, []string{internalText})
	if err != nil {
		t.Fatalf("embed default internal: %v", err)
	}
	if len(vectors) != 1 || len(vectors[0]) != 3 || vectors[0][0] != 1+float32(len(internalText)) {
		t.Fatalf("internal text should be served by local provider, got %v", vectors)
	}
	if local.calls() != 1 || external.calls() != 0 {
		t.Fatalf("internal embedding escaped to external provider: local=%d external=%d", local.calls(), external.calls())
	}

	secretText := "salary secret"
	if _, err := router.EmbedClass(ctx, []string{secretText}, DataClassSensitive); err != nil {
		t.Fatalf("embed sensitive: %v", err)
	}
	if local.calls() != 2 || external.calls() != 0 {
		t.Fatalf("sensitive embedding escaped to external provider: local=%d external=%d", local.calls(), external.calls())
	}

	publicText := "public handbook"
	vectors, err = router.EmbedClass(ctx, []string{publicText}, DataClassPublic)
	if err != nil {
		t.Fatalf("embed public: %v", err)
	}
	if vectors[0][0] != 100+float32(len(publicText)) {
		t.Fatalf("public text should prefer external provider by priority, got %v", vectors)
	}
	if external.calls() != 1 || local.calls() != 2 {
		t.Fatalf("unexpected public routing: external=%d local=%d", external.calls(), local.calls())
	}
	if got := external.lastRequest(); got.Authorization != "Bearer ext-secret" || got.Model != "shared-model" {
		t.Fatalf("external request auth/model mismatch: %+v", got)
	}
	if got := local.lastRequest(); got.Authorization != "" || got.Model != "shared-model" {
		t.Fatalf("local request auth/model mismatch: %+v", got)
	}

	// Embed 没有 dataClass 参数，必须使用配置的默认分级（internal），不能因按优先级
	// 选中外部提供方而把内部文本发出去。
	if _, err := router.Embed(ctx, []string{"public via default"}); err != nil {
		t.Fatalf("embed default again: %v", err)
	}
	if local.calls() != 3 || external.calls() != 1 {
		t.Fatalf("Embed should stay on default internal class: local=%d external=%d", local.calls(), external.calls())
	}

	if _, err := router.EmbedClass(ctx, []string{"x"}, "secret"); !errors.Is(err, ErrInvalidDataClass) {
		t.Fatalf("expected invalid data class error, got %v", err)
	}
	if _, err := router.EmbedClass(ctx, []string{"x"}, ""); !errors.Is(err, ErrInvalidDataClass) {
		t.Fatalf("empty data class must be rejected, got %v", err)
	}
	if local.calls() != 3 || external.calls() != 1 {
		t.Fatalf("invalid class must not reach any provider: local=%d external=%d", local.calls(), external.calls())
	}
	if router.Model() != "shared-model" || router.Dimension() != 3 {
		t.Fatalf("default class pinned model/dim unexpected: %s/%d", router.Model(), router.Dimension())
	}

	snap := router.Snapshot()
	if snap.Requests != 4 || snap.Failures != 0 || snap.Fallbacks != 0 || snap.DefaultDataClass != DataClassInternal {
		t.Fatalf("unexpected router snapshot counters: %+v", snap)
	}
	if got := snap.Classes[DataClassInternal].Candidates; len(got) != 1 || got[0] != "local" {
		t.Fatalf("internal candidates: %v", got)
	}
	if got := snap.Classes[DataClassPublic].Candidates; len(got) != 2 || got[0] != "external" || got[1] != "local" {
		t.Fatalf("public candidates: %v", got)
	}
	if got := snap.Classes[DataClassSensitive].Candidates; len(got) != 1 || got[0] != "local" {
		t.Fatalf("sensitive candidates: %v", got)
	}
	if snap.Providers["local"].Attempts != 3 || snap.Providers["external"].Attempts != 1 {
		t.Fatalf("unexpected provider attempt counts: %+v", snap.Providers)
	}
	if got := snap.Providers["external"].AllowedDataClasses; len(got) != 1 || got[0] != "public" {
		t.Fatalf("external allowed classes: %v", got)
	}
	if got := snap.Providers["local"].AllowedDataClasses; len(got) != 3 {
		t.Fatalf("loopback provider should default to all classes, got %v", got)
	}
}

func TestRouterFallbackAndSanitizedAggregateError(t *testing.T) {
	var secondaryFail atomic.Bool
	primary := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, _ recordedEmbeddingRequest, _ int) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"SENSITIVE_BODY_LEAK upstream-body-token"}`)
	})
	secondary := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		if secondaryFail.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"upstream-body-token sk-live-body-secret"}`)
			return
		}
		writeFakeEmbedding(w, req.Input, 3, 7)
	})
	router, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{
			{
				Name: "primary", Provider: "openai", BaseURL: primary.baseURL(), APIKey: "super-secret-api-key",
				Model: "shared", EmbeddingSpace: "space", Dim: 3, Priority: 10, Enabled: true, MaxRetries: 1,
				FailureThreshold: 10,
			},
			{
				Name: "secondary", Provider: "ollama", BaseURL: secondary.baseURL(),
				Model: "shared", EmbeddingSpace: "space", Dim: 3, Priority: 1, Enabled: true, MaxRetries: 0,
			},
		},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	ctx := context.Background()

	secretText := "TOP-SECRET-PROMPT"
	vectors, err := router.EmbedClass(ctx, []string{secretText}, DataClassSensitive)
	if err != nil {
		t.Fatalf("expected fallback to secondary to succeed, got %v", err)
	}
	if vectors[0][0] != 7+float32(len(secretText)) {
		t.Fatalf("expected secondary provider vector, got %v", vectors)
	}
	if primary.calls() != 2 || secondary.calls() != 1 {
		t.Fatalf("expected primary retry then fallback: primary=%d secondary=%d", primary.calls(), secondary.calls())
	}
	snap := router.Snapshot()
	if snap.Requests != 1 || snap.Failures != 0 || snap.Fallbacks != 1 {
		t.Fatalf("unexpected router counters after fallback: %+v", snap)
	}
	primarySnap := snap.Providers["primary"]
	if primarySnap.Attempts != 2 || primarySnap.Failures != 2 || primarySnap.Retries != 1 || primarySnap.Successes != 0 {
		t.Fatalf("unexpected primary provider counters: %+v", primarySnap)
	}
	if secondarySnap := snap.Providers["secondary"]; secondarySnap.Attempts != 1 || secondarySnap.Successes != 1 {
		t.Fatalf("unexpected secondary provider counters: %+v", secondarySnap)
	}

	secondaryFail.Store(true)
	secretText2 := "TOP-SECRET-PROMPT-2"
	_, err = router.EmbedClass(ctx, []string{secretText2}, DataClassSensitive)
	if err == nil {
		t.Fatal("expected aggregate error when all providers fail")
	}
	if !errors.Is(err, ErrAllProvidersFailed) {
		t.Fatalf("expected ErrAllProvidersFailed, got %v", err)
	}
	var routerErr *RouterError
	if !errors.As(err, &routerErr) {
		t.Fatalf("expected *RouterError, got %T", err)
	}
	if routerErr.DataClass != DataClassSensitive || len(routerErr.Attempts) != 2 {
		t.Fatalf("unexpected aggregate error: %+v", routerErr)
	}
	if got := routerErr.Attempts[0]; got.Provider != "primary" || got.Kind != attemptKindServerError || got.StatusCode != 500 || got.Attempts != 2 {
		t.Fatalf("unexpected primary attempt error: %+v", got)
	}
	if got := routerErr.Attempts[1]; got.Provider != "secondary" || got.Kind != attemptKindClientError || got.StatusCode != 401 || got.Attempts != 1 {
		t.Fatalf("unexpected secondary attempt error: %+v", got)
	}
	message := err.Error()
	for _, leaked := range []string{secretText, secretText2, "SENSITIVE_BODY_LEAK", "upstream-body-token", "sk-live-body-secret", "super-secret-api-key"} {
		if strings.Contains(message, leaked) {
			t.Fatalf("router error leaked %q: %s", leaked, message)
		}
	}
	if !strings.Contains(message, "server_error status=500 attempts=2") || !strings.Contains(message, "client_error status=401 attempts=1") {
		t.Fatalf("router error lacks structured attempt details: %s", message)
	}
	snap = router.Snapshot()
	if snap.Requests != 2 || snap.Failures != 1 || snap.Fallbacks != 2 {
		t.Fatalf("unexpected counters after total failure: %+v", snap)
	}
	if primarySnap := snap.Providers["primary"]; primarySnap.Attempts != 4 || primarySnap.Failures != 4 || primarySnap.Retries != 2 || primarySnap.CircuitOpen {
		t.Fatalf("unexpected primary counters after total failure: %+v", primarySnap)
	}
	if secondarySnap := snap.Providers["secondary"]; secondarySnap.Attempts != 2 || secondarySnap.Successes != 1 || secondarySnap.Failures != 1 {
		t.Fatalf("unexpected secondary counters after total failure: %+v", secondarySnap)
	}
}

func TestRouterRetriesRateLimitedWithExponentialBackoff(t *testing.T) {
	var calls atomic.Int32
	provider := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		if calls.Add(1) <= 2 {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "slow down, sensitive body")
			return
		}
		writeFakeEmbedding(w, req.Input, 3, 4)
	})
	router, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{{
			Name: "p", Provider: "ollama", BaseURL: provider.baseURL(), Model: "m", Dim: 3,
			Enabled: true, MaxRetries: 2, RPM: 0,
		}},
		RetryBaseDelay: 10 * time.Millisecond,
		RetryMaxDelay:  40 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	started := time.Now()
	vectors, err := router.Embed(context.Background(), []string{"hello"})
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("expected retry success, got %v", err)
	}
	if len(vectors) != 1 || vectors[0][0] != 4+5 {
		t.Fatalf("unexpected vectors: %v", vectors)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 3 calls (initial + 2 retries), got %d", calls.Load())
	}
	// 10ms + 20ms 的指数退避；Retry-After: 60 不应被直接当成 sleep（会卡住 60s）。
	if elapsed < 25*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("unexpected backoff elapsed: %s", elapsed)
	}
	snap := router.Snapshot().Providers["p"]
	if snap.Attempts != 3 || snap.Failures != 2 || snap.Successes != 1 || snap.Retries != 2 || snap.ConsecutiveFailures != 0 {
		t.Fatalf("unexpected snapshot after retry success: %+v", snap)
	}

	alwaysLimited := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, _ recordedEmbeddingRequest, _ int) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, "rate limited body")
	})
	limitedRouter, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{{
			Name: "limited", Provider: "ollama", BaseURL: alwaysLimited.baseURL(), Model: "m", Dim: 3,
			Enabled: true, MaxRetries: 1, RPM: 0,
		}},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter limited: %v", err)
	}
	_, err = limitedRouter.Embed(context.Background(), []string{"some text"})
	var routerErr *RouterError
	if !errors.As(err, &routerErr) || len(routerErr.Attempts) != 1 {
		t.Fatalf("expected RouterError, got %v", err)
	}
	if got := routerErr.Attempts[0]; got.Kind != attemptKindRateLimited || got.StatusCode != 429 || got.Attempts != 2 {
		t.Fatalf("unexpected rate limited attempt error: %+v", got)
	}
	if strings.Contains(err.Error(), "rate limited body") || strings.Contains(err.Error(), "some text") {
		t.Fatalf("rate limited error leaked body/text: %v", err)
	}
	if alwaysLimited.calls() != 2 {
		t.Fatalf("expected initial + one retry, got %d", alwaysLimited.calls())
	}
}

func TestRouterTimeoutFallsBack(t *testing.T) {
	slow := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, r *http.Request, req recordedEmbeddingRequest, _ int) {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(200 * time.Millisecond):
			writeFakeEmbedding(w, req.Input, 3, 2)
		}
	})
	fast := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, 3, 9)
	})
	router, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{
			{Name: "slow", Provider: "ollama", BaseURL: slow.baseURL(), Model: "m", Dim: 3, Timeout: 25 * time.Millisecond, Enabled: true, Priority: 10, MaxRetries: 0, RPM: 0},
			{Name: "fast", Provider: "ollama", BaseURL: fast.baseURL(), Model: "m", Dim: 3, Enabled: true, Priority: 1, MaxRetries: 0, RPM: 0},
		},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	started := time.Now()
	vectors, err := router.Embed(context.Background(), []string{"fallback after timeout"})
	if err != nil {
		t.Fatalf("expected timeout fallback to succeed, got %v", err)
	}
	if time.Since(started) > 150*time.Millisecond {
		t.Fatalf("timeout fallback took too long: %s", time.Since(started))
	}
	if vectors[0][0] != 9+float32(len("fallback after timeout")) {
		t.Fatalf("expected vector from fast provider, got %v", vectors)
	}
	if slow.calls() != 1 || fast.calls() != 1 {
		t.Fatalf("unexpected calls: slow=%d fast=%d", slow.calls(), fast.calls())
	}
	snap := router.Snapshot()
	if snap.Fallbacks != 1 || snap.Providers["slow"].Failures != 1 || snap.Providers["slow"].Attempts != 1 {
		t.Fatalf("unexpected timeout snapshot: %+v", snap)
	}

	onlySlow, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{{
			Name: "slow", Provider: "ollama", BaseURL: slow.baseURL(), Model: "m", Dim: 3,
			Timeout: 25 * time.Millisecond, Enabled: true, MaxRetries: 0, RPM: 0,
		}},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter only slow: %v", err)
	}
	_, err = onlySlow.Embed(context.Background(), []string{"timeout body"})
	var routerErr *RouterError
	if !errors.As(err, &routerErr) || len(routerErr.Attempts) != 1 {
		t.Fatalf("expected RouterError, got %v", err)
	}
	if got := routerErr.Attempts[0]; got.Kind != attemptKindTimeout || got.Attempts != 1 {
		t.Fatalf("expected timeout kind, got %+v", got)
	}
	if strings.Contains(err.Error(), "timeout body") {
		t.Fatalf("timeout error leaked input text: %v", err)
	}
}

func TestRouterDimensionAndCountMismatchFallBack(t *testing.T) {
	cases := []struct {
		name     string
		handler  func(w http.ResponseWriter, req recordedEmbeddingRequest)
		failKind string
	}{
		{
			name: "dimension mismatch",
			handler: func(w http.ResponseWriter, req recordedEmbeddingRequest) {
				writeFakeEmbedding(w, req.Input, 2, 5)
			},
			failKind: attemptKindDimension,
		},
		{
			name: "vector count mismatch",
			handler: func(w http.ResponseWriter, req recordedEmbeddingRequest) {
				writeFakeEmbedding(w, req.Input[:len(req.Input)-1], 3, 5)
			},
			failKind: attemptKindResponseInvalid,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
				tc.handler(w, req)
			})
			good := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
				writeFakeEmbedding(w, req.Input, 3, 21)
			})
			router, err := NewRouter(RouterConfig{
				Providers: []ProviderConfig{
					{Name: "bad", Provider: "ollama", BaseURL: bad.baseURL(), Model: "m", Dim: 3, Priority: 10, Enabled: true, MaxRetries: 2, RPM: 0},
					{Name: "good", Provider: "ollama", BaseURL: good.baseURL(), Model: "m", Dim: 3, Priority: 1, Enabled: true, MaxRetries: 0, RPM: 0},
				},
				RetryBaseDelay: time.Millisecond,
				RetryMaxDelay:  2 * time.Millisecond,
			})
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}
			vectors, err := router.Embed(context.Background(), []string{"alpha", "beta"})
			if err != nil {
				t.Fatalf("expected fallback success: %v", err)
			}
			if len(vectors) != 2 || vectors[0][0] != 21+float32(len("alpha")) || vectors[1][0] != 21+float32(len("beta")) {
				t.Fatalf("unexpected vectors after fallback: %v", vectors)
			}
			// 维度/数量/解码类错误不可重试，必须立刻回退。
			if bad.calls() != 1 || good.calls() != 1 {
				t.Fatalf("invalid responses must not be retried: bad=%d good=%d", bad.calls(), good.calls())
			}
			snap := router.Snapshot()
			if snap.Fallbacks != 1 || snap.Providers["bad"].Failures != 1 || snap.Providers["bad"].Retries != 0 {
				t.Fatalf("unexpected counters: %+v", snap)
			}

			onlyBad, err := NewRouter(RouterConfig{
				Providers:      []ProviderConfig{{Name: "bad", Provider: "ollama", BaseURL: bad.baseURL(), Model: "m", Dim: 3, Enabled: true, MaxRetries: 2, RPM: 0}},
				RetryBaseDelay: time.Millisecond,
				RetryMaxDelay:  2 * time.Millisecond,
			})
			if err != nil {
				t.Fatalf("NewRouter only bad: %v", err)
			}
			before := bad.calls()
			_, err = onlyBad.Embed(context.Background(), []string{"alpha", "beta"})
			var routerErr *RouterError
			if !errors.As(err, &routerErr) || len(routerErr.Attempts) != 1 {
				t.Fatalf("expected RouterError, got %v", err)
			}
			if got := routerErr.Attempts[0]; got.Kind != tc.failKind || got.Attempts != 1 {
				t.Fatalf("expected kind %q with 1 attempt, got %+v", tc.failKind, got)
			}
			if bad.calls()-before != 1 {
				t.Fatalf("invalid response should not be retried, calls delta=%d", bad.calls()-before)
			}
		})
	}
}

func TestRouterMetricsAndSnapshot(t *testing.T) {
	primary := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, _ recordedEmbeddingRequest, _ int) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "bad gateway body")
	})
	secondary := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, 3, 3)
	})
	registry := metrics.NewRegistry()
	router, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{
			{Name: "primary", Provider: "ollama", BaseURL: primary.baseURL(), Model: "m", Dim: 3, Priority: 10, Enabled: true, MaxRetries: 0, RPM: 0},
			{Name: "secondary", Provider: "ollama", BaseURL: secondary.baseURL(), Model: "m", Dim: 3, Priority: 1, Enabled: true, MaxRetries: 0, RPM: 0},
		},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	}, WithMetrics(registry))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	if _, err := router.EmbedClass(context.Background(), []string{"hello"}, DataClassInternal); err != nil {
		t.Fatalf("embed: %v", err)
	}
	snap := router.Snapshot()
	if snap.Requests != 1 || snap.Failures != 0 || snap.Fallbacks != 1 || snap.Providers["primary"].Failures != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	var buf bytes.Buffer
	if err := registry.Write(&buf); err != nil {
		t.Fatalf("write metrics: %v", err)
	}
	rendered := buf.String()
	for _, want := range []string{
		`metaweave_ai_embedding_requests_total{data_class="internal",result="success"} 1`,
		`metaweave_ai_embedding_attempts_total{data_class="internal",model="m",provider="primary",result="error"} 1`,
		`metaweave_ai_embedding_attempts_total{data_class="internal",model="m",provider="secondary",result="success"} 1`,
		`metaweave_ai_embedding_fallbacks_total{data_class="internal"} 1`,
		`metaweave_ai_embedding_attempt_duration_seconds_count{provider="primary"} 1`,
		`metaweave_ai_embedding_attempt_duration_seconds_count{provider="secondary"} 1`,
		`metaweave_ai_embedding_circuit_open{provider="primary"} 0`,
		`metaweave_ai_embedding_circuit_open{provider="secondary"} 0`,
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("metrics missing %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "bad gateway body") || strings.Contains(rendered, "hello") {
		t.Fatalf("metrics leaked body or text: %s", rendered)
	}
}

func TestRouterEmptyInputAndContextCancellation(t *testing.T) {
	provider := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, r *http.Request, req recordedEmbeddingRequest, _ int) {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(200 * time.Millisecond):
			writeFakeEmbedding(w, req.Input, 3, 1)
		}
	})
	router, err := NewRouter(RouterConfig{
		Providers:      []ProviderConfig{{Name: "p", Provider: "ollama", BaseURL: provider.baseURL(), Model: "m", Dim: 3, Timeout: time.Second, Enabled: true, MaxRetries: 0, RPM: 0}},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	vectors, err := router.Embed(context.Background(), nil)
	if err != nil || vectors != nil {
		t.Fatalf("empty input should return (nil,nil), got %v, %v", vectors, err)
	}
	if provider.calls() != 0 {
		t.Fatalf("empty input must not call provider")
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = router.Embed(canceled, []string{"x"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if provider.calls() != 0 {
		t.Fatalf("pre-canceled context must not call provider, calls=%d", provider.calls())
	}

	ctx, cancelTimeout := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancelTimeout()
	_, err = router.Embed(ctx, []string{"x"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected caller context deadline, got %v", err)
	}
	if provider.calls() != 1 {
		t.Fatalf("expected exactly one in-flight call, got %d", provider.calls())
	}
}
