package embedding

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func TestRouterRateLimitSlidingWindowAndContext(t *testing.T) {
	provider := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, 3, 1)
	})
	router, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{{
			Name: "p", Provider: "ollama", BaseURL: provider.baseURL(), Model: "m", Dim: 3,
			Enabled: true, MaxRetries: 0, RPM: 2,
		}},
		RateLimitWindow: 90 * time.Millisecond,
		RetryBaseDelay:  time.Millisecond,
		RetryMaxDelay:   2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	ctx := context.Background()
	started := time.Now()
	for i := 0; i < 2; i++ {
		if _, err := router.Embed(ctx, []string{fmt.Sprintf("warm-%d", i)}); err != nil {
			t.Fatalf("warmup embed %d: %v", i, err)
		}
	}
	warmed := time.Since(started)
	if warmed > 45*time.Millisecond {
		t.Fatalf("first two calls should fit in the rpm window, took %s", warmed)
	}
	thirdStarted := time.Now()
	if _, err := router.Embed(ctx, []string{"third"}); err != nil {
		t.Fatalf("third embed: %v", err)
	}
	waited := time.Since(thirdStarted)
	if waited < 45*time.Millisecond || waited > time.Second {
		t.Fatalf("third call should wait for the sliding window, waited %s", waited)
	}
	if provider.calls() != 3 {
		t.Fatalf("expected 3 provider calls, got %d", provider.calls())
	}
	snap := router.Snapshot()
	if snap.Providers["p"].Attempts != 3 || snap.Providers["p"].Successes != 3 || snap.Requests != 3 {
		t.Fatalf("unexpected snapshot after rate limited calls: %+v", snap)
	}

	// 再用一个窄窗口验证：等待期间调用方 context 超时，不会发出请求。
	limited := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, 3, 1)
	})
	waitRouter, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{{
			Name: "p", Provider: "ollama", BaseURL: limited.baseURL(), Model: "m", Dim: 3,
			Enabled: true, MaxRetries: 0, RPM: 1,
		}},
		RateLimitWindow: 5 * time.Second,
		RetryBaseDelay:  time.Millisecond,
		RetryMaxDelay:   2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter wait: %v", err)
	}
	if _, err := waitRouter.Embed(ctx, []string{"first"}); err != nil {
		t.Fatalf("first waitRouter embed: %v", err)
	}
	timeoutCtx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	_, err = waitRouter.Embed(timeoutCtx, []string{"second"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline while waiting for rate limit, got %v", err)
	}
	if limited.calls() != 1 {
		t.Fatalf("rate limited call must not reach provider, calls=%d", limited.calls())
	}
}

func TestRouterMaxConcurrencyBoundsInFlightRequests(t *testing.T) {
	const workers = 5
	var inFlight, maxInFlight atomic.Int32
	entered := make(chan struct{}, workers)
	release := make(chan struct{})
	provider := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		inFlight.Add(-1)
		writeFakeEmbedding(w, req.Input, 3, 1)
	})
	router, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{{
			Name: "p", Provider: "ollama", BaseURL: provider.baseURL(), Model: "m", Dim: 3,
			Enabled: true, MaxRetries: 0, RPM: 0, MaxConcurrency: 2,
		}},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := router.Embed(context.Background(), []string{fmt.Sprintf("doc-%d", i)}); err != nil {
				errs <- err
			}
		}(i)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("expected %d in-flight requests, only %d entered", 2, i)
		}
	}
	select {
	case <-entered:
		close(release)
		t.Fatalf("more than MaxConcurrency=2 requests reached the provider, observed max=%d", maxInFlight.Load())
	case <-time.After(40 * time.Millisecond):
	}
	if got := inFlight.Load(); got != 2 {
		close(release)
		t.Fatalf("expected 2 in-flight requests while blocked, got %d", got)
	}
	close(release)
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("embedding calls did not finish after releasing the provider")
	}
	close(errs)
	for err := range errs {
		t.Fatalf("embed error: %v", err)
	}
	if maxInFlight.Load() != 2 {
		t.Fatalf("expected observed concurrency exactly 2, got %d", maxInFlight.Load())
	}
	if provider.calls() != workers {
		t.Fatalf("expected %d provider calls, got %d", workers, provider.calls())
	}
	snap := router.Snapshot()
	if got := snap.Providers["p"]; got.Attempts != workers || got.Successes != workers || got.Failures != 0 {
		t.Fatalf("unexpected provider snapshot: %+v", got)
	}
}

