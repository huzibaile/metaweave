package gateway

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

type fakeProvider struct {
	name      string
	calls     int
	responses []fakeResult
	block     bool
	err       error
}

type fakeResult struct {
	response domainai.CompletionResponse
	err      error
}

func (f *fakeProvider) Name() string { return f.name }

func (f *fakeProvider) Complete(ctx context.Context, request domainai.CompletionRequest) (domainai.CompletionResponse, error) {
	f.calls++
	if f.block {
		<-ctx.Done()
		return domainai.CompletionResponse{}, ctx.Err()
	}
	if len(f.responses) == 0 {
		if f.err != nil {
			return domainai.CompletionResponse{}, f.err
		}
		return domainai.CompletionResponse{Text: "ok", Provider: f.name, Model: request.Model}, nil
	}
	result := f.responses[0]
	if len(f.responses) > 1 {
		f.responses = f.responses[1:]
	}
	return result.response, result.err
}

func testEntry(spec ProviderSpec, provider provider, classes ...domainai.DataClassification) *providerEntry {
	allowed := make(map[domainai.DataClassification]bool)
	if len(classes) == 0 {
		allowed[domainai.DataClassPublic] = true
		allowed[domainai.DataClassInternal] = true
	}
	for _, class := range classes {
		allowed[class] = true
	}
	return &providerEntry{provider: provider, spec: spec, allowed: allowed}
}

func testGateway(entries ...*providerEntry) *Gateway {
	g := New(nil, WithDefaultTimeout(2*time.Second), WithCircuitCooldown(time.Minute))
	for _, entry := range entries {
		g.providers = append(g.providers, entry)
		for capability := range entry.spec.Models {
			g.routes[capability] = append(g.routes[capability], entry)
		}
	}
	return g
}

func TestCompleteRoutesByCapabilityAndDataClass(t *testing.T) {
	provider := &fakeProvider{name: "local"}
	g := testGateway(testEntry(ProviderSpec{Name: "local", Models: map[string]string{"text.classify": "qwen2.5-7b"}}, provider))

	response, err := g.Complete(context.Background(), domainai.CompletionRequest{
		Capability: "text.classify",
		DataClass:  domainai.DataClassInternal,
	})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if response.Text != "ok" || response.Provider != "local" || response.Model != "qwen2.5-7b" {
		t.Fatalf("unexpected response: %+v", response)
	}

	if _, err := g.Complete(context.Background(), domainai.CompletionRequest{Capability: "text.summarize"}); !errors.Is(err, domainai.ErrNoRoute) {
		t.Fatalf("expected no route, got %v", err)
	}
}

func TestCompleteRejectsDataClassWithoutAllowedProvider(t *testing.T) {
	provider := &fakeProvider{name: "public-only"}
	g := testGateway(testEntry(ProviderSpec{Name: "public-only", Models: map[string]string{"text.extract": "small"}}, provider, domainai.DataClassPublic))

	_, err := g.Complete(context.Background(), domainai.CompletionRequest{
		Capability: "text.extract",
		DataClass:  domainai.DataClassSensitive,
	})
	if !errors.Is(err, domainai.ErrClassificationDenied) {
		t.Fatalf("expected classification denial, got %v", err)
	}
	if provider.calls != 0 {
		t.Fatalf("provider must not be called for denied classification, got %d calls", provider.calls)
	}
}

func TestCompleteRetriesRetryableFailures(t *testing.T) {
	provider := &fakeProvider{
		name: "flaky",
		responses: []fakeResult{
			{err: &ProviderError{Kind: domainai.ErrUnavailable, Retryable: true}},
			{response: domainai.CompletionResponse{Text: "recovered", Provider: "flaky"}},
		},
	}
	g := testGateway(testEntry(ProviderSpec{Name: "flaky", Models: map[string]string{"text.extract": "m"}, MaxRetries: 1}, provider))

	response, err := g.Complete(context.Background(), domainai.CompletionRequest{Capability: "text.extract"})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if response.Text != "recovered" || provider.calls != 2 {
		t.Fatalf("expected retry to succeed, calls=%d response=%+v", provider.calls, response)
	}
}

