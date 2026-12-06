//go:build integration

// Package integration contains integration tests against a real PostgreSQL instance.
package integration

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"metaweave/internal/adapter/postgres"
	postgresaudit "metaweave/internal/adapter/postgres/audit"
	postgresmeta "metaweave/internal/adapter/postgres/metadata"
	postgresperm "metaweave/internal/adapter/postgres/permission"
	auditsvc "metaweave/internal/app/audit"
	appsvc "metaweave/internal/app/metadata"
	permsvc "metaweave/internal/app/permission"
	domainaudit "metaweave/internal/domain/audit"
	domainmeta "metaweave/internal/domain/metadata"
	domainperm "metaweave/internal/domain/permission"
)

func replaceDatabaseName(databaseURL, newName string) string {
	// PostgreSQL URLs look like: scheme://user:pass@host:port/dbname?query
	// Find the path segment between the host/port and the query string.
	idx := strings.LastIndex(databaseURL, "/")
	if idx < 0 {
		return databaseURL
	}
	after := databaseURL[idx+1:]
	qidx := strings.Index(after, "?")
	if qidx < 0 {
		return databaseURL[:idx+1] + newName
	}
	return databaseURL[:idx+1] + newName + after[qidx:]
}

func adminDatabaseURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("METAWEAVE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("METAWEAVE_TEST_DATABASE_URL not set")
	}
	return url
}

func setupTestDatabase(t *testing.T) string {
	t.Helper()
	adminURL := adminDatabaseURL(t)
	testDBName := fmt.Sprintf("metaweave_test_%d", time.Now().UnixNano())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect to admin database: %v", err)
	}
	defer pool.Close()

	if _, err := pool.Exec(ctx, fmt.Sprintf("CREATE DATABASE %s", pgx.Identifier{testDBName}.Sanitize())); err != nil {
		t.Fatalf("create test database: %v", err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		admin, err := pgxpool.New(ctx, adminURL)
		if err != nil {
			t.Logf("cleanup: connect to admin database: %v", err)
			return
		}
		defer admin.Close()
		if _, err := admin.Exec(ctx, fmt.Sprintf("DROP DATABASE %s WITH (FORCE)", pgx.Identifier{testDBName}.Sanitize())); err != nil {
			t.Logf("cleanup: drop test database: %v", err)
		}
	})

	// Replace the database name in the admin URL with the test database name.
	// The admin URL must have a path component that is the existing database name.
	testURL := replaceDatabaseName(adminURL, testDBName)
	if testURL == adminURL {
		t.Fatalf("could not determine database name in URL %q", adminURL)
	}
	return testURL
}

func openPool(t *testing.T, databaseURL string) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := postgres.Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { pool.Close() })
	return pool
}

func migrate(t *testing.T, databaseURL string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if _, err := postgres.Migrate(ctx, databaseURL); err != nil {
		t.Fatalf("migrate database: %v", err)
	}
}

func TestMetadataPublishAndReadSchema(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)

	auditService := auditsvc.NewService(auditRepo)
	metaService := appsvc.NewService(metaRepo, auditService)

	ctx := context.Background()

	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "itest", Name: "Integration Test", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}

	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID:   pkg.ID,
		LogicalID:   "item",
		Name:        "item",
		Kind:        domainmeta.ResourceKindEntity,
		Label:       "Item",
		PluralLabel: "Items",
	}, "admin")
	if err != nil {
		t.Fatalf("register resource: %v", err)
	}

	if _, err := metaService.RegisterField(ctx, domainmeta.Field{
		ResourceID: res.ID,
		LogicalID:  "title",
		Name:       "title",
		Label:      "Title",
		FieldType:  domainmeta.FieldTypeString,
		Required:   true,
	}, "admin"); err != nil {
		t.Fatalf("register field: %v", err)
	}

	if _, err := metaService.PublishPackage(ctx, pkg.ID, "1.0.0", "admin"); err != nil {
		t.Fatalf("publish package: %v", err)
	}

	schema, err := metaService.GetPublishedResourceSchema(ctx, "itest", "item")
	if err != nil {
		t.Fatalf("get published schema: %v", err)
	}
	if schema.Name != "item" {
		t.Fatalf("unexpected schema name: %q", schema.Name)
	}
	if len(schema.Fields) != 1 || schema.Fields[0].Name != "title" {
		t.Fatalf("unexpected fields: %+v", schema.Fields)
	}

	// Draft fields should not appear in the published schema.
	if _, err := metaService.RegisterField(ctx, domainmeta.Field{
		ResourceID: res.ID,
		LogicalID:  "draft_field",
		Name:       "draft_field",
		Label:      "Draft Field",
		FieldType:  domainmeta.FieldTypeString,
	}, "admin"); err != nil {
		t.Fatalf("register draft field: %v", err)
	}

	schema, err = metaService.GetPublishedResourceSchema(ctx, "itest", "item")
	if err != nil {
		t.Fatalf("get published schema after draft: %v", err)
	}
	if len(schema.Fields) != 1 {
		t.Fatalf("draft field leaked into published schema: %+v", schema.Fields)
	}
}

func TestPermissionDecision(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	permService := permsvc.NewService(postgresperm.NewRepository(pool))
	ctx := context.Background()

	principal, err := permService.CreatePrincipal(ctx, domainperm.Principal{Name: "Alice", Kind: domainperm.PrincipalKindUser})
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	role, err := permService.CreateRole(ctx, domainperm.Role{Name: "reader"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if err := permService.AssignRole(ctx, principal.ID, role.ID, "admin"); err != nil {
		t.Fatalf("assign role: %v", err)
	}
	if _, err := permService.CreateGrant(ctx, domainperm.Grant{
		RoleID:     role.ID,
		ResourceID: "res-1",
		Action:     "read",
		Effect:     domainperm.EffectAllow,
	}, "admin"); err != nil {
		t.Fatalf("create grant: %v", err)
	}

	decision, err := permService.Decide(ctx, principal.ID, "res-1", "read")
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if !decision.Allowed {
		t.Fatal("expected allowed decision")
	}

	decision, err = permService.Decide(ctx, principal.ID, "res-1", "write")
	if err != nil {
		t.Fatalf("decide write: %v", err)
	}
	if decision.Allowed {
		t.Fatal("expected deny for ungranted action")
	}
}

func TestAuditRecordWritten(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	ctx := context.Background()

	if err := auditService.Write(ctx, domainaudit.Record{
		PrincipalID:  "user-1",
		Action:       "integration.test",
		ResourceKind: "test_resource",
		ResourceID:   "res-1",
		Outcome:      "success",
	}); err != nil {
		t.Fatalf("write audit: %v", err)
	}

	var count int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM mw_audit").Scan(&count); err != nil {
		t.Fatalf("count audit records: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 audit record, got %d", count)
	}
}