func TestRouterCircuitBreakerOpensCoolsDownAndRecovers(t *testing.T) {
	clock := newTestClock()
	var primaryHealthy, secondaryFail atomic.Bool
	primary := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		if !primaryHealthy.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "primary down body")
			return
		}
		writeFakeEmbedding(w, req.Input, 3, 50)
	})
	secondary := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		if secondaryFail.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "secondary down body")
			return
		}
		writeFakeEmbedding(w, req.Input, 3, 7)
	})
	router, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{
			{
				Name: "primary", Provider: "ollama", BaseURL: primary.baseURL(), Model: "m", Dim: 3,
				Priority: 10, Enabled: true, MaxRetries: 0, RPM: 0, FailureThreshold: 2, Cooldown: 30 * time.Second,
			},
			{
				Name: "secondary", Provider: "ollama", BaseURL: secondary.baseURL(), Model: "m", Dim: 3,
				Priority: 1, Enabled: true, MaxRetries: 0, RPM: 0, FailureThreshold: 10, Cooldown: 30 * time.Second,
			},
		},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	}, WithClock(clock.Now))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		vecs, err := router.Embed(ctx, []string{"circuit"})
		if err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
		if vecs[0][0] != 7+float32(len("circuit")) {
			t.Fatalf("call %d should fall back to secondary, got %v", i+1, vecs)
		}
	}
	snap := router.Snapshot().Providers["primary"]
	if snap.Attempts != 2 || snap.Failures != 2 || !snap.CircuitOpen || snap.CircuitSkips != 0 {
		t.Fatalf("primary should be open after 2 consecutive failures: %+v", snap)
	}
	if primary.calls() != 2 || secondary.calls() != 2 {
		t.Fatalf("unexpected calls before circuit skip: primary=%d secondary=%d", primary.calls(), secondary.calls())
	}

	// 冷却期间：主提供方被直接跳过，不触网；请求仍由次提供方成功完成。
	if _, err := router.Embed(ctx, []string{"circuit"}); err != nil {
		t.Fatalf("call during open circuit: %v", err)
	}
	if primary.calls() != 2 || secondary.calls() != 3 {
		t.Fatalf("open circuit should skip primary without calling it: primary=%d secondary=%d", primary.calls(), secondary.calls())
	}
	snap = router.Snapshot().Providers["primary"]
	if snap.Attempts != 2 || snap.CircuitSkips != 1 || !snap.CircuitOpen {
		t.Fatalf("unexpected primary state during open circuit: %+v", snap)
	}

	// 冷却到期后半开探测失败：立刻重新打开熔断，并回退到次提供方。
	clock.Advance(31 * time.Second)
	secondaryFail.Store(true)
	_, err = router.Embed(ctx, []string{"circuit"})
	var routerErr *RouterError
	if !errors.As(err, &routerErr) || len(routerErr.Attempts) != 2 {
		t.Fatalf("expected both providers to fail, got %v", err)
	}
	if routerErr.Attempts[0].Provider != "primary" || routerErr.Attempts[0].Kind != attemptKindServerError {
		t.Fatalf("expected primary probe to execute and fail, got %+v", routerErr.Attempts[0])
	}
	snap = router.Snapshot().Providers["primary"]
	if snap.Attempts != 3 || snap.CircuitSkips != 1 || !snap.CircuitOpen || snap.ConsecutiveFailures < 2 {
		t.Fatalf("failed half-open probe should reopen circuit: %+v", snap)
	}

	// 再等一个冷却周期，主提供方恢复健康：半开探测成功即闭合熔断。
	clock.Advance(31 * time.Second)
	secondaryFail.Store(false)
	primaryHealthy.Store(true)
	vecs, err := router.Embed(ctx, []string{"circuit"})
	if err != nil {
		t.Fatalf("probe after recovery: %v", err)
	}
	if vecs[0][0] != 50+float32(len("circuit")) {
		t.Fatalf("recovered primary should serve the vector, got %v", vecs)
	}
	if primary.calls() != 4 || secondary.calls() != 4 {
		t.Fatalf("unexpected calls after recovery: primary=%d secondary=%d", primary.calls(), secondary.calls())
	}
	snap = router.Snapshot().Providers["primary"]
	if snap.Attempts != 4 || snap.Successes != 1 || snap.CircuitOpen || snap.ConsecutiveFailures != 0 {
		t.Fatalf("primary should be closed and recovered: %+v", snap)
	}
	total := router.Snapshot()
	if total.Requests != 5 || total.Failures != 1 || total.Fallbacks != 4 {
		t.Fatalf("unexpected router totals after circuit recovery: %+v", total)
	}
}

