package config

import (
	"strings"
	"testing"
	"time"
)

const validDatabaseURL = "postgresql://metaweave:local-only@localhost:5432/metaweave?sslmode=disable"

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL": validDatabaseURL,
	}))
	if err != nil {
		t.Fatalf("load valid config: %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Fatalf("unexpected HTTP address: %q", cfg.HTTPAddr)
	}
	if cfg.LogLevel != LogLevelInfo {
		t.Fatalf("unexpected default log level: %q", cfg.LogLevel)
	}
	if cfg.ConnectTimeout != 5*time.Second || cfg.ShutdownTimeout != 10*time.Second || cfg.MigrationTimeout != 5*time.Minute || cfg.ActionTimeout != 10*time.Second {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.OTELEndpoint != "" || !cfg.OTELInsecure {
		t.Fatalf("unexpected tracing defaults: %+v", cfg)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":       validDatabaseURL,
		"METAWEAVE_HTTP_ADDR":          "127.0.0.1:9090",
		"METAWEAVE_LOG_LEVEL":          "debug",
		"METAWEAVE_DB_CONNECT_TIMEOUT": "2s",
		"METAWEAVE_SHUTDOWN_TIMEOUT":   "3s",
		"METAWEAVE_MIGRATION_TIMEOUT":  "1m",
		"METAWEAVE_ACTION_TIMEOUT":     "5s",
		"METAWEAVE_OTEL_ENDPOINT":      "127.0.0.1:4317",
		"METAWEAVE_OTEL_INSECURE":      "false",
	}))
	if err != nil {
		t.Fatalf("load overrides: %v", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:9090" || cfg.LogLevel != LogLevelDebug || cfg.ConnectTimeout != 2*time.Second || cfg.ShutdownTimeout != 3*time.Second || cfg.MigrationTimeout != time.Minute || cfg.ActionTimeout != 5*time.Second {
		t.Fatalf("overrides not applied: %+v", cfg)
	}
}

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	tests := map[string]map[string]string{
		"missing database": {},
		"wrong database scheme": {
			"METAWEAVE_DATABASE_URL": "mysql://localhost/metaweave",
		},
		"missing database host": {
			"METAWEAVE_DATABASE_URL": "postgresql:///metaweave",
		},
		"missing database name": {
			"METAWEAVE_DATABASE_URL": "postgresql://localhost",
		},
		"missing HTTP port": {
			"METAWEAVE_DATABASE_URL": validDatabaseURL,
			"METAWEAVE_HTTP_ADDR":    "localhost",
		},
		"invalid HTTP port": {
			"METAWEAVE_DATABASE_URL": validDatabaseURL,
			"METAWEAVE_HTTP_ADDR":    "localhost:not-a-port",
		},
		"negative connect timeout": {
			"METAWEAVE_DATABASE_URL":       validDatabaseURL,
			"METAWEAVE_DB_CONNECT_TIMEOUT": "-1s",
		},
		"invalid shutdown timeout": {
			"METAWEAVE_DATABASE_URL":     validDatabaseURL,
			"METAWEAVE_SHUTDOWN_TIMEOUT": "soon",
		},
		"action timeout too small": {
			"METAWEAVE_DATABASE_URL":   validDatabaseURL,
			"METAWEAVE_ACTION_TIMEOUT": "100ms",
		},
		"action timeout too large": {
			"METAWEAVE_DATABASE_URL":   validDatabaseURL,
			"METAWEAVE_ACTION_TIMEOUT": "2m",
		},
		"invalid otel endpoint": {
			"METAWEAVE_DATABASE_URL":  validDatabaseURL,
			"METAWEAVE_OTEL_ENDPOINT": "localhost",
		},
		"invalid otel insecure": {
			"METAWEAVE_DATABASE_URL":  validDatabaseURL,
			"METAWEAVE_OTEL_INSECURE": "maybe",
		},
		"zero migration timeout": {
			"METAWEAVE_DATABASE_URL":      validDatabaseURL,
			"METAWEAVE_MIGRATION_TIMEOUT": "0s",
		},
		"invalid log level": {
			"METAWEAVE_DATABASE_URL": validDatabaseURL,
			"METAWEAVE_LOG_LEVEL":    "verbose",
		},
	}

	for name, values := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := load(environment(values)); err == nil {
				t.Fatal("expected configuration error")
			}
		})
	}
}

