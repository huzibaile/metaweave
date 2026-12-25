package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadEmbeddingRoutesFromEnv(t *testing.T) {
	routes := `[
		{"name":"local-ollama","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1/","model":"bge-m3","dim":1024,"timeout":"15s","rpm":120,"maxConcurrency":2,"priority":100,"maxRetries":2,"failureThreshold":4,"cooldown":"45s","apiKeyEnv":"LOCAL_EMBED_KEY"},
		{"name":"public-ext","provider":"openai-compatible","baseUrl":"https://api.example.com/v1","model":"text-embedding-3-large","dim":3072,"apiKeyEnv":"EXT_EMBED_KEY","allowedDataClasses":["public"],"priority":10},
		{"name":"disabled","provider":"openai","baseUrl":"https://disabled.example.com/v1","model":"m","dim":768,"enabled":false}
	]`
	cfg, err := LoadEmbeddingFromEnv(environment(map[string]string{
		"METAWEAVE_AI_EMBEDDING_PROVIDER": "router",
		"METAWEAVE_AI_EMBEDDING_ROUTES":   routes,
		"METAWEAVE_DATA_CLASSIFICATION":   "Sensitive",
		"LOCAL_EMBED_KEY":                 "local-secret",
		"EXT_EMBED_KEY":                   "ext-secret",
	}))
	if err != nil {
		t.Fatalf("load routes: %v", err)
	}
	if cfg == nil || cfg.Provider != "router" || len(cfg.Routes) != 3 {
		t.Fatalf("unexpected routed config: %+v", cfg)
	}
	if cfg.DefaultDataClass != "sensitive" || cfg.AllowExternalSensitive {
		t.Fatalf("unexpected default class / external-sensitive flag: %+v", cfg)
	}
	local := cfg.Routes[0]
	if local.Name != "local-ollama" || local.Provider != "ollama" || local.BaseURL != "http://127.0.0.1:11434/v1" {
		t.Fatalf("unexpected local route backend: %+v", local)
	}
	if local.Model != "bge-m3" || local.Dim != 1024 || local.Timeout != 15*time.Second || local.RPM != 120 ||
		local.MaxConcurrency != 2 || local.Priority != 100 || local.MaxRetries != 2 ||
		local.FailureThreshold != 4 || local.Cooldown != 45*time.Second || !local.Enabled || local.APIKey != "local-secret" {
		t.Fatalf("unexpected local route settings: %+v", local)
	}
	if local.EmbeddingSpace != "bge-m3" {
		t.Fatalf("embeddingSpace should default to model, got %q", local.EmbeddingSpace)
	}
	if len(local.AllowedDataClasses) != 0 {
		t.Fatalf("unset allowedDataClasses should stay nil for router-side loopback defaults, got %v", local.AllowedDataClasses)
	}
	external := cfg.Routes[1]
	if external.Provider != "openai-compatible" || external.APIKey != "ext-secret" ||
		len(external.AllowedDataClasses) != 1 || external.AllowedDataClasses[0] != "public" {
		t.Fatalf("unexpected external route: %+v", external)
	}
	if external.Timeout != 20*time.Second || external.MaxRetries != 1 || external.RPM != 600 ||
		external.MaxConcurrency != 4 || external.FailureThreshold != 3 || external.Cooldown != 30*time.Second || !external.Enabled {
		t.Fatalf("route defaults mismatch: %+v", external)
	}
	disabled := cfg.Routes[2]
	if disabled.Enabled {
		t.Fatal("expected explicit enabled=false to be preserved")
	}
}

func TestLoadEmbeddingRoutesAliasAndDefaults(t *testing.T) {
	routes := `[{"name":"local","provider":"ollama","baseUrl":"http://localhost:11434/v1","model":"bge-m3","dim":1024}]`
	cfg, err := LoadEmbeddingFromEnv(environment(map[string]string{
		"METAWEAVE_AI_EMBEDDING_PROVIDERS": routes,
	}))
	if err != nil {
		t.Fatalf("load routes alias: %v", err)
	}
	if cfg == nil || len(cfg.Routes) != 1 || cfg.DefaultDataClass != "internal" {
		t.Fatalf("unexpected alias config: %+v", cfg)
	}
	if cfg.AllowExternalSensitive {
		t.Fatal("external sensitive must be off by default")
	}
}

func TestLoadEmbeddingLegacyEnvironmentUnchanged(t *testing.T) {
	cfg, err := LoadEmbeddingFromEnv(environment(map[string]string{
		"METAWEAVE_AI_EMBEDDING_PROVIDER": "openai-compatible",
		"METAWEAVE_AI_EMBEDDING_BASE_URL": "https://embedding.example.com/v1",
		"METAWEAVE_AI_EMBEDDING_API_KEY":  "legacy-key",
		"METAWEAVE_AI_EMBEDDING_MODEL":    "legacy-model",
		"METAWEAVE_AI_EMBEDDING_TIMEOUT":  "25s",
	}))
	if err != nil {
		t.Fatalf("legacy embedding config: %v", err)
	}
	if cfg == nil || cfg.Provider != "openai-compatible" || cfg.BaseURL != "https://embedding.example.com/v1" ||
		cfg.APIKey != "legacy-key" || cfg.Model != "legacy-model" || cfg.Dim != 1024 || cfg.Timeout != 25*time.Second {
		t.Fatalf("legacy config changed: %+v", cfg)
	}
	if len(cfg.Routes) != 0 || cfg.DefaultDataClass != "" || cfg.AllowExternalSensitive {
		t.Fatalf("legacy config should not populate router fields: %+v", cfg)
	}

	none, err := LoadEmbeddingFromEnv(environment(map[string]string{}))
	if err != nil || none != nil {
		t.Fatalf("expected (nil,nil) when embedding env is absent, got %+v, %v", none, err)
	}
}