func TestRouterHalfOpenAllowsSingleProbe(t *testing.T) {
	clock := newTestClock()
	var primaryHealthy atomic.Bool
	probeEntered := make(chan struct{}, 4)
	releaseProbe := make(chan struct{})
	primary := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		if !primaryHealthy.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		probeEntered <- struct{}{}
		<-releaseProbe
		writeFakeEmbedding(w, req.Input, 3, 50)
	})
	secondary := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, 3, 7)
	})
	router, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{
			{
				Name: "primary", Provider: "ollama", BaseURL: primary.baseURL(), Model: "m", Dim: 3,
				Priority: 10, Enabled: true, MaxRetries: 0, RPM: 0, FailureThreshold: 1, Cooldown: time.Hour,
			},
			{
				Name: "secondary", Provider: "ollama", BaseURL: secondary.baseURL(), Model: "m", Dim: 3,
				Priority: 1, Enabled: true, MaxRetries: 0, RPM: 0, FailureThreshold: 10,
			},
		},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	}, WithClock(clock.Now))
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	if _, err := router.Embed(context.Background(), []string{"open"}); err != nil {
		t.Fatalf("open circuit: %v", err)
	}
	if primary.calls() != 1 || secondary.calls() != 1 {
		t.Fatalf("unexpected calls after opening: primary=%d secondary=%d", primary.calls(), secondary.calls())
	}
	clock.Advance(2 * time.Hour)
	primaryHealthy.Store(true)

	type result struct {
		scale float32
		err   error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			vecs, err := router.Embed(context.Background(), []string{"half-open"})
			if err != nil {
				results <- result{err: err}
				return
			}
			results <- result{scale: vecs[0][0]}
		}()
	}
	select {
	case <-probeEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("half-open probe never reached primary")
	}
	// 另一个并发请求不得也进入半开探测，必须跳过 primary 走 secondary 成功。
	deadline := time.Now().Add(2 * time.Second)
	for secondary.calls() < 2 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if secondary.calls() != 2 {
		close(releaseProbe)
		t.Fatalf("second concurrent request should skip probing primary: secondary calls=%d", secondary.calls())
	}
	time.Sleep(20 * time.Millisecond)
	if primary.calls() != 2 {
		close(releaseProbe)
		t.Fatalf("expected exactly one half-open probe (total primary calls 2), got %d", primary.calls())
	}
	close(releaseProbe)
	scales := map[float32]int{}
	for i := 0; i < 2; i++ {
		select {
		case res := <-results:
			if res.err != nil {
				t.Fatalf("concurrent call failed: %v", res.err)
			}
			scales[res.scale]++
		case <-time.After(3 * time.Second):
			t.Fatal("half-open calls did not finish")
		}
	}
	if scales[50+float32(len("half-open"))] != 1 || scales[7+float32(len("half-open"))] != 1 {
		t.Fatalf("expected one probe served by primary and one fallback served by secondary, got %v", scales)
	}
	total := router.Snapshot()
	if total.Providers["primary"].Attempts != 2 || total.Providers["primary"].Successes != 1 || total.Providers["primary"].CircuitSkips != 1 || total.Providers["primary"].CircuitOpen {
		t.Fatalf("unexpected primary state after half-open: %+v", total.Providers["primary"])
	}
	if total.Fallbacks != 2 {
		t.Fatalf("expected 2 fallbacks (open + skipped probe), got %d", total.Fallbacks)
	}
}