func TestCompleteDoesNotRetryPermanentFailure(t *testing.T) {
	provider := &fakeProvider{name: "broken", err: &ProviderError{Kind: domainai.ErrUnavailable, Retryable: false}}
	g := testGateway(testEntry(ProviderSpec{Name: "broken", Models: map[string]string{"text.extract": "m"}, MaxRetries: 3}, provider))

	_, err := g.Complete(context.Background(), domainai.CompletionRequest{Capability: "text.extract"})
	if !errors.Is(err, domainai.ErrUnavailable) {
		t.Fatalf("expected unavailable, got %v", err)
	}
	if provider.calls != 1 {
		t.Fatalf("permanent failure must not retry, got %d calls", provider.calls)
	}
}

func TestCompleteOpensCircuitAfterRepeatedFailures(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	provider := &fakeProvider{name: "down", err: &ProviderError{Kind: domainai.ErrUnavailable, Retryable: false}}
	g := testGateway(testEntry(ProviderSpec{Name: "down", Models: map[string]string{"text.extract": "m"}}, provider))
	g.now = func() time.Time { return now }

	for attempt := 0; attempt < breakerThreshold; attempt++ {
		if _, err := g.Complete(context.Background(), domainai.CompletionRequest{Capability: "text.extract"}); !errors.Is(err, domainai.ErrUnavailable) {
			t.Fatalf("attempt %d: expected unavailable, got %v", attempt, err)
		}
	}
	if provider.calls != breakerThreshold {
		t.Fatalf("expected %d calls before circuit opens, got %d", breakerThreshold, provider.calls)
	}

	if _, err := g.Complete(context.Background(), domainai.CompletionRequest{Capability: "text.extract"}); !errors.Is(err, domainai.ErrUnavailable) {
		t.Fatalf("expected circuit-open unavailability, got %v", err)
	}
	if provider.calls != breakerThreshold {
		t.Fatalf("open circuit must not call provider, got %d calls", provider.calls)
	}

	now = now.Add(time.Minute + time.Second)
	provider.err = nil
	provider.responses = nil
	if _, err := g.Complete(context.Background(), domainai.CompletionRequest{Capability: "text.extract"}); err != nil {
		t.Fatalf("expected half-open retry to succeed: %v", err)
	}
}

func TestCompleteMapsAttemptTimeout(t *testing.T) {
	provider := &fakeProvider{name: "slow", block: true}
	g := testGateway(testEntry(ProviderSpec{Name: "slow", Models: map[string]string{"text.extract": "m"}, Timeout: 10 * time.Millisecond}, provider))

	started := time.Now()
	_, err := g.Complete(context.Background(), domainai.CompletionRequest{Capability: "text.extract"})
	if !errors.Is(err, domainai.ErrTimeout) {
		t.Fatalf("expected timeout, got %v", err)
	}
	if time.Since(started) > time.Second {
		t.Fatalf("timeout took too long: %s", time.Since(started))
	}
}

func TestCompleteRecordsMetrics(t *testing.T) {
	registry := metrics.NewRegistry()
	provider := &fakeProvider{name: "local"}
	g := New([]ProviderSpec{{Name: "local", BaseURL: "http://127.0.0.1:1/v1", Models: map[string]string{"text.extract": "m"}}}, WithMetrics(registry))
	g.providers = []*providerEntry{testEntry(ProviderSpec{Name: "local", Models: map[string]string{"text.extract": "m"}}, provider)}
	g.routes = map[string][]*providerEntry{"text.extract": g.providers}

	if _, err := g.Complete(context.Background(), domainai.CompletionRequest{Capability: "text.extract"}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	var output strings.Builder
	if err := registry.Write(&output); err != nil {
		t.Fatalf("write metrics: %v", err)
	}
	if !strings.Contains(output.String(), "metaweave_ai_requests_total") ||
		!strings.Contains(output.String(), `outcome="success"`) {
		t.Fatalf("expected success metric, got:\n%s", output.String())
	}
}

func TestDecodeJSONObjectToleratesFences(t *testing.T) {
	object, err := decodeJSONObject("```json\n{\"category\":\"repair\"}\n```")
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if object["category"] != "repair" {
		t.Fatalf("unexpected object: %v", object)
	}
	if _, err := decodeJSONObject("not json"); err == nil {
		t.Fatal("expected invalid json to fail")
	}
}
