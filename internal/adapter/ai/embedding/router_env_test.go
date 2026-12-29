package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

func lookupFromMap(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

// TestNewFromEnvRoutesEndToEnd 用两个真实的本机 HTTP 假提供方（httptest，走完整的
// 配置解析 → New → embedding.Client → HTTP 链路）验证分级路由、敏感隔离、优先级与
// 回退；不依赖外部网络或本机 Ollama。
func TestNewFromEnvRoutesEndToEnd(t *testing.T) {
	const dim = 64
	external := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		if req.Authorization != "Bearer e2e-key-from-env" || req.Model != "shared-model" {
			http.Error(w, "unexpected external request", http.StatusUnauthorized)
			return
		}
		writeFakeEmbedding(w, req.Input, dim, 50)
	})
	local := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		if req.Authorization != "" || req.Model != "shared-model" {
			http.Error(w, "unexpected local request", http.StatusBadRequest)
			return
		}
		writeFakeEmbedding(w, req.Input, dim, 10)
	})
	routes, err := json.Marshal([]map[string]any{
		{
			"name": "external", "provider": "openai", "baseUrl": external.baseURL(), "apiKeyEnv": "METAWEAVE_TEST_E2E_EXTERNAL_KEY",
			"model": "shared-model", "embeddingSpace": "e2e-space", "dim": dim, "timeout": "2s", "maxRetries": 0, "rpm": 0,
			"maxConcurrency": 2, "allowedDataClasses": []string{"public"}, "priority": 50, "enabled": true,
			"failureThreshold": 3, "cooldown": "1s",
		},
		{
			"name": "local", "provider": "ollama", "baseUrl": local.baseURL(), "model": "shared-model", "embeddingSpace": "e2e-space",
			"dim": dim, "timeout": "2s", "maxRetries": 0, "rpm": 0, "maxConcurrency": 2, "priority": 10, "enabled": true,
		},
	})
	if err != nil {
		t.Fatalf("marshal routes: %v", err)
	}
	env := map[string]string{
		"METAWEAVE_AI_EMBEDDING_PROVIDER":           "router",
		"METAWEAVE_AI_EMBEDDING_ROUTES":             string(routes),
		"METAWEAVE_TEST_E2E_EXTERNAL_KEY":           "e2e-key-from-env",
		"METAWEAVE_DATA_CLASSIFICATION":             "internal",
		"METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS": "",
	}
	lookup := lookupFromMap(env)

	parsed, err := ConfigFromEnv(lookup)
	if err != nil {
		t.Fatalf("ConfigFromEnv: %v", err)
	}
	if parsed == nil || len(parsed.Providers) != 2 || parsed.DefaultDataClass != DataClassInternal || parsed.AllowExternalSensitive {
		t.Fatalf("unexpected RouterConfig from env: %+v", parsed)
	}
	if parsed.Providers[0].APIKey != "e2e-key-from-env" || parsed.Providers[1].APIKey != "" {
		t.Fatalf("apiKeyEnv was not resolved into APIKey: %+v", parsed.Providers)
	}
	if parsed.Providers[1].AllowedDataClasses != nil {
		t.Fatalf("loopback default classes should be left to router defaults, got %v", parsed.Providers[1].AllowedDataClasses)
	}

	embedder, err := NewFromEnv(lookup)
	if err != nil {
		t.Fatalf("NewFromEnv: %v", err)
	}
	router, ok := embedder.(*Router)
	if !ok || router == nil {
		t.Fatalf("expected *Router, got %T", embedder)
	}
	classified, ok := embedder.(ClassifiedEmbedder)
	if !ok {
		t.Fatal("router must implement ClassifiedEmbedder")
	}
	if router.Model() != "shared-model" || router.Dimension() != dim {
		t.Fatalf("unexpected default route model/dim: %s/%d", router.Model(), router.Dimension())
	}
	ctx := context.Background()

	internalTexts := []string{"internal handbook page", "内部资料"}
	vectors, err := embedder.Embed(ctx, internalTexts)
	if err != nil {
		t.Fatalf("Embed default internal: %v", err)
	}
	if len(vectors) != 2 || len(vectors[0]) != dim || vectors[0][0] != 10+float32(len(internalTexts[0])) {
		t.Fatalf("default internal embedding should come from local provider, got %v", vectors)
	}
	if external.calls() != 0 || local.calls() != 1 {
		t.Fatalf("internal data leaked or missing: external=%d local=%d", external.calls(), local.calls())
	}

	sensitiveText := "sensitive internal record"
	vectors, err = classified.EmbedClass(ctx, []string{sensitiveText}, DataClassSensitive)
	if err != nil {
		t.Fatalf("EmbedClass sensitive: %v", err)
	}
	if vectors[0][0] != 10+float32(len(sensitiveText)) {
		t.Fatalf("sensitive embedding should come from local provider, got %v", vectors)
	}
	if external.calls() != 0 || local.calls() != 2 {
		t.Fatalf("sensitive data leaked to external provider: external=%d local=%d", external.calls(), local.calls())
	}

	publicText := "public marketing page"
	vectors, err = classified.EmbedClass(ctx, []string{publicText}, DataClassPublic)
	if err != nil {
		t.Fatalf("EmbedClass public: %v", err)
	}
	if len(vectors) != 1 || len(vectors[0]) != dim || vectors[0][0] != 50+float32(len(publicText)) {
		t.Fatalf("public embedding should prefer external provider, got %v", vectors)
	}
	if external.calls() != 1 || local.calls() != 2 {
		t.Fatalf("unexpected calls after public embedding: external=%d local=%d", external.calls(), local.calls())
	}
	if got := external.lastRequest(); got.Authorization != "Bearer e2e-key-from-env" || got.Model != "shared-model" {
		t.Fatalf("external request should carry resolved env key and model: %+v", got)
	}

	// 回退：外部提供方对本测试来说成功，但把本地假提供方关闭后，公开数据仍应命中外部，
	// 且内部数据绝不回退到外部。用一条新的路由配置验证公开数据在外部故障时回退到本地。
	failingExternal := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, _ recordedEmbeddingRequest, _ int) {
		http.Error(w, "external down", http.StatusServiceUnavailable)
	})
	fallbackEnv := map[string]string{
		"METAWEAVE_AI_EMBEDDING_PROVIDER": "router",
		"METAWEAVE_AI_EMBEDDING_ROUTES": string(mustJSON(t, []map[string]any{
			{
				"name": "external", "provider": "openai", "baseUrl": failingExternal.baseURL(), "apiKey": "fallback-key",
				"model": "shared-model", "dim": dim, "maxRetries": 0, "rpm": 0, "allowedDataClasses": []string{"public"}, "priority": 50, "enabled": true,
			},
			{
				"name": "local", "provider": "ollama", "baseUrl": local.baseURL(), "model": "shared-model", "dim": dim,
				"maxRetries": 0, "rpm": 0, "priority": 10, "enabled": true,
			},
		})),
	}
	fallbackRouter, err := NewFromEnv(lookupFromMap(fallbackEnv))
	if err != nil {
		t.Fatalf("NewFromEnv fallback: %v", err)
	}
	snap := fallbackRouter.(*Router).Snapshot()
	if got := snap.Classes[DataClassSensitive].Candidates; len(got) != 1 || got[0] != "local" {
		t.Fatalf("fallback config must only allow local for sensitive: %v", got)
	}
	beforeLocal := local.calls()
	vectors, err = fallbackRouter.(ClassifiedEmbedder).EmbedClass(ctx, []string{"public text"}, DataClassPublic)
	if err != nil {
		t.Fatalf("public fallback embed: %v", err)
	}
	if vectors[0][0] != 10+float32(len("public text")) {
		t.Fatalf("public text should fall back to local after external 503, got %v", vectors)
	}
	if failingExternal.calls() != 1 || local.calls() != beforeLocal+1 {
		t.Fatalf("unexpected fallback calls: external=%d local delta=%d", failingExternal.calls(), local.calls()-beforeLocal)
	}
	snap = fallbackRouter.(*Router).Snapshot()
	if snap.Fallbacks != 1 || snap.Requests != 1 || snap.Failures != 0 {
		t.Fatalf("unexpected fallback snapshot: %+v", snap)
	}
	// 敏感数据只走本地：即便外部故障，也不能把敏感数据送给外部“重试”。
	beforeExternal := failingExternal.calls()
	beforeLocal = local.calls()
	vectors, err = fallbackRouter.(ClassifiedEmbedder).EmbedClass(ctx, []string{"sensitive text"}, DataClassSensitive)
	if err != nil || vectors[0][0] != 10+float32(len("sensitive text")) {
		t.Fatalf("sensitive fallback route mismatch: vectors=%v err=%v", vectors, err)
	}
	if failingExternal.calls() != beforeExternal || local.calls() != beforeLocal+1 {
		t.Fatalf("sensitive call must stay local: external delta=%d local delta=%d", failingExternal.calls()-beforeExternal, local.calls()-beforeLocal)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

func TestNewFromEnvLegacySingleProviderStillWorks(t *testing.T) {
	const dim = 64
	legacy := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		if req.Authorization != "Bearer legacy-key" || req.Model != "legacy-model" {
			http.Error(w, "unexpected legacy request", http.StatusUnauthorized)
			return
		}
		writeFakeEmbedding(w, req.Input, dim, 3)
	})
	lookup := lookupFromMap(map[string]string{
		"METAWEAVE_AI_EMBEDDING_PROVIDER": "openai",
		"METAWEAVE_AI_EMBEDDING_BASE_URL": legacy.baseURL(),
		"METAWEAVE_AI_EMBEDDING_API_KEY":  "legacy-key",
		"METAWEAVE_AI_EMBEDDING_MODEL":    "legacy-model",
		"METAWEAVE_AI_EMBEDDING_DIM":      fmt.Sprintf("%d", dim),
		"METAWEAVE_AI_EMBEDDING_TIMEOUT":  "5s",
	})
	routerCfg, err := ConfigFromEnv(lookup)
	if err != nil {
		t.Fatalf("ConfigFromEnv legacy: %v", err)
	}
	if routerCfg != nil {
		t.Fatalf("legacy single provider env should not produce router config, got %+v", routerCfg)
	}
	embedder, err := NewFromEnv(lookup)
	if err != nil {
		t.Fatalf("NewFromEnv legacy: %v", err)
	}
	if embedder == nil {
		t.Fatal("legacy single provider should return an embedder")
	}
	if _, isRouter := embedder.(*Router); isRouter {
		t.Fatal("legacy single provider must keep using the original New implementation")
	}
	text := "legacy call"
	vectors, err := embedder.Embed(context.Background(), []string{text})
	if err != nil {
		t.Fatalf("legacy embed: %v", err)
	}
	if len(vectors) != 1 || len(vectors[0]) != dim || vectors[0][0] != 3+float32(len(text)) {
		t.Fatalf("unexpected legacy vectors: %v", vectors)
	}
	if legacy.calls() != 1 || legacy.lastRequest().Model != "legacy-model" || legacy.lastRequest().Authorization != "Bearer legacy-key" {
		t.Fatalf("unexpected legacy request: calls=%d last=%+v", legacy.calls(), legacy.lastRequest())
	}
}

