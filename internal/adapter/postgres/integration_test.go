//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"metaweave/internal/adapter/httpapi"
	"metaweave/internal/adapter/postgres"
	"metaweave/migrations"
)

func TestMigrateIsRepeatableAndSerialized(t *testing.T) {
	databaseURL := testDatabaseURL(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := openPool(ctx, t, databaseURL)
	defer pool.Close()

	resetMigrationHistory(ctx, t, pool)
	t.Cleanup(func() {
		cleanupContext, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupContext, "DROP TABLE IF EXISTS goose_db_version")
	})

	expected := expectedMigrationVersion(t)
	for run := 1; run <= 2; run++ {
		version, err := postgres.Migrate(ctx, databaseURL)
		if err != nil {
			t.Fatalf("sequential migration %d: %v", run, err)
		}
		if version != expected {
			t.Fatalf("expected version %d, got %d", expected, version)
		}
	}
	assertMigrationHistory(ctx, t, pool, expected)

	resetMigrationHistory(ctx, t, pool)
	start := make(chan struct{})
	errors := make(chan error, 2)
	for worker := 0; worker < 2; worker++ {
		go func() {
			<-start
			version, err := postgres.Migrate(ctx, databaseURL)
			if err == nil && version != expected {
				t.Errorf("expected concurrent version %d, got %d", expected, version)
			}
			errors <- err
		}()
	}
	close(start)
	for worker := 0; worker < 2; worker++ {
		if err := <-errors; err != nil {
			t.Fatalf("concurrent migration: %v", err)
		}
	}
	assertMigrationHistory(ctx, t, pool, expected)
}

func TestReadinessWithRealPostgreSQL(t *testing.T) {
	databaseURL := testDatabaseURL(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool := openPool(ctx, t, databaseURL)
	handler := httpapi.NewHandler(pool, httpapi.Services{})

	ready := httptest.NewRecorder()
	handler.ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if ready.Code != http.StatusOK {
		t.Fatalf("expected real database to be ready, got %d: %s", ready.Code, ready.Body.String())
	}

	pool.Close()
	notReady := httptest.NewRecorder()
	handler.ServeHTTP(notReady, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if notReady.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected closed pool to be not ready, got %d", notReady.Code)
	}
}

func testDatabaseURL(t *testing.T) string {
	t.Helper()
	databaseURL := os.Getenv("METAWEAVE_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("METAWEAVE_TEST_DATABASE_URL not set")
	}
	poolConfig, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("METAWEAVE_TEST_DATABASE_URL is invalid: %v", err)
	}
	if !strings.HasSuffix(poolConfig.ConnConfig.Database, "_test") {
		t.Fatalf("integration database name must end in _test, got %q", poolConfig.ConnConfig.Database)
	}
	return databaseURL
}

func openPool(ctx context.Context, t *testing.T, databaseURL string) *pgxpool.Pool {
	t.Helper()
	pool, err := postgres.Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open test PostgreSQL: %v", err)
	}
	return pool
}

func resetMigrationHistory(ctx context.Context, t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS goose_db_version"); err != nil {
		t.Fatalf("reset dedicated test database: %v", err)
	}
}

func assertMigrationHistory(ctx context.Context, t *testing.T, pool *pgxpool.Pool, expected int64) {
	t.Helper()
	// goose records a baseline row for version 0 plus one row per applied migration.
	var version int64
	var appliedRows int
	if err := pool.QueryRow(ctx,
		"SELECT COALESCE(MAX(version_id), 0), COUNT(*) FROM goose_db_version WHERE is_applied AND version_id > 0",
	).Scan(&version, &appliedRows); err != nil {
		t.Fatalf("read migration history: %v", err)
	}
	if version != expected || appliedRows != int(expected) {
		t.Fatalf("unexpected migration history: version=%d rows=%d", version, appliedRows)
	}
}

// expectedMigrationVersion derives the latest migration version from the
// embedded migration filenames so the test tracks new migrations automatically.
func expectedMigrationVersion(t *testing.T) int64 {
	t.Helper()
	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	var max int64
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		var version int64
		if _, err := fmt.Sscanf(name, "%d_", &version); err == nil && version > max {
			max = version
		}
	}
	if max == 0 {
		t.Fatal("no embedded migrations found")
	}
	return max
}
