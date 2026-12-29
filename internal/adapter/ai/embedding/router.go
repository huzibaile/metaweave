package embedding

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

// 数据分级。public 可外发；internal 与 sensitive 默认只允许本机提供方。
const (
	DataClassPublic    = "public"
	DataClassInternal  = "internal"
	DataClassSensitive = "sensitive"
)

const (
	defaultRouterDataClass     = DataClassInternal
	defaultRateLimitWindow     = time.Minute
	defaultRetryBaseDelay      = 100 * time.Millisecond
	defaultRetryMaxDelay       = time.Second
	defaultProviderTimeout     = 20 * time.Second
	defaultProviderCooldown    = 30 * time.Second
	defaultProviderConcurrency = 4
	defaultCircuitThreshold    = 3
	defaultRouterMaxBatchSize  = 32
	defaultRouterMaxTextBytes  = 64 * 1024
	defaultRouterMaxBatchBytes = 1024 * 1024
)

// 路由对外暴露的指标名，均以 metaweave_ai_embedding_ 为前缀。
const (
	metricEmbeddingRequests        = "metaweave_ai_embedding_requests_total"
	metricEmbeddingAttempts        = "metaweave_ai_embedding_attempts_total"
	metricEmbeddingAttemptDuration = "metaweave_ai_embedding_attempt_duration_seconds"
	metricEmbeddingFallbacks       = "metaweave_ai_embedding_fallbacks_total"
	metricEmbeddingCircuitOpen     = "metaweave_ai_embedding_circuit_open"
	metricEmbeddingCircuitSkips    = "metaweave_ai_embedding_circuit_skips_total"
)

// 失败类型（AttemptError.Kind）。
const (
	attemptKindCircuitOpen     = "circuit_open"
	attemptKindTimeout         = "timeout"
	attemptKindRateLimited     = "rate_limited"
	attemptKindServerError     = "server_error"
	attemptKindClientError     = "client_error"
	attemptKindNetwork         = "network"
	attemptKindDimension       = "dimension_mismatch"
	attemptKindResponseInvalid = "response_invalid"
	attemptKindCanceled        = "canceled"
	attemptKindProviderError   = "provider_error"
)

var (
	// ErrNoEligibleProvider 表示没有任何启用且允许该数据分级的提供方。
	ErrNoEligibleProvider = errors.New("embedding: no eligible provider for data class")
	// ErrAllProvidersFailed 表示合规候选都存在但本轮全部失败（或全部熔断）。
	ErrAllProvidersFailed = errors.New("embedding: all providers failed for data class")
	// ErrInvalidDataClass 表示 dataClass 不是 public/internal/sensitive。
	ErrInvalidDataClass = errors.New("embedding: invalid data class")
	// ErrInputTooLarge 表示单条文本或批次超过配置的大小限制。
	ErrInputTooLarge = errors.New("embedding: input exceeds configured limit")
)

// ClassifiedEmbedder 是附带数据分级参数的可选扩展接口；knowledge 服务在
// 配置了 WithDataClassResolver 且底层 embedder 实现该接口时会调用 EmbedClass。
type ClassifiedEmbedder interface {
	EmbedClass(ctx context.Context, texts []string, dataClass string) ([][]float32, error)
}

// Limits 约束单次 EmbedClass 调用拆出的 http 请求批次与文本大小。
type Limits struct {
	MaxBatchSize  int // 每次提供方调用最多几条文本
	MaxTextBytes  int // 单条文本的最大字节数
	MaxBatchBytes int // 单批文本总字节数上限
}

// ProviderConfig 是路由中一个提供方的配置。零值字段使用路由默认值（见文档）；
// Enabled 必须显式设为 true 才会参与路由（环境变量配置默认启用）。
type ProviderConfig struct {
	Name               string
	Provider           string
	BaseURL            string
	APIKey             string
	APIKeyEnv          string
	Model              string
	EmbeddingSpace     string
	Dim                int
	Timeout            time.Duration
	MaxRetries         int
	RPM                int
	MaxConcurrency     int
	AllowedDataClasses []string
	Priority           int
	Enabled            bool
	FailureThreshold   int
	Cooldown           time.Duration
}

