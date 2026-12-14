// Package gateway 实现模型网关：能力路由、数据分级、超时、
// 有限重试、熔断与调用指标。
//
// 网关只负责稳定、可观测地调用模型，不决定业务权限；权限与
// 人工确认由应用服务在调用前完成。
package gateway

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

const (
	// breakerThreshold 是触发熔断的连续失败次数。
	breakerThreshold = 3
	// 重试退避的基数与上限。
	retryBaseDelay = 100 * time.Millisecond
	retryMaxDelay  = time.Second
)

// ProviderSpec 是一个模型服务提供方的静态配置。
type ProviderSpec struct {
	// Name 是提供方名称，参与指标与熔断键。
	Name string
	// BaseURL 是 OpenAI 兼容接口的基址，例如 https://host/v1。
	BaseURL string
	// APIKey 是访问密钥；为空表示无需认证。
	APIKey string
	// Models 是“逻辑能力 → 模型名”的路由表。
	Models map[string]string
	// AllowedDataClasses 是允许经该提供方处理的数据等级；
	// 为空时只允许 public 与 internal。
	AllowedDataClasses []domainai.DataClassification
	// Timeout 是单次尝试的超时；零值使用网关默认值。
	Timeout time.Duration
	// MaxRetries 是单次调用中的额外重试次数。
	MaxRetries int
}

// ProviderError 描述模型服务返回的可分类错误。
type ProviderError struct {
	// Kind 是稳定错误类型，供网关与上层映射。
	Kind error
	// Retryable 表示同类调用是否值得重试。
	Retryable bool
	// Err 是底层原因。
	Err error
}

// Error 实现 error 接口。
func (e *ProviderError) Error() string {
	if e.Err == nil {
		return e.Kind.Error()
	}
	return fmt.Sprintf("%s: %v", e.Kind, e.Err)
}

// Unwrap 返回底层原因。
func (e *ProviderError) Unwrap() error {
	return e.Err
}

// Option 定制网关行为。
type Option func(*Gateway)

// WithMetrics 注入指标登记表。
func WithMetrics(registry *metrics.Registry) Option {
	return func(g *Gateway) { g.registry = registry }
}

// WithCircuitCooldown 设置熔断打开后的冷却时长。
func WithCircuitCooldown(cooldown time.Duration) Option {
	return func(g *Gateway) {
		if cooldown > 0 {
			g.cooldown = cooldown
		}
	}
}

// WithDefaultTimeout 设置单次模型尝试的默认超时。
func WithDefaultTimeout(timeout time.Duration) Option {
	return func(g *Gateway) {
		if timeout > 0 {
			g.defaultTimeout = timeout
		}
	}
}

// WithClock 注入时钟，便于测试熔断状态。
func WithClock(now func() time.Time) Option {
	return func(g *Gateway) {
		if now != nil {
			g.now = now
		}
	}
}

// Gateway 按能力与数据等级路由模型调用。
type Gateway struct {
	providers      []*providerEntry
	routes         map[string][]*providerEntry
	registry       *metrics.Registry
	cooldown       time.Duration
	defaultTimeout time.Duration
	now            func() time.Time

	mu       sync.Mutex
	breakers map[string]*breaker
}

type provider interface {
	Name() string
	Complete(ctx context.Context, request domainai.CompletionRequest) (domainai.CompletionResponse, error)
}

type providerEntry struct {
	provider provider
	spec     ProviderSpec
	allowed  map[domainai.DataClassification]bool
}

type breaker struct {
	failures  int
	openUntil time.Time
}

// New 根据提供方配置创建网关。
func New(specs []ProviderSpec, opts ...Option) *Gateway {
	g := &Gateway{
		routes:         make(map[string][]*providerEntry),
		cooldown:       30 * time.Second,
		defaultTimeout: 15 * time.Second,
		now:            time.Now,
		breakers:       make(map[string]*breaker),
	}
	for _, opt := range opts {
		opt(g)
	}
	for _, spec := range specs {
		allowed := make(map[domainai.DataClassification]bool)
		if len(spec.AllowedDataClasses) == 0 {
			allowed[domainai.DataClassPublic] = true
			allowed[domainai.DataClassInternal] = true
		} else {
			for _, class := range spec.AllowedDataClasses {
				allowed[class] = true
			}
		}
		entry := &providerEntry{
			spec:     spec,
			allowed:  allowed,
			provider: newOpenAIProvider(spec.Name, spec.BaseURL, spec.APIKey, spec.Timeout),
		}
		g.providers = append(g.providers, entry)
		for capability := range spec.Models {
			g.routes[capability] = append(g.routes[capability], entry)
		}
	}
	return g
}

// Enabled 报告是否配置了任何模型路由。
func (g *Gateway) Enabled() bool {
	return len(g.providers) > 0 && len(g.routes) > 0
}