func TestRouterBatchesAndInputLimits(t *testing.T) {
	provider := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, 3, 10)
	})
	router, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{{
			Name: "p", Provider: "ollama", BaseURL: provider.baseURL(), Model: "m", Dim: 3,
			Enabled: true, MaxRetries: 0, RPM: 0,
		}},
		Limits:         Limits{MaxBatchSize: 2, MaxTextBytes: 10, MaxBatchBytes: 14},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	texts := []string{"aaaa", "bbbbbb", "cc", "dddd", "ee"}
	vectors, err := router.EmbedClass(context.Background(), texts, DataClassPublic)
	if err != nil {
		t.Fatalf("embed batches: %v", err)
	}
	if len(vectors) != len(texts) {
		t.Fatalf("expected %d vectors, got %d", len(texts), len(vectors))
	}
	for i, text := range texts {
		if len(vectors[i]) != 3 || vectors[i][0] != 10+float32(len(text)) {
			t.Fatalf("vector %d out of order: %v", i, vectors[i])
		}
	}
	if got := provider.batchSizes(); len(got) != 3 || got[0] != 2 || got[1] != 2 || got[2] != 1 {
		t.Fatalf("unexpected batches: %v", got)
	}
	if provider.calls() != 3 {
		t.Fatalf("expected 3 provider calls, got %d", provider.calls())
	}
	snap := router.Snapshot()
	if snap.Requests != 1 || snap.Providers["p"].Attempts != 3 || snap.Providers["p"].Successes != 3 || snap.Fallbacks != 0 {
		t.Fatalf("unexpected snapshot after batching: %+v", snap)
	}

	tooLarge := strings.Repeat("x", 11)
	_, err = router.Embed(context.Background(), []string{"ok", tooLarge})
	if !errors.Is(err, ErrInputTooLarge) {
		t.Fatalf("expected ErrInputTooLarge, got %v", err)
	}
	if strings.Contains(err.Error(), tooLarge) {
		t.Fatalf("input size error leaked text: %v", err)
	}
	if provider.calls() != 3 {
		t.Fatalf("oversized input must be rejected before any provider call, calls=%d", provider.calls())
	}

	byteLimited := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, 3, 20)
	})
	byteRouter, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{{
			Name: "p", Provider: "ollama", BaseURL: byteLimited.baseURL(), Model: "m", Dim: 3,
			Enabled: true, MaxRetries: 0, RPM: 0,
		}},
		Limits:         Limits{MaxBatchSize: 10, MaxTextBytes: 10, MaxBatchBytes: 10},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter byte limited: %v", err)
	}
	if _, err := byteRouter.Embed(context.Background(), []string{"aaaaa", "bbbbb", "cccccc"}); err != nil {
		t.Fatalf("byte limited embed: %v", err)
	}
	if got := byteLimited.batchSizes(); len(got) != 2 || got[0] != 2 || got[1] != 1 {
		t.Fatalf("byte limit should keep two 5-byte texts in one batch and split the 6-byte text, got %v", got)
	}
}