func TestConfigurationErrorsDoNotExposeDatabaseURL(t *testing.T) {
	secret := "must-not-appear"
	_, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL": "postgresql://user:" + secret + "@%zz",
	}))
	if err == nil {
		t.Fatal("expected malformed URL error")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "postgresql://") {
		t.Fatalf("configuration error exposes connection details: %v", err)
	}
}

func environment(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := values[name]
		return value, ok
	}
}

func TestLoadAIProviders(t *testing.T) {
	cfg, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":        validDatabaseURL,
		"METAWEAVE_AI_GATEWAY_TIMEOUT":  "8s",
		"METAWEAVE_AI_CIRCUIT_COOLDOWN": "20s",
		"METAWEAVE_AI_PROVIDERS": `[{
			"name":"openai",
			"baseUrl":"https://api.openai.com/v1",
			"apiKey":"sk-test",
			"models":{"chat":"gpt-4o-mini","classification":"gpt-4o-mini"},
			"allowedDataClasses":["public","internal","internal"],
			"timeout":"6s",
			"maxRetries":2
		}]`,
	}))
	if err != nil {
		t.Fatalf("load ai providers: %v", err)
	}
	if cfg.AIGatewayTimeout != 8*time.Second || cfg.AICircuitCooldown != 20*time.Second {
		t.Fatalf("unexpected ai defaults: %+v", cfg)
	}
	if len(cfg.AIProviders) != 1 {
		t.Fatalf("expected one provider, got %d", len(cfg.AIProviders))
	}
	provider := cfg.AIProviders[0]
	if provider.Name != "openai" || provider.Models["chat"] != "gpt-4o-mini" || provider.Timeout != 6*time.Second || provider.MaxRetries != 2 {
		t.Fatalf("unexpected provider: %+v", provider)
	}
	if len(provider.AllowedDataClasses) != 2 {
		t.Fatalf("expected deduplicated classes, got %#v", provider.AllowedDataClasses)
	}
}

func TestLoadRejectsInvalidAIProviders(t *testing.T) {
	cases := []struct {
		name     string
		value    string
		expected string
	}{
		{"invalid json", `[`, "valid JSON"},
		{"missing name", `[{"name":"","baseUrl":"https://x","models":{"chat":"m"}}]`, "name is required"},
		{"bad url", `[{"name":"a","baseUrl":"ftp://x","models":{"chat":"m"}}]`, "baseUrl"},
		{"empty models", `[{"name":"a","baseUrl":"https://x","models":{}}]`, "models must not be empty"},
		{"bad class", `[{"name":"a","baseUrl":"https://x","models":{"chat":"m"},"allowedDataClasses":["secret"]}]`, "unknown class"},
		{"bad timeout", `[{"name":"a","baseUrl":"https://x","models":{"chat":"m"},"timeout":"-1s"}]`, "timeout"},
		{"duplicate", `[{"name":"a","baseUrl":"https://x","models":{"chat":"m"}},{"name":"a","baseUrl":"https://y","models":{"chat":"m"}}]`, "duplicate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := load(environment(map[string]string{
				"METAWEAVE_DATABASE_URL": validDatabaseURL,
				"METAWEAVE_AI_PROVIDERS": tc.value,
			}))
			if err == nil || !strings.Contains(err.Error(), tc.expected) {
				t.Fatalf("expected error containing %q, got %v", tc.expected, err)
			}
		})
	}
}