func TestNewFromEnvLegacyOllamaAndUnconfigured(t *testing.T) {
	const dim = 64
	ollama := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, dim, 5)
	})
	lookup := lookupFromMap(map[string]string{
		"METAWEAVE_AI_EMBEDDING_PROVIDER": "ollama",
		"METAWEAVE_AI_EMBEDDING_BASE_URL": ollama.baseURL(),
		"METAWEAVE_AI_EMBEDDING_MODEL":    "nomic-embed-text",
		"METAWEAVE_AI_EMBEDDING_DIM":      fmt.Sprintf("%d", dim),
	})
	embedder, err := NewFromEnv(lookup)
	if err != nil {
		t.Fatalf("NewFromEnv legacy ollama: %v", err)
	}
	if embedder == nil {
		t.Fatal("legacy ollama should return an embedder")
	}
	text := "legacy ollama text"
	vectors, err := embedder.Embed(context.Background(), []string{text})
	if err != nil {
		t.Fatalf("legacy ollama embed: %v", err)
	}
	if len(vectors) != 1 || len(vectors[0]) != dim || vectors[0][0] != 5+float32(len(text)) {
		t.Fatalf("unexpected legacy ollama vectors: %v", vectors)
	}
	if got := ollama.lastRequest(); got.Authorization != "" || got.Model != "nomic-embed-text" {
		t.Fatalf("unexpected legacy ollama request: %+v", got)
	}

	unconfigured, err := NewFromEnv(lookupFromMap(map[string]string{}))
	if err != nil {
		t.Fatalf("NewFromEnv unconfigured: %v", err)
	}
	if unconfigured != nil {
		t.Fatalf("unconfigured embedding should stay nil, got %T", unconfigured)
	}
	cfg, err := ConfigFromEnv(lookupFromMap(map[string]string{}))
	if err != nil || cfg != nil {
		t.Fatalf("ConfigFromEnv unconfigured should be (nil,nil), got %+v, %v", cfg, err)
	}
}

