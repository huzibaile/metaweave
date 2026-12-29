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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/huzibaile/metaweave/internal/adapter/httpapi"
	"github.com/huzibaile/metaweave/internal/adapter/postgres"
	"github.com/huzibaile/metaweave/migrations"
)

func TestMigrateIsRepeatableAndSerialized(t *testing.T) {
	adminURL := testDatabaseURL(t)
	adminPool, err := postgres.Open(context.Background(), adminURL)
	if err != nil {
		t.Fatalf("open admin pool for dedicated migration database: %v", err)
	}
	defer adminPool.Close()

	name := fmt.Sprintf("metaweave_migrate_%d_test", time.Now().UnixNano())
	ctxCreate, cancelCreate := context.WithTimeout(context.Background(), 15*time.Second)
	if _, err := adminPool.Exec(ctxCreate, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		cancelCreate()
		t.Fatalf("create dedicated migration database: %v", err)
	}
	cancelCreate()
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		conn, err := pgx.Connect(cleanupCtx, adminURL)
		if err != nil {
			t.Errorf("connect admin to drop migration database: %v", err)
			return
		}
		defer conn.Close(cleanupCtx)
		if _, err := conn.Exec(cleanupCtx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("drop migration database: %v", err)
		}
	})

	databaseURL := adminURL
	if q := strings.IndexByte(databaseURL, '?'); q >= 0 {
		databaseURL = databaseURL[:strings.LastIndexByte(databaseURL[:q], '/')+1] + name + databaseURL[q:]
	} else {
		databaseURL = databaseURL[:strings.LastIndexByte(databaseURL, '/')+1] + name
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := openPool(ctx, t, databaseURL)
	defer pool.Close()

	resetMigrationHistory(ctx, t, pool)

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
	// 该测试使用独立临时库，必须连业务表一起清空才能从头重放迁移，
	// 只删 goose_db_version 会让非 IF NOT EXISTS 的建表语句重复执行。
	if _, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatalf("reset dedicated migration schema: %v", err)
	}
}

func assertMigrationHistory(ctx context.Context, t *testing.T, pool *pgxpool.Pool, expected int64) {
	t.Helper()
	// goose 会为版本 0 记录一行基线，并为每个已应用的迁移各记录一行。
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

// expectedMigrationVersion 从内嵌的迁移文件名推导最新迁移版本，
// 使测试能自动跟踪新增的迁移。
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