// Complete 按能力与数据等级选择模型，执行有限重试并维护熔断状态。
func (g *Gateway) Complete(ctx context.Context, request domainai.CompletionRequest) (domainai.CompletionResponse, error) {
	if len(g.providers) == 0 {
		return domainai.CompletionResponse{}, domainai.ErrNoRoute
	}
	entries := g.routes[request.Capability]
	if len(entries) == 0 {
		return domainai.CompletionResponse{}, domainai.ErrNoRoute
	}
	// 未声明数据等级时按 internal 处理，避免空值绕过分级校验。
	if !request.DataClass.Valid() {
		request.DataClass = domainai.DataClassInternal
	}

	var lastErr error
	classificationDenied := false
	for _, entry := range entries {
		if !entry.allowed[request.DataClass] {
			classificationDenied = true
			g.record(request.Capability, entry.spec.Name, "", "classification_denied")
			continue
		}
		model := entry.spec.Models[request.Capability]
		if g.circuitOpen(entry.spec.Name) {
			g.record(request.Capability, entry.spec.Name, model, "circuit_open")
			lastErr = domainai.ErrUnavailable
			continue
		}

		attempts := entry.spec.MaxRetries + 1
		for attempt := 0; attempt < attempts; attempt++ {
			if attempt > 0 {
				if err := sleepContext(ctx, retryDelay(attempt)); err != nil {
					return domainai.CompletionResponse{}, err
				}
			}
			attemptRequest := request
			attemptRequest.Model = model

			attemptContext, cancel := context.WithTimeout(ctx, g.timeoutFor(entry.spec))
			started := g.now()
			response, err := entry.provider.Complete(attemptContext, attemptRequest)
			cancel()
			elapsed := g.now().Sub(started)
			if err == nil {
				g.recordDuration(request.Capability, entry.spec.Name, model, elapsed)
				g.record(request.Capability, entry.spec.Name, model, "success")
				g.resetBreaker(entry.spec.Name)
				return response, nil
			}

			kind, retryable := classify(err)
			g.record(request.Capability, entry.spec.Name, model, outcomeName(kind))
			if ctx.Err() != nil {
				return domainai.CompletionResponse{}, ctx.Err()
			}
			lastErr = kind
			if !retryable {
				break
			}
		}
		g.failBreaker(entry.spec.Name)
	}

	if lastErr == nil {
		if classificationDenied {
			return domainai.CompletionResponse{}, domainai.ErrClassificationDenied
		}
		return domainai.CompletionResponse{}, domainai.ErrNoRoute
	}
	return domainai.CompletionResponse{}, lastErr
}

func (g *Gateway) timeoutFor(spec ProviderSpec) time.Duration {
	if spec.Timeout > 0 {
		return spec.Timeout
	}
	return g.defaultTimeout
}

func (g *Gateway) circuitOpen(name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.breakers[name]
	if !ok || state.openUntil.IsZero() {
		return false
	}
	if g.now().Before(state.openUntil) {
		return true
	}
	// 冷却结束进入半开状态：允许再次尝试。
	state.failures = 0
	state.openUntil = time.Time{}
	g.setGauge(name, 0)
	return false
}

func (g *Gateway) failBreaker(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.breakers[name]
	if !ok {
		state = &breaker{}
		g.breakers[name] = state
	}
	state.failures++
	if state.failures >= breakerThreshold {
		state.openUntil = g.now().Add(g.cooldown)
		g.setGauge(name, 1)
	}
}

func (g *Gateway) resetBreaker(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.breakers[name]
	if !ok {
		return
	}
	state.failures = 0
	state.openUntil = time.Time{}
	g.setGauge(name, 0)
}

func (g *Gateway) setGauge(name string, value float64) {
	if g.registry == nil {
		return
	}
	g.registry.Set("metaweave_ai_circuit_open", "模型提供方熔断状态（1=打开）", value,
		map[string]string{"provider": name})
}

func (g *Gateway) record(capability, providerName, model, outcome string) {
	if g.registry == nil {
		return
	}
	g.registry.Inc("metaweave_ai_requests_total", "模型调用次数",
		map[string]string{"capability": capability, "provider": providerName, "model": model, "outcome": outcome})
}

func (g *Gateway) recordDuration(capability, providerName, model string, elapsed time.Duration) {
	if g.registry == nil {
		return
	}
	g.registry.Observe("metaweave_ai_request_duration_seconds", "模型调用耗时",
		elapsed.Seconds(), map[string]string{"capability": capability, "provider": providerName, "model": model})
}

func classify(err error) (error, bool) {
	var providerError *ProviderError
	if errors.As(err, &providerError) {
		return providerError.Kind, providerError.Retryable
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return domainai.ErrTimeout, true
	}
	return domainai.ErrUnavailable, false
}

func outcomeName(kind error) string {
	switch {
	case errors.Is(kind, domainai.ErrTimeout):
		return "timeout"
	case errors.Is(kind, domainai.ErrRateLimited):
		return "rate_limited"
	case errors.Is(kind, domainai.ErrInvalidResponse):
		return "invalid_response"
	case errors.Is(kind, domainai.ErrClassificationDenied):
		return "classification_denied"
	default:
		return "unavailable"
	}
}

func retryDelay(attempt int) time.Duration {
	delay := retryBaseDelay
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= retryMaxDelay {
			return retryMaxDelay
		}
	}
	return delay
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