// RouterConfig 是 NewRouter 的输入。
type RouterConfig struct {
	Providers              []ProviderConfig
	DefaultDataClass       string
	AllowExternalSensitive bool
	RateLimitWindow        time.Duration
	RetryBaseDelay         time.Duration
	RetryMaxDelay          time.Duration
	Limits                 Limits
}

// RouterOption 定制 Router 的可观测性或测试注入点。
type RouterOption func(*routerOptions)

type routerOptions struct {
	registry *metrics.Registry
	now      func() time.Time
	factory  func(ProviderConfig) (Embedder, error)
}

// WithMetrics 把路由指标登记到现有 Prometheus 指标登记表。
func WithMetrics(registry *metrics.Registry) RouterOption {
	return func(o *routerOptions) { o.registry = registry }
}

// WithClock 注入时钟，主要用于熔断/限流测试。
func WithClock(now func() time.Time) RouterOption {
	return func(o *routerOptions) {
		if now != nil {
			o.now = now
		}
	}
}

// WithProviderFactory 替换默认的提供方构造器（默认复用 embedding.New）。
func WithProviderFactory(factory func(ProviderConfig) (Embedder, error)) RouterOption {
	return func(o *routerOptions) { o.factory = factory }
}

// Router 按数据分级、提供方优先级、健康状态与向量空间选择合规提供方。
type Router struct {
	entries                []*routeProvider
	classes                map[string]*classRoute
	defaultClass           string
	defaultRoute           *classRoute
	limits                 Limits
	retryBase              time.Duration
	retryMax               time.Duration
	registry               *metrics.Registry
	stats                  routerStats
	rateLimitWindow        time.Duration
	allowExternalSensitive bool
}

type routeProvider struct {
	cfg        ProviderConfig
	embedder   Embedder
	spaceKey   string
	dimension  int
	model      string
	allowed    map[string]bool
	allowedOut []string
	limiter    *slidingWindow
	sem        chan struct{}
	breaker    *circuitBreaker
	stats      providerStats
}

type providerStats struct {
	attempts     atomic.Uint64
	successes    atomic.Uint64
	failures     atomic.Uint64
	retries      atomic.Uint64
	circuitSkips atomic.Uint64
}

type routerStats struct {
	requests  atomic.Uint64
	failures  atomic.Uint64
	fallbacks atomic.Uint64
}

type classRoute struct {
	spaceKey   string
	dimension  int
	model      string
	candidates []*routeProvider
	ignored    []string
}

// AttemptError 描述单个候选提供方在本轮请求中的失败，不包含响应正文或密钥。
type AttemptError struct {
	Provider   string
	Kind       string
	StatusCode int
	Attempts   int
}

// RouterError 是全部合规候选失败后的汇总错误；可以 errors.Is(err, ErrAllProvidersFailed)。
type RouterError struct {
	DataClass string
	Attempts  []AttemptError
}

func (e *RouterError) Error() string {
	parts := make([]string, 0, len(e.Attempts))
	for _, attempt := range e.Attempts {
		detail := attempt.Kind
		if attempt.StatusCode != 0 {
			detail += " status=" + strconv.Itoa(attempt.StatusCode)
		}
		if attempt.Attempts > 0 {
			detail += " attempts=" + strconv.Itoa(attempt.Attempts)
		}
		parts = append(parts, attempt.Provider+": "+detail)
	}
	if len(parts) == 0 {
		return "embedding: all providers failed for data class " + strconv.Quote(e.DataClass)
	}
	return "embedding: all providers failed for data class " + strconv.Quote(e.DataClass) + ": " + strings.Join(parts, "; ")
}

func (e *RouterError) Unwrap() error { return ErrAllProvidersFailed }

// NewFromEnv 读取 METAWEAVE_AI_EMBEDDING_* 环境变量并构造 embedder。
// 未配置时返回 (nil, nil)；仅配置旧单提供方时等价于 package 旧 New 行为；
// 配置了 ROUTES/PROVIDERS 时返回分级路由 Router。opts 只作用于路由形态
// （例如 WithMetrics），旧单提供方路径会忽略它们。
func NewFromEnv(lookup func(string) (string, bool), opts ...RouterOption) (Embedder, error) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	return newFromEnv(lookup, opts...)
}