func TestLoadEmbeddingRoutesValidation(t *testing.T) {
	minimal := `{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024}`
	cases := []struct {
		name        string
		env         map[string]string
		expectError string
	}{
		{
			name:        "router without routes",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_PROVIDER": "router"},
			expectError: "requires METAWEAVE_AI_EMBEDDING_ROUTES",
		},
		{
			name: "provider and routes conflict",
			env: map[string]string{
				"METAWEAVE_AI_EMBEDDING_PROVIDER": "openai",
				"METAWEAVE_AI_EMBEDDING_ROUTES":   "[" + minimal + "]",
			},
			expectError: `must be "router"`,
		},
		{
			name: "legacy base url combined with routes",
			env: map[string]string{
				"METAWEAVE_AI_EMBEDDING_ROUTES":   "[" + minimal + "]",
				"METAWEAVE_AI_EMBEDDING_BASE_URL": "http://127.0.0.1:11434/v1",
			},
			expectError: "cannot be combined with METAWEAVE_AI_EMBEDDING_ROUTES",
		},
		{
			name: "both route variables differ",
			env: map[string]string{
				"METAWEAVE_AI_EMBEDDING_ROUTES":    "[" + minimal + "]",
				"METAWEAVE_AI_EMBEDDING_PROVIDERS": "[]",
			},
			expectError: "both set with different values",
		},
		{
			name:        "invalid json",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":`},
			expectError: "must be a valid JSON array",
		},
		{
			name:        "empty array",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[]`},
			expectError: "at least one provider",
		},
		{
			name:        "invalid default class",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": "[" + minimal + "]", "METAWEAVE_DATA_CLASSIFICATION": "secret"},
			expectError: "must be one of public, internal, sensitive",
		},
		{
			name:        "invalid enable external flag",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": "[" + minimal + "]", "METAWEAVE_AI_EMBEDDING_ALLOW_EXTERNAL_SENSITIVE": "maybe"},
			expectError: "must be true or false",
		},
		{
			name:        "missing name",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024}]`},
			expectError: "name is required",
		},
		{
			name:        "invalid name characters",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"bad name","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024}]`},
			expectError: "name must match",
		},
		{
			name:        "duplicate name",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": "[" + minimal + "," + strings.Replace(minimal, `"local"`, `"LOCAL"`, 1) + "]"},
			expectError: "duplicated",
		},
		{
			name:        "invalid provider name",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"Bad Provider","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024}]`},
			expectError: "provider must match",
		},
		{
			name:        "relative base url",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"127.0.0.1:11434/v1","model":"bge-m3","dim":1024}]`},
			expectError: "absolute http(s) URL",
		},
		{
			name:        "missing model",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","dim":1024}]`},
			expectError: "model is required",
		},
		{
			name:        "dimension out of range",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":16}]`},
			expectError: "dim must be an integer between 64 and 4096",
		},
		{
			name:        "invalid timeout",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"timeout":"fast"}]`},
			expectError: "timeout",
		},
		{
			name:        "timeout out of range",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"timeout":"500ms"}]`},
			expectError: "between 1s and 2m0s",
		},
		{
			name:        "max retries out of range",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"maxRetries":9}]`},
			expectError: "maxRetries must be between 0 and 5",
		},
		{
			name:        "rpm negative",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"rpm":-1}]`},
			expectError: "rpm must be between 0",
		},
		{
			name:        "max concurrency zero",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"maxConcurrency":0}]`},
			expectError: "maxConcurrency must be between 1 and 256",
		},
		{
			name:        "failure threshold zero",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"failureThreshold":0}]`},
			expectError: "failureThreshold must be between 1 and 100",
		},
		{
			name:        "unknown data class",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"allowedDataClasses":["public","secret"]}]`},
			expectError: `unknown class "secret"`,
		},
		{
			name:        "apiKey and apiKeyEnv both set",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"apiKey":"inline","apiKeyEnv":"EMBED_KEY"}]`},
			expectError: "mutually exclusive",
		},
		{
			name:        "apiKeyEnv unset",
			env:         map[string]string{"METAWEAVE_AI_EMBEDDING_ROUTES": `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"apiKeyEnv":"EMBED_MISSING_KEY"}]`},
			expectError: "EMBED_MISSING_KEY",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := LoadEmbeddingFromEnv(environment(tc.env))
			if err == nil {
				t.Fatalf("expected error containing %q, got config %+v", tc.expectError, cfg)
			}
			if !strings.Contains(err.Error(), tc.expectError) {
				t.Fatalf("expected error containing %q, got %q", tc.expectError, err.Error())
			}
		})
	}
}

func TestLoadEmbeddingRoutesDeduplicatesClassesAndResolvesKey(t *testing.T) {
	routes := `[{"name":"local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"allowedDataClasses":["internal","PUBLIC","internal","sensitive"],"apiKeyEnv":"LOCAL_KEY","embeddingSpace":"shared-space"}]`
	cfg, err := LoadEmbeddingFromEnv(environment(map[string]string{
		"METAWEAVE_AI_EMBEDDING_ROUTES": routes,
		"LOCAL_KEY":                     "resolved-secret",
	}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	route := cfg.Routes[0]
	if len(route.AllowedDataClasses) != 3 || route.AllowedDataClasses[0] != "public" || route.AllowedDataClasses[1] != "internal" || route.AllowedDataClasses[2] != "sensitive" {
		t.Fatalf("expected deduplicated, canonical classes, got %v", route.AllowedDataClasses)
	}
	if route.APIKey != "resolved-secret" || route.EmbeddingSpace != "shared-space" {
		t.Fatalf("unexpected resolved route: %+v", route)
	}
}