func TestLoadAuthDefaultsAndOverrides(t *testing.T) {
	cfg, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL": validDatabaseURL,
	}))
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if cfg.AuthMode != "header" || cfg.AuthJWTIssuer != "metaweave" {
		t.Fatalf("unexpected auth defaults: %+v", cfg)
	}

	cfg, err = load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":    validDatabaseURL,
		"METAWEAVE_AUTH_MODE":       "JWT",
		"METAWEAVE_AUTH_JWT_SECRET": "0123456789abcdef0123456789abcdef",
		"METAWEAVE_AUTH_JWT_ISSUER": "metaweave-prod",
	}))
	if err != nil {
		t.Fatalf("load jwt config: %v", err)
	}
	if cfg.AuthMode != "jwt" || cfg.AuthJWTIssuer != "metaweave-prod" || cfg.AuthJWTSecret == "" {
		t.Fatalf("unexpected auth overrides: %+v", cfg)
	}
}

func TestLoadOIDCAndProductionGuard(t *testing.T) {
	cfg, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":    validDatabaseURL,
		"METAWEAVE_AUTH_MODE":       "oidc",
		"METAWEAVE_AUTH_JWKS_URL":   "https://idp.example/.well-known/jwks.json",
		"METAWEAVE_AUTH_JWT_ISSUER": "https://idp.example",
		"METAWEAVE_AUTH_AUDIENCE":   " metaweave-api , web ",
	}))
	if err != nil {
		t.Fatalf("load oidc config: %v", err)
	}
	if cfg.AuthMode != "oidc" || cfg.AuthJWKSURL == "" || cfg.AuthJWTIssuer != "https://idp.example" || cfg.AuthAudience != "metaweave-api , web" {
		t.Fatalf("unexpected oidc config: %+v", cfg)
	}
	if _, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL": validDatabaseURL,
		"METAWEAVE_ENV":          "production",
	})); err == nil {
		t.Fatal("expected production header mode to be rejected")
	}
	if _, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL": validDatabaseURL,
		"METAWEAVE_AUTH_MODE":    "oidc",
	})); err == nil {
		t.Fatal("expected oidc without jwks url to be rejected")
	}
}

func TestLoadRejectsInvalidAuth(t *testing.T) {
	for name, values := range map[string]map[string]string{
		"unknown mode": {"METAWEAVE_AUTH_MODE": "oauth"},
		"short jwt secret": {
			"METAWEAVE_AUTH_MODE":       "jwt",
			"METAWEAVE_AUTH_JWT_SECRET": "short",
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"METAWEAVE_DATABASE_URL": validDatabaseURL}
			for key, value := range values {
				env[key] = value
			}
			if _, err := load(environment(env)); err == nil {
				t.Fatal("expected invalid auth configuration to be rejected")
			}
		})
	}
}

func TestLoadRetentionConfiguration(t *testing.T) {
	cfg, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL": validDatabaseURL,
	}))
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if cfg.RetentionAuditDays != 0 || cfg.RetentionExecutionDays != 0 || cfg.RetentionOutboxDays != 0 || cfg.RetentionDocumentDays != 0 {
		t.Fatalf("retention must default to disabled: %+v", cfg)
	}
	if cfg.RetentionBatchSize != 1000 || cfg.RetentionMaxBatches != 10 {
		t.Fatalf("unexpected retention batch defaults: %+v", cfg)
	}

	cfg, err = load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":             validDatabaseURL,
		"METAWEAVE_RETENTION_AUDIT_DAYS":     "365",
		"METAWEAVE_RETENTION_EXECUTION_DAYS": "30",
		"METAWEAVE_RETENTION_OUTBOX_DAYS":    "14",
		"METAWEAVE_RETENTION_DOCUMENT_DAYS":  "120",
		"METAWEAVE_RETENTION_BATCH_SIZE":     "500",
		"METAWEAVE_RETENTION_MAX_BATCHES":    "4",
	}))
	if err != nil {
		t.Fatalf("load overrides: %v", err)
	}
	if cfg.RetentionAuditDays != 365 || cfg.RetentionExecutionDays != 30 || cfg.RetentionOutboxDays != 14 || cfg.RetentionDocumentDays != 120 ||
		cfg.RetentionBatchSize != 500 || cfg.RetentionMaxBatches != 4 {
		t.Fatalf("unexpected retention overrides: %+v", cfg)
	}

	for name, values := range map[string]map[string]string{
		"negative days": {"METAWEAVE_RETENTION_AUDIT_DAYS": "-1"},
		"zero batch":    {"METAWEAVE_RETENTION_BATCH_SIZE": "0"},
		"big batch":     {"METAWEAVE_RETENTION_BATCH_SIZE": "10001"},
		"zero batches":  {"METAWEAVE_RETENTION_MAX_BATCHES": "0"},
		"non-integer":   {"METAWEAVE_RETENTION_OUTBOX_DAYS": "soon"},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"METAWEAVE_DATABASE_URL": validDatabaseURL}
			for key, value := range values {
				env[key] = value
			}
			if _, err := load(environment(env)); err == nil {
				t.Fatal("expected invalid retention configuration to be rejected")
			}
		})
	}
}