// NewRouter 校验配置并构造分级路由。
func NewRouter(cfg RouterConfig, opts ...RouterOption) (*Router, error) {
	options := routerOptions{now: time.Now}
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	if options.now == nil {
		options.now = time.Now
	}
	factory := options.factory
	if factory == nil {
		factory = func(pc ProviderConfig) (Embedder, error) {
			return New(Config{
				Provider: pc.Provider,
				BaseURL:  pc.BaseURL,
				APIKey:   pc.APIKey,
				Model:    pc.Model,
				Dim:      pc.Dim,
				Timeout:  pc.Timeout,
			})
		}
	}

	defaultClass := strings.ToLower(strings.TrimSpace(cfg.DefaultDataClass))
	if defaultClass == "" {
		defaultClass = defaultRouterDataClass
	}
	defaultClass, err := normalizeDataClass(defaultClass)
	if err != nil {
		return nil, err
	}
	limits, err := effectiveLimits(cfg.Limits)
	if err != nil {
		return nil, err
	}
	window := cfg.RateLimitWindow
	if window == 0 {
		window = defaultRateLimitWindow
	}
	if window < 0 {
		return nil, errors.New("embedding: RateLimitWindow must be positive or zero for the default")
	}
	retryBase, retryMax, err := effectiveRetryDelays(cfg.RetryBaseDelay, cfg.RetryMaxDelay)
	if err != nil {
		return nil, err
	}

	seenNames := make(map[string]bool, len(cfg.Providers))
	entries := make([]*routeProvider, 0, len(cfg.Providers))
	for index, raw := range cfg.Providers {
		pc, err := normalizeProviderConfig(raw, cfg.AllowExternalSensitive)
		if err != nil {
			return nil, fmt.Errorf("embedding: providers[%d]: %w", index, err)
		}
		key := strings.ToLower(pc.Name)
		if seenNames[key] {
			return nil, fmt.Errorf("embedding: provider name %q is duplicated", pc.Name)
		}
		seenNames[key] = true
		if !pc.Enabled {
			continue
		}
		embedder, err := factory(pc)
		if err != nil {
			return nil, fmt.Errorf("embedding: provider %q: %w", pc.Name, err)
		}
		if embedder == nil {
			return nil, fmt.Errorf("embedding: provider %q: factory returned nil embedder", pc.Name)
		}
		provider := &routeProvider{
			cfg:        pc,
			embedder:   embedder,
			spaceKey:   pc.EmbeddingSpace + "@" + strconv.Itoa(pc.Dim),
			dimension:  pc.Dim,
			model:      pc.Model,
			allowed:    make(map[string]bool, len(pc.AllowedDataClasses)),
			allowedOut: sortedDataClasses(seenToSet(pc.AllowedDataClasses)),
			limiter:    newSlidingWindow(pc.RPM, window, options.now),
			sem:        make(chan struct{}, pc.MaxConcurrency),
			breaker:    newCircuitBreaker(pc.FailureThreshold, pc.Cooldown, options.now),
		}
		for _, class := range pc.AllowedDataClasses {
			provider.allowed[class] = true
		}
		registerCircuitGauge(options.registry, provider)
		entries = append(entries, provider)
	}
	if len(entries) == 0 {
		return nil, errors.New("embedding: router requires at least one enabled provider")
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].cfg.Priority > entries[j].cfg.Priority
	})

	router := &Router{
		entries:                entries,
		classes:                make(map[string]*classRoute, 3),
		defaultClass:           defaultClass,
		limits:                 limits,
		retryBase:              retryBase,
		retryMax:               retryMax,
		registry:               options.registry,
		rateLimitWindow:        window,
		allowExternalSensitive: cfg.AllowExternalSensitive,
	}
	for _, class := range []string{DataClassPublic, DataClassInternal, DataClassSensitive} {
		var allowing []*routeProvider
		for _, provider := range entries {
			if provider.allowed[class] {
				allowing = append(allowing, provider)
			}
		}
		if len(allowing) == 0 {
			continue
		}
		// 每个分级由最高优先级的合规提供方钉住向量空间；只有同一空间
		// （embeddingSpace + dim）的提供方才允许作为该分级的回退候选。
		primary := allowing[0]
		route := &classRoute{
			spaceKey:  primary.spaceKey,
			dimension: primary.dimension,
			model:     primary.model,
		}
		for _, provider := range allowing {
			if provider.spaceKey == primary.spaceKey {
				route.candidates = append(route.candidates, provider)
			} else {
				route.ignored = append(route.ignored, provider.cfg.Name)
			}
		}
		router.classes[class] = route
	}
	defaultRoute, ok := router.classes[defaultClass]
	if !ok {
		return nil, fmt.Errorf("embedding: no enabled provider allows the default data class %q", defaultClass)
	}
	router.defaultRoute = defaultRoute
	return router, nil
}