func TestNewFromEnvRouterProviderWithoutRoutesFails(t *testing.T) {
	for name, lookup := range map[string]func(string) (string, bool){
		"NewFromEnv":    lookupFromMap(map[string]string{"METAWEAVE_AI_EMBEDDING_PROVIDER": "router"}),
		"ConfigFromEnv": lookupFromMap(map[string]string{"METAWEAVE_AI_EMBEDDING_PROVIDER": "router"}),
	} {
		t.Run(name, func(t *testing.T) {
			var err error
			if name == "NewFromEnv" {
				_, err = NewFromEnv(lookup)
			} else {
				_, err = ConfigFromEnv(lookup)
			}
			if err == nil || !strings.Contains(err.Error(), "requires METAWEAVE_AI_EMBEDDING_ROUTES") {
				t.Fatalf("expected explicit missing routes error, got %v", err)
			}
		})
	}
}

func TestNewFromEnvForwardsRouterOptions(t *testing.T) {
	const dim = 64
	provider := newFakeEmbeddingProvider(t, func(w http.ResponseWriter, _ *http.Request, req recordedEmbeddingRequest, _ int) {
		writeFakeEmbedding(w, req.Input, dim, 1)
	})
	routes, err := json.Marshal([]map[string]any{{
		"name": "local", "provider": "ollama", "baseUrl": provider.baseURL(),
		"model": "m", "dim": dim, "maxRetries": 0, "rpm": 0, "enabled": true,
	}})
	if err != nil {
		t.Fatalf("marshal routes: %v", err)
	}
	lookup := lookupFromMap(map[string]string{
		"METAWEAVE_AI_EMBEDDING_PROVIDER": "router",
		"METAWEAVE_AI_EMBEDDING_ROUTES":   string(routes),
	})
	registry := metrics.NewRegistry()
	embedder, err := NewFromEnv(lookup, WithMetrics(registry))
	if err != nil {
		t.Fatalf("NewFromEnv with options: %v", err)
	}
	router, ok := embedder.(*Router)
	if !ok {
		t.Fatalf("expected *Router, got %T", embedder)
	}
	if _, err := router.EmbedClass(context.Background(), []string{"hello"}, DataClassInternal); err != nil {
		t.Fatalf("embed: %v", err)
	}
	var rendered bytes.Buffer
	if err := registry.Write(&rendered); err != nil {
		t.Fatalf("write metrics: %v", err)
	}
	if !strings.Contains(rendered.String(), `metaweave_ai_embedding_requests_total{data_class="internal",result="success"} 1`) {
		t.Fatalf("WithMetrics option was not applied through NewFromEnv: %s", rendered.String())
	}
}