func TestLoadWebhookConfiguration(t *testing.T) {
	base := map[string]string{"METAWEAVE_DATABASE_URL": validDatabaseURL}
	cfg, err := load(environment(base))
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if cfg.OutboxWebhookURL != "" || cfg.OutboxWebhookTimeout != 10*time.Second {
		t.Fatalf("webhook defaults = %+v", cfg)
	}

	base["METAWEAVE_OUTBOX_WEBHOOK_URL"] = "https://hooks.example.com/events"
	base["METAWEAVE_OUTBOX_WEBHOOK_SECRET"] = "0123456789abcdef"
	base["METAWEAVE_OUTBOX_WEBHOOK_TIMEOUT"] = "3s"
	cfg, err = load(environment(base))
	if err != nil {
		t.Fatalf("load webhook: %v", err)
	}
	if cfg.OutboxWebhookURL != "https://hooks.example.com/events" || cfg.OutboxWebhookTimeout != 3*time.Second {
		t.Fatalf("webhook config = %+v", cfg)
	}
}

func TestLoadRejectsInvalidWebhookConfiguration(t *testing.T) {
	cases := map[string]map[string]string{
		"non-http url": {
			"METAWEAVE_OUTBOX_WEBHOOK_URL":    "ftp://example.com/hook",
			"METAWEAVE_OUTBOX_WEBHOOK_SECRET": "0123456789abcdef",
		},
		"missing secret": {
			"METAWEAVE_OUTBOX_WEBHOOK_URL": "https://example.com/hook",
		},
		"short secret": {
			"METAWEAVE_OUTBOX_WEBHOOK_URL":    "https://example.com/hook",
			"METAWEAVE_OUTBOX_WEBHOOK_SECRET": "short",
		},
		"timeout too low": {
			"METAWEAVE_OUTBOX_WEBHOOK_URL":     "https://example.com/hook",
			"METAWEAVE_OUTBOX_WEBHOOK_SECRET":  "0123456789abcdef",
			"METAWEAVE_OUTBOX_WEBHOOK_TIMEOUT": "100ms",
		},
	}
	for name, overrides := range cases {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"METAWEAVE_DATABASE_URL": validDatabaseURL}
			for k, v := range overrides {
				env[k] = v
			}
			if _, err := load(environment(env)); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestLoadPackageTrust(t *testing.T) {
	key := "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	cfg, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":              validDatabaseURL,
		"METAWEAVE_PACKAGE_TRUSTED_KEYS":      `{"release-2026":"` + key + `"}`,
		"METAWEAVE_REQUIRE_PACKAGE_SIGNATURE": "true",
	}))
	if err != nil {
		t.Fatalf("load package trust: %v", err)
	}
	if !cfg.RequirePackageSignature || cfg.PackageTrustedKeys["release-2026"] != key {
		t.Fatalf("unexpected package trust config: %+v", cfg)
	}
}