// Embed 使用默认数据分级调用 EmbedClass，以兼容现有 domain/app 的 Embedder 接口。
func (r *Router) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return r.EmbedClass(ctx, texts, r.defaultClass)
}

// EmbedClass 按显式数据分级路由；dataClass 必须是 public/internal/sensitive。
// 任何失败都只返回脱敏后的分类错误，不包含文本正文、响应正文或 API key。
func (r *Router) EmbedClass(ctx context.Context, texts []string, dataClass string) ([][]float32, error) {
	class, err := normalizeDataClass(dataClass)
	if err != nil {
		return nil, err
	}
	r.stats.requests.Add(1)
	vectors, err := r.embedClass(ctx, texts, class)
	if err != nil {
		r.stats.failures.Add(1)
		if r.registry != nil {
			r.registry.Inc(metricEmbeddingRequests, "Total embedding router calls by data class and result.", map[string]string{"data_class": class, "result": "error"})
		}
		return nil, err
	}
	if r.registry != nil {
		r.registry.Inc(metricEmbeddingRequests, "Total embedding router calls by data class and result.", map[string]string{"data_class": class, "result": "success"})
	}
	return vectors, nil
}

func (r *Router) embedClass(ctx context.Context, texts []string, class string) ([][]float32, error) {
	route, ok := r.classes[class]
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrNoEligibleProvider, class)
	}
	if len(texts) == 0 {
		return nil, nil
	}
	batches, err := r.splitBatches(texts)
	if err != nil {
		return nil, err
	}
	vectors := make([][]float32, 0, len(texts))
	for _, batch := range batches {
		batchVectors, err := r.embedBatch(ctx, class, route, batch)
		if err != nil {
			return nil, err
		}
		vectors = append(vectors, batchVectors...)
	}
	return vectors, nil
}

func (r *Router) splitBatches(texts []string) ([][]string, error) {
	var batches [][]string
	start := 0
	batchBytes := 0
	for i, text := range texts {
		size := len(text)
		if size > r.limits.MaxTextBytes {
			return nil, fmt.Errorf("%w: text at index %d is %d bytes, limit is %d", ErrInputTooLarge, i, size, r.limits.MaxTextBytes)
		}
		if i-start >= r.limits.MaxBatchSize || (i > start && batchBytes+size > r.limits.MaxBatchBytes) {
			batches = append(batches, texts[start:i])
			start = i
			batchBytes = 0
		}
		batchBytes += size
	}
	if start < len(texts) {
		batches = append(batches, texts[start:])
	}
	return batches, nil
}

func (r *Router) embedBatch(ctx context.Context, class string, route *classRoute, batch []string) ([][]float32, error) {
	attemptErrors := make([]AttemptError, 0, len(route.candidates))
	for index, provider := range route.candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !provider.breaker.acquire() {
			provider.stats.circuitSkips.Add(1)
			attemptErrors = append(attemptErrors, AttemptError{Provider: provider.cfg.Name, Kind: attemptKindCircuitOpen})
			if r.registry != nil {
				r.registry.Inc(metricEmbeddingCircuitSkips, "Total embedding provider calls skipped because the circuit is open.", map[string]string{"provider": provider.cfg.Name})
			}
			if index < len(route.candidates)-1 {
				r.stats.fallbacks.Add(1)
				if r.registry != nil {
					r.registry.Inc(metricEmbeddingFallbacks, "Total embedding router fallbacks to the next provider candidate.", map[string]string{"data_class": class})
				}
			}
			continue
		}
		vectors, failure, aborted, err := r.callProvider(ctx, class, provider, batch)
		if aborted {
			provider.breaker.cancelProbe()
			return nil, err
		}
		if failure == nil {
			return vectors, nil
		}
		attemptErrors = append(attemptErrors, *failure)
		if index < len(route.candidates)-1 {
			r.stats.fallbacks.Add(1)
			if r.registry != nil {
				r.registry.Inc(metricEmbeddingFallbacks, "Total embedding router fallbacks to the next provider candidate.", map[string]string{"data_class": class})
			}
		}
	}
	return nil, &RouterError{DataClass: class, Attempts: attemptErrors}
}