func TestNewRouterValidationAndAllowedClassDefaults(t *testing.T) {
	base := func() ProviderConfig {
		return ProviderConfig{Name: "p", Provider: "ollama", BaseURL: "http://127.0.0.1:11434/v1", Model: "m", Dim: 3, Enabled: true}
	}
	cases := []struct {
		name   string
		mutate func(cfg *RouterConfig)
		want   string
		is     error
	}{
		{
			name:   "no providers",
			mutate: func(cfg *RouterConfig) { cfg.Providers = nil },
			want:   "at least one enabled provider",
		},
		{
			name:   "all disabled",
			mutate: func(cfg *RouterConfig) { cfg.Providers[0].Enabled = false },
			want:   "at least one enabled provider",
		},
		{
			name:   "missing name",
			mutate: func(cfg *RouterConfig) { cfg.Providers[0].Name = "" },
			want:   "name is required",
		},
		{
			name: "duplicate name",
			mutate: func(cfg *RouterConfig) {
				cfg.Providers = append(cfg.Providers, cfg.Providers[0])
				cfg.Providers[1].Name = "P"
			},
			want: "duplicated",
		},
		{
			name:   "invalid base url",
			mutate: func(cfg *RouterConfig) { cfg.Providers[0].BaseURL = "ftp://127.0.0.1/v1" },
			want:   "absolute http(s) URL",
		},
		{
			name:   "missing model",
			mutate: func(cfg *RouterConfig) { cfg.Providers[0].Model = " " },
			want:   "model is required",
		},
		{
			name:   "invalid dim",
			mutate: func(cfg *RouterConfig) { cfg.Providers[0].Dim = 0 },
			want:   "dim must be positive",
		},
		{
			name:   "negative timeout",
			mutate: func(cfg *RouterConfig) { cfg.Providers[0].Timeout = -time.Second },
			want:   "timeout must be positive",
		},
		{
			name:   "too many retries",
			mutate: func(cfg *RouterConfig) { cfg.Providers[0].MaxRetries = 11 },
			want:   "maxRetries",
		},
		{
			name:   "negative rpm",
			mutate: func(cfg *RouterConfig) { cfg.Providers[0].RPM = -1 },
			want:   "rpm",
		},
		{
			name:   "negative concurrency",
			mutate: func(cfg *RouterConfig) { cfg.Providers[0].MaxConcurrency = -1 },
			want:   "maxConcurrency",
		},
		{
			name:   "negative cooldown",
			mutate: func(cfg *RouterConfig) { cfg.Providers[0].Cooldown = -time.Second },
			want:   "cooldown",
		},
		{
			name: "unknown allowed class",
			mutate: func(cfg *RouterConfig) {
				cfg.Providers[0].AllowedDataClasses = []string{"top-secret"}
			},
			want: "unknown class",
		},
		{
			name: "both key and key env",
			mutate: func(cfg *RouterConfig) {
				cfg.Providers[0].APIKey = "k"
				cfg.Providers[0].APIKeyEnv = "SOME_ENV"
			},
			want: "mutually exclusive",
		},
		{
			name: "unset key env",
			mutate: func(cfg *RouterConfig) {
				cfg.Providers[0].APIKeyEnv = "METAWEAVE_EMBEDDING_TEST_DEFINITELY_UNSET_KEY"
			},
			want: "empty or unset",
		},
		{
			name: "external sensitive without explicit allowance",
			mutate: func(cfg *RouterConfig) {
				cfg.Providers[0].BaseURL = "https://api.example.com/v1"
				cfg.Providers[0].Provider = "openai"
				cfg.Providers[0].AllowedDataClasses = []string{"public", "internal", "sensitive"}
			},
			want: "refusing to start without AllowExternalSensitive=true",
		},
		{
			name: "external sensitive on plain http",
			mutate: func(cfg *RouterConfig) {
				cfg.AllowExternalSensitive = true
				cfg.Providers[0].BaseURL = "http://api.example.com/v1"
				cfg.Providers[0].Provider = "openai"
				cfg.Providers[0].AllowedDataClasses = []string{"sensitive"}
			},
			want: "requires https",
		},
		{
			name: "default class has no eligible provider",
			mutate: func(cfg *RouterConfig) {
				cfg.Providers[0].BaseURL = "https://api.example.com/v1"
				cfg.Providers[0].Provider = "openai"
				cfg.DefaultDataClass = DataClassSensitive
			},
			want: "no enabled provider allows the default data class",
		},
		{
			name:   "invalid default class",
			mutate: func(cfg *RouterConfig) { cfg.DefaultDataClass = "secret" },
			is:     ErrInvalidDataClass,
		},
		{
			name:   "negative rate window",
			mutate: func(cfg *RouterConfig) { cfg.RateLimitWindow = -time.Second },
			want:   "RateLimitWindow",
		},
		{
			name: "retry max below base",
			mutate: func(cfg *RouterConfig) {
				cfg.RetryBaseDelay = 2 * time.Second
				cfg.RetryMaxDelay = time.Second
			},
			want: "RetryMaxDelay",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := RouterConfig{Providers: []ProviderConfig{base()}}
			tc.mutate(&cfg)
			router, err := NewRouter(cfg)
			if err == nil {
				_ = router
				t.Fatal("expected startup validation error")
			}
			if tc.is != nil {
				if !errors.Is(err, tc.is) {
					t.Fatalf("expected errors.Is(%v), got %v", tc.is, err)
				}
				return
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %q", tc.want, err.Error())
			}
		})
	}

	t.Run("external defaults to public only", func(t *testing.T) {
		router, err := NewRouter(RouterConfig{Providers: []ProviderConfig{{
			Name: "external", Provider: "openai", BaseURL: "https://api.example.com/v1", Model: "text-embedding-3-small", Dim: 1536, Enabled: true,
		}}, DefaultDataClass: DataClassPublic})
		if err != nil {
			t.Fatalf("NewRouter: %v", err)
		}
		got := router.Snapshot().Providers["external"].AllowedDataClasses
		if len(got) != 1 || got[0] != DataClassPublic {
			t.Fatalf("external provider must default to public only, got %v", got)
		}
		if _, ok := router.Snapshot().Classes[DataClassSensitive]; ok {
			t.Fatal("external default provider must not expose a sensitive route")
		}
		if _, err := router.EmbedClass(context.Background(), []string{"internal text"}, DataClassInternal); !errors.Is(err, ErrNoEligibleProvider) {
			t.Fatalf("internal class should have no eligible provider, got %v", err)
		}
	})

	t.Run("loopback defaults all classes and localhost is loopback", func(t *testing.T) {
		for _, baseURL := range []string{"http://127.0.0.1:11434/v1", "http://localhost:11434/v1", "http://[::1]:11434/v1"} {
			pc := base()
			pc.BaseURL = baseURL
			router, err := NewRouter(RouterConfig{Providers: []ProviderConfig{pc}})
			if err != nil {
				t.Fatalf("NewRouter %s: %v", baseURL, err)
			}
			got := router.Snapshot().Providers["p"].AllowedDataClasses
			if len(got) != 3 {
				t.Fatalf("loopback provider %s should default to all classes, got %v", baseURL, got)
			}
			for _, class := range []string{DataClassPublic, DataClassInternal, DataClassSensitive} {
				if _, ok := router.Snapshot().Classes[class]; !ok {
					t.Fatalf("loopback provider %s missing class %s", baseURL, class)
				}
			}
		}
	})

	t.Run("external sensitive explicitly allowed over https", func(t *testing.T) {
		router, err := NewRouter(RouterConfig{
			AllowExternalSensitive: true,
			Providers: []ProviderConfig{{
				Name: "external-secure", Provider: "openai", BaseURL: "https://api.example.com/v1", APIKey: "key",
				Model: "text-embedding-3-small", Dim: 1536, Enabled: true, AllowedDataClasses: []string{"sensitive"},
			}},
			DefaultDataClass: DataClassSensitive,
		})
		if err != nil {
			t.Fatalf("NewRouter explicitly allowed: %v", err)
		}
		if got := router.Snapshot().Providers["external-secure"].AllowedDataClasses; len(got) != 1 || got[0] != DataClassSensitive {
			t.Fatalf("explicitly allowed external sensitive classes: %v", got)
		}
		if _, ok := router.Snapshot().Classes[DataClassPublic]; ok {
			t.Fatal("explicit class list must not implicitly grant public")
		}
	})

	t.Run("different vector space is not a fallback candidate", func(t *testing.T) {
		router, err := NewRouter(RouterConfig{Providers: []ProviderConfig{
			{Name: "local-a", Provider: "ollama", BaseURL: "http://127.0.0.1:11434/v1", Model: "model-a", EmbeddingSpace: "space-a", Dim: 768, Priority: 20, Enabled: true},
			{Name: "local-b", Provider: "ollama", BaseURL: "http://127.0.0.1:11435/v1", Model: "model-b", EmbeddingSpace: "space-b", Dim: 768, Priority: 10, Enabled: true},
		}})
		if err != nil {
			t.Fatalf("NewRouter: %v", err)
		}
		cs := router.Snapshot().Classes[DataClassInternal]
		if len(cs.Candidates) != 1 || cs.Candidates[0] != "local-a" || len(cs.IgnoredDifferentSpace) != 1 || cs.IgnoredDifferentSpace[0] != "local-b" {
			t.Fatalf("unexpected class-space candidates: %+v", cs)
		}
	})
}

func TestRouterEmptyDefaultClassFallsBackToInternal(t *testing.T) {
	provider := newFakeEmbeddingProvider(t, nil)
	router, err := NewRouter(RouterConfig{
		Providers: []ProviderConfig{{
			Name: "p", Provider: "ollama", BaseURL: provider.baseURL(), Model: "m", Dim: 3, Enabled: true, RPM: 0,
		}},
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	if router.Snapshot().DefaultDataClass != DataClassInternal {
		t.Fatalf("empty default class must normalize to internal, got %q", router.Snapshot().DefaultDataClass)
	}
	if _, err := router.Embed(context.Background(), []string{"x"}); err != nil {
		t.Fatalf("embed: %v", err)
	}
}