func TestLoadRejectsInvalidPackageTrust(t *testing.T) {
	cases := []map[string]string{
		{"METAWEAVE_PACKAGE_TRUSTED_KEYS": `not-json`},
		{"METAWEAVE_PACKAGE_TRUSTED_KEYS": `{}`},
		{"METAWEAVE_PACKAGE_TRUSTED_KEYS": `{"k":"not-base64"}`},
		{"METAWEAVE_PACKAGE_TRUSTED_KEYS": `{"k":"AQEBAQEBAQEBAQEBAQEBAQEBAQ=="}`},
		{"METAWEAVE_PACKAGE_TRUSTED_KEYS": `{"":"AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="}`},
		{"METAWEAVE_REQUIRE_PACKAGE_SIGNATURE": "true"},
		{"METAWEAVE_REQUIRE_PACKAGE_SIGNATURE": "not-bool"},
	}
	for _, env := range cases {
		env["METAWEAVE_DATABASE_URL"] = validDatabaseURL
		if _, err := load(environment(env)); err == nil {
			t.Fatalf("expected invalid package trust for %v", env)
		}
	}
}

func TestLoadEmbeddingConfiguration(t *testing.T) {
	cfg, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":          validDatabaseURL,
		"METAWEAVE_AI_EMBEDDING_PROVIDER": "openai-compatible",
		"METAWEAVE_AI_EMBEDDING_BASE_URL": "https://api.siliconflow.cn/v1",
		"METAWEAVE_AI_EMBEDDING_API_KEY":  "sk-test",
		"METAWEAVE_AI_EMBEDDING_MODEL":    "BAAI/bge-m3",
		"METAWEAVE_AI_EMBEDDING_DIM":      "1024",
		"METAWEAVE_AI_EMBEDDING_TIMEOUT":  "25s",
	}))
	if err != nil {
		t.Fatalf("load embedding config: %v", err)
	}
	if cfg.AIEmbedding == nil || cfg.AIEmbedding.Provider != "openai-compatible" || cfg.AIEmbedding.Model != "BAAI/bge-m3" || cfg.AIEmbedding.Dim != 1024 || cfg.AIEmbedding.Timeout != 25*time.Second {
		t.Fatalf("unexpected embedding config: %+v", cfg.AIEmbedding)
	}
}

func TestLoadEmbeddingProviderDefaultsToOpenAI(t *testing.T) {
	cfg, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":          validDatabaseURL,
		"METAWEAVE_AI_EMBEDDING_BASE_URL": "https://api.siliconflow.cn/v1",
		"METAWEAVE_AI_EMBEDDING_MODEL":    "BAAI/bge-m3",
	}))
	if err != nil {
		t.Fatalf("load embedding config: %v", err)
	}
	if cfg.AIEmbedding == nil || cfg.AIEmbedding.Provider != "openai" {
		t.Fatalf("unexpected provider: %+v", cfg.AIEmbedding)
	}
}

func TestLoadRejectsIncompleteEmbeddingConfiguration(t *testing.T) {
	if _, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":          validDatabaseURL,
		"METAWEAVE_AI_EMBEDDING_BASE_URL": "https://api.siliconflow.cn/v1",
	})); err == nil || !strings.Contains(err.Error(), "must be set together") {
		t.Fatalf("expected incomplete embedding error, got %v", err)
	}
	if _, err := load(environment(map[string]string{
		"METAWEAVE_DATABASE_URL":          validDatabaseURL,
		"METAWEAVE_AI_EMBEDDING_BASE_URL": "https://api.siliconflow.cn/v1",
		"METAWEAVE_AI_EMBEDDING_MODEL":    "bge",
		"METAWEAVE_AI_EMBEDDING_DIM":      "10",
	})); err == nil || !strings.Contains(err.Error(), "between 64 and 4096") {
		t.Fatalf("expected dim validation error, got %v", err)
	}
}