// callProvider 在单个提供方上执行最多 MaxRetries+1 次尝试。
// 返回值：成功向量；脱敏后的最终失败；或调用方 context 中止（aborted=true）。
func (r *Router) callProvider(ctx context.Context, class string, provider *routeProvider, batch []string) ([][]float32, *AttemptError, bool, error) {
	cfg := provider.cfg
	var lastKind string
	lastStatus := 0
	attemptsMade := 0
	for attempt := 0; attempt <= cfg.MaxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, true, err
		}
		if err := provider.limiter.acquire(ctx); err != nil {
			return nil, nil, true, err
		}
		select {
		case provider.sem <- struct{}{}:
		case <-ctx.Done():
			return nil, nil, true, ctx.Err()
		}
		attemptCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
		started := time.Now()
		vecs, callErr := provider.embedder.Embed(attemptCtx, batch)
		cancel()
		<-provider.sem
		elapsed := time.Since(started)
		attemptsMade++
		if attempt > 0 {
			provider.stats.retries.Add(1)
		}
		provider.stats.attempts.Add(1)

		kind := ""
		status := 0
		retryable := false
		if callErr == nil {
			if validationErr := validateVectors(vecs, len(batch), cfg.Dim); validationErr != nil {
				callErr = validationErr
			}
		}
		if callErr == nil {
			provider.stats.successes.Add(1)
			provider.breaker.recordSuccess()
			r.observeAttempt(class, provider, elapsed, "success")
			return vecs, nil, false, nil
		}
		kind, status, retryable = classifyProviderError(callErr)
		lastKind, lastStatus = kind, status
		provider.stats.failures.Add(1)
		r.observeAttempt(class, provider, elapsed, "error")

		// 调用方自己取消/超时：不归咎提供方，不进入熔断，也不回退。
		if ctx.Err() != nil {
			return nil, nil, true, ctx.Err()
		}
		if !retryable || attempt == cfg.MaxRetries {
			break
		}
		if err := r.waitRetry(ctx, attempt); err != nil {
			return nil, nil, true, err
		}
	}
	provider.breaker.recordFailure()
	return nil, &AttemptError{Provider: cfg.Name, Kind: lastKind, StatusCode: lastStatus, Attempts: attemptsMade}, false, nil
}

