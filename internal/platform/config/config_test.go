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