func (r *Router) waitRetry(ctx context.Context, retryIndex int) error {
	delay := r.retryBase
	for i := 0; i < retryIndex && delay < r.retryMax; i++ {
		delay *= 2
	}
	if delay > r.retryMax {
		delay = r.retryMax
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (r *Router) observeAttempt(class string, provider *routeProvider, elapsed time.Duration, result string) {
	if r.registry == nil {
		return
	}
	labels := map[string]string{
		"provider":   provider.cfg.Name,
		"model":      provider.model,
		"data_class": class,
		"result":     result,
	}
	r.registry.Inc(metricEmbeddingAttempts, "Total embedding provider attempts, including retries.", labels)
	r.registry.Observe(metricEmbeddingAttemptDuration, "Latency of each embedding provider attempt in seconds.", elapsed.Seconds(), map[string]string{"provider": provider.cfg.Name})
}

func registerCircuitGauge(registry *metrics.Registry, provider *routeProvider) {
	if registry == nil {
		return
	}
	p := provider
	registry.GaugeFunc(metricEmbeddingCircuitOpen, "Whether the embedding provider circuit breaker is cooling down/open (1) or closed/half-open (0).", map[string]string{"provider": p.cfg.Name}, func() float64 {
		open, _, _ := p.breaker.state()
		if open {
			return 1
		}
		return 0
	})
}

func validateVectors(vectors [][]float32, want, dim int) error {
	if len(vectors) != want {
		return classifiedError(ErrVectorCountMismatch, "embedding response has %d vectors for %d inputs", len(vectors), want)
	}
	for i, vector := range vectors {
		if vector == nil {
			return classifiedError(ErrVectorMissing, "embedding response missing vector at index %d", i)
		}
		if len(vector) != dim {
			return classifiedError(ErrDimensionMismatch, "embedding dimension %d does not match configured %d", len(vector), dim)
		}
	}
	return nil
}

func classifyProviderError(err error) (kind string, statusCode int, retryable bool) {
	if errors.Is(err, context.DeadlineExceeded) {
		return attemptKindTimeout, 0, true
	}
	if errors.Is(err, context.Canceled) {
		return attemptKindCanceled, 0, false
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		switch {
		case httpErr.StatusCode == 429:
			return attemptKindRateLimited, httpErr.StatusCode, true
		case httpErr.StatusCode >= 500 && httpErr.StatusCode <= 599:
			return attemptKindServerError, httpErr.StatusCode, true
		default:
			return attemptKindClientError, httpErr.StatusCode, false
		}
	}
	switch {
	case errors.Is(err, ErrDimensionMismatch):
		return attemptKindDimension, 0, false
	case errors.Is(err, ErrResponseDecode), errors.Is(err, ErrVectorCountMismatch), errors.Is(err, ErrVectorIndexOutOfRange), errors.Is(err, ErrVectorMissing):
		return attemptKindResponseInvalid, 0, false
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return attemptKindNetwork, 0, true
	}
	return attemptKindProviderError, 0, false
}

// Model 返回默认分级主提供方的模型名（不同分级可使用不同向量空间）。
func (r *Router) Model() string { return r.defaultRoute.model }

// Dimension 返回默认分级钉住的向量维度。
func (r *Router) Dimension() int { return r.defaultRoute.dimension }

// Snapshot 是路由与提供方的只读运行状态，不包含密钥、请求正文或错误正文。
type Snapshot struct {
	Requests         uint64                      `json:"requests"`
	Failures         uint64                      `json:"failures"`
	Fallbacks        uint64                      `json:"fallbacks"`
	DefaultDataClass string                      `json:"defaultDataClass"`
	Classes          map[string]ClassSnapshot    `json:"classes"`
	Providers        map[string]ProviderSnapshot `json:"providers"`
}

// ClassSnapshot 描述某个分级钉住的向量空间与候选顺序。
type ClassSnapshot struct {
	EmbeddingSpace        string   `json:"embeddingSpace"`
	Dimension             int      `json:"dimension"`
	Model                 string   `json:"model"`
	Candidates            []string `json:"candidates"`
	IgnoredDifferentSpace []string `json:"ignoredDifferentSpace,omitempty"`
}

// ProviderSnapshot 描述单个提供方的计数与熔断状态。
type ProviderSnapshot struct {
	Enabled             bool      `json:"enabled"`
	Provider            string    `json:"provider"`
	Model               string    `json:"model"`
	EmbeddingSpace      string    `json:"embeddingSpace"`
	Dimension           int       `json:"dimension"`
	AllowedDataClasses  []string  `json:"allowedDataClasses"`
	Priority            int       `json:"priority"`
	Attempts            uint64    `json:"attempts"`
	Successes           uint64    `json:"successes"`
	Failures            uint64    `json:"failures"`
	Retries             uint64    `json:"retries"`
	CircuitSkips        uint64    `json:"circuitSkips"`
	CircuitOpen         bool      `json:"circuitOpen"`
	ConsecutiveFailures int       `json:"consecutiveFailures"`
	CooldownUntil       time.Time `json:"cooldownUntil,omitempty"`
}

// Snapshot 返回当前路由计数快照。
func (r *Router) Snapshot() Snapshot {
	snap := Snapshot{
		Requests:         r.stats.requests.Load(),
		Failures:         r.stats.failures.Load(),
		Fallbacks:        r.stats.fallbacks.Load(),
		DefaultDataClass: r.defaultClass,
		Classes:          make(map[string]ClassSnapshot, len(r.classes)),
		Providers:        make(map[string]ProviderSnapshot, len(r.entries)),
	}
	for class, route := range r.classes {
		classSnap := ClassSnapshot{
			EmbeddingSpace: route.spaceKey,
			Dimension:      route.dimension,
			Model:          route.model,
		}
		for _, candidate := range route.candidates {
			classSnap.Candidates = append(classSnap.Candidates, candidate.cfg.Name)
		}
		if len(route.ignored) > 0 {
			classSnap.IgnoredDifferentSpace = append([]string(nil), route.ignored...)
		}
		snap.Classes[class] = classSnap
	}
	for _, provider := range r.entries {
		open, consecutive, until := provider.breaker.state()
		providerSnap := ProviderSnapshot{
			Enabled:             provider.cfg.Enabled,
			Provider:            provider.cfg.Provider,
			Model:               provider.model,
			EmbeddingSpace:      provider.cfg.EmbeddingSpace,
			Dimension:           provider.dimension,
			AllowedDataClasses:  append([]string(nil), provider.allowedOut...),
			Priority:            provider.cfg.Priority,
			Attempts:            provider.stats.attempts.Load(),
			Successes:           provider.stats.successes.Load(),
			Failures:            provider.stats.failures.Load(),
			Retries:             provider.stats.retries.Load(),
			CircuitSkips:        provider.stats.circuitSkips.Load(),
			CircuitOpen:         open,
			ConsecutiveFailures: consecutive,
			CooldownUntil:       until,
		}
		snap.Providers[provider.cfg.Name] = providerSnap
	}
	return snap
}

func normalizeDataClass(raw string) (string, error) {
	class := strings.ToLower(strings.TrimSpace(raw))
	switch class {
	case DataClassPublic, DataClassInternal, DataClassSensitive:
		return class, nil
	default:
		return "", fmt.Errorf("%w %q (allowed: public, internal, sensitive)", ErrInvalidDataClass, raw)
	}
}

func sortedDataClasses(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for _, class := range []string{DataClassPublic, DataClassInternal, DataClassSensitive} {
		if set[class] {
			out = append(out, class)
		}
	}
	return out
}

func effectiveLimits(limits Limits) (Limits, error) {
	if limits.MaxBatchSize < 0 || limits.MaxTextBytes < 0 || limits.MaxBatchBytes < 0 {
		return Limits{}, errors.New("embedding: Limits fields must not be negative")
	}
	if limits.MaxBatchSize == 0 {
		limits.MaxBatchSize = defaultRouterMaxBatchSize
	}
	if limits.MaxTextBytes == 0 {
		limits.MaxTextBytes = defaultRouterMaxTextBytes
	}
	if limits.MaxBatchBytes == 0 {
		limits.MaxBatchBytes = defaultRouterMaxBatchBytes
	}
	if limits.MaxTextBytes > limits.MaxBatchBytes {
		return Limits{}, errors.New("embedding: Limits.MaxBatchBytes must be greater than or equal to MaxTextBytes")
	}
	return limits, nil
}

func effectiveRetryDelays(base, maxDelay time.Duration) (time.Duration, time.Duration, error) {
	if base < 0 || maxDelay < 0 {
		return 0, 0, errors.New("embedding: RetryBaseDelay and RetryMaxDelay must not be negative")
	}
	if base == 0 {
		base = defaultRetryBaseDelay
	}
	if maxDelay == 0 {
		maxDelay = defaultRetryMaxDelay
	}
	if maxDelay < base {
		return 0, 0, errors.New("embedding: RetryMaxDelay must be greater than or equal to RetryBaseDelay")
	}
	return base, maxDelay, nil
}

// normalizeProviderConfig 校验并补全单个提供方配置（不构造 client、不触网）。
func normalizeProviderConfig(raw ProviderConfig, allowExternalSensitive bool) (ProviderConfig, error) {
	pc := raw
	pc.Name = strings.TrimSpace(pc.Name)
	if pc.Name == "" {
		return ProviderConfig{}, errors.New("name is required")
	}
	pc.Provider = normalizeProvider(pc.Provider)
	if pc.Provider == "" {
		pc.Provider = "openai"
	}
	pc.BaseURL = strings.TrimRight(strings.TrimSpace(pc.BaseURL), "/")
	if pc.BaseURL == "" {
		return ProviderConfig{}, fmt.Errorf("provider %q: baseUrl is required", pc.Name)
	}
	parsed, err := url.Parse(pc.BaseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return ProviderConfig{}, fmt.Errorf("provider %q: baseUrl must be an absolute http(s) URL", pc.Name)
	}
	pc.Model = strings.TrimSpace(pc.Model)
	if pc.Model == "" {
		return ProviderConfig{}, fmt.Errorf("provider %q: model is required", pc.Name)
	}
	if pc.Dim <= 0 {
		return ProviderConfig{}, fmt.Errorf("provider %q: dim must be positive", pc.Name)
	}
	pc.EmbeddingSpace = strings.TrimSpace(pc.EmbeddingSpace)
	if pc.EmbeddingSpace == "" {
		pc.EmbeddingSpace = pc.Model
	}
	if pc.Timeout == 0 {
		pc.Timeout = defaultProviderTimeout
	}
	if pc.Timeout < 0 {
		return ProviderConfig{}, fmt.Errorf("provider %q: timeout must be positive", pc.Name)
	}
	if pc.MaxRetries < 0 {
		return ProviderConfig{}, fmt.Errorf("provider %q: maxRetries must not be negative", pc.Name)
	}
	if pc.MaxRetries > 10 {
		return ProviderConfig{}, fmt.Errorf("provider %q: maxRetries must not exceed 10", pc.Name)
	}
	if pc.RPM < 0 {
		return ProviderConfig{}, fmt.Errorf("provider %q: rpm must not be negative", pc.Name)
	}
	if pc.MaxConcurrency == 0 {
		pc.MaxConcurrency = defaultProviderConcurrency
	}
	if pc.MaxConcurrency < 0 {
		return ProviderConfig{}, fmt.Errorf("provider %q: maxConcurrency must be positive", pc.Name)
	}
	if pc.FailureThreshold == 0 {
		pc.FailureThreshold = defaultCircuitThreshold
	}
	if pc.FailureThreshold < 0 {
		return ProviderConfig{}, fmt.Errorf("provider %q: failureThreshold must be positive", pc.Name)
	}
	if pc.Cooldown == 0 {
		pc.Cooldown = defaultProviderCooldown
	}
	if pc.Cooldown < 0 {
		return ProviderConfig{}, fmt.Errorf("provider %q: cooldown must be positive", pc.Name)
	}
	if pc.APIKey != "" && pc.APIKeyEnv != "" {
		return ProviderConfig{}, fmt.Errorf("provider %q: apiKey and apiKeyEnv are mutually exclusive", pc.Name)
	}
	if pc.APIKeyEnv != "" {
		value, ok := os.LookupEnv(pc.APIKeyEnv)
		if !ok || strings.TrimSpace(value) == "" {
			return ProviderConfig{}, fmt.Errorf("provider %q: apiKeyEnv %s is empty or unset", pc.Name, pc.APIKeyEnv)
		}
		pc.APIKey = strings.TrimSpace(value)
		pc.APIKeyEnv = ""
	}

	loopback := isLoopbackURL(pc.BaseURL)
	var allowed []string
	seen := make(map[string]bool, len(pc.AllowedDataClasses))
	for _, rawClass := range pc.AllowedDataClasses {
		class := strings.ToLower(strings.TrimSpace(rawClass))
		if class != DataClassPublic && class != DataClassInternal && class != DataClassSensitive {
			return ProviderConfig{}, fmt.Errorf("provider %q: allowedDataClasses contains unknown class %q", pc.Name, rawClass)
		}
		if !seen[class] {
			seen[class] = true
			allowed = append(allowed, class)
		}
	}
	if len(allowed) == 0 {
		if loopback {
			allowed = []string{DataClassPublic, DataClassInternal, DataClassSensitive}
		} else {
			// 非本机提供方默认只允许公开数据，内部与敏感数据必须显式授权。
			allowed = []string{DataClassPublic}
		}
	}
	hasSensitive := false
	for _, class := range allowed {
		if class == DataClassSensitive {
			hasSensitive = true
		}
	}
	if hasSensitive && !loopback {
		if !allowExternalSensitive {
			return ProviderConfig{}, fmt.Errorf("provider %q: allowedDataClasses includes \"sensitive\" for non-loopback provider %s; refusing to start without AllowExternalSensitive=true (METAWEAVE_AI_EMBEDDING_ALLOW_EXTERNAL_SENSITIVE)", pc.Name, pc.BaseURL)
		}
		if parsed.Scheme != "https" {
			return ProviderConfig{}, fmt.Errorf("provider %q: sensitive data to non-loopback provider requires https even with AllowExternalSensitive=true", pc.Name)
		}
	}
	pc.AllowedDataClasses = sortedDataClasses(seenToSet(allowed))
	return pc, nil
}

func seenToSet(classes []string) map[string]bool {
	set := make(map[string]bool, len(classes))
	for _, class := range classes {
		set[class] = true
	}
	return set
}

func isLoopbackURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
