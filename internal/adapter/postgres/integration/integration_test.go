//go:build integration

// Package integration 包含针对真实 PostgreSQL 实例的集成测试。
package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/huzibaile/metaweave/internal/adapter/postgres"
	postgresaction "github.com/huzibaile/metaweave/internal/adapter/postgres/action"
	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	postgresperm "github.com/huzibaile/metaweave/internal/adapter/postgres/permission"
	postgresworkflow "github.com/huzibaile/metaweave/internal/adapter/postgres/workflow"
	"github.com/huzibaile/metaweave/internal/adapter/seeding"
	actionsvc "github.com/huzibaile/metaweave/internal/app/action"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	workflowsvc "github.com/huzibaile/metaweave/internal/app/workflow"
	domainaction "github.com/huzibaile/metaweave/internal/domain/action"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	"github.com/huzibaile/metaweave/internal/domain/formula"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	domainworkflow "github.com/huzibaile/metaweave/internal/domain/workflow"
	"github.com/huzibaile/metaweave/internal/platform/decimal"
)

func replaceDatabaseName(databaseURL, newName string) string {
	// PostgreSQL URL 形如：scheme://user:pass@host:port/dbname?query
	// 取 host/port 与查询串之间的路径段。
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

	// 将管理库 URL 中的数据库名替换为测试数据库名。
	// 管理库 URL 必须包含一个表示现有数据库名的路径部分。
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
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)

	auditService := auditsvc.NewService(auditRepo)
	schemaApplier := docsvc.NewSchemaApplier(pool, docSchemaRepo)
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier)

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

	// 草稿字段不应出现在已发布的 schema 中。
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

	ctx := context.Background()

	// 注册一个资源，使授权能够引用真实的资源 UUID。
	metaRepo := postgresmeta.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	metaService := appsvc.NewService(metaRepo, auditsvc.NewService(auditRepo), nil)

	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{
		Namespace: "permtest",
		Name:      "Permission Test Package",
		Kind:      domainmeta.PackageKindApplication,
		Version:   "1.0.0",
	}, "admin")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID,
		LogicalID: "item",
		Name:      "item",
		Kind:      domainmeta.ResourceKindEntity,
		Label:     "Item",
	}, "admin")
	if err != nil {
		t.Fatalf("register resource: %v", err)
	}

	permService := permsvc.NewService(postgresperm.NewRepository(pool))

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
		ResourceID: res.ID,
		Action:     "read",
		Effect:     domainperm.EffectAllow,
	}, "admin"); err != nil {
		t.Fatalf("create grant: %v", err)
	}

	decision, err := permService.Decide(ctx, principal.ID, res.ID, "read")
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if !decision.Allowed {
		t.Fatal("expected allowed decision")
	}

	decision, err = permService.Decide(ctx, principal.ID, res.ID, "write")
	if err != nil {
		t.Fatalf("decide write: %v", err)
	}
	if decision.Allowed {
		t.Fatal("expected deny for ungranted action")
	}
}

// TestDMSSubsystemGrantRegression 覆盖 DMS 授权资源键缺陷回归：
// mw_grant.resource_id 曾为 UUID 外键，而 DMS 权限判定使用子系统键 "dms"，
// 导致 PostgreSQL 类型错误、DMS 强制权限下所有判定失败。
func TestDMSSubsystemGrantRegression(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	ctx := context.Background()

	var dataType string
	err := pool.QueryRow(ctx, `SELECT data_type FROM information_schema.columns
		WHERE table_name = 'mw_grant' AND column_name = 'resource_id'`).Scan(&dataType)
	if err != nil {
		t.Fatalf("read mw_grant.resource_id type: %v", err)
	}
	if dataType != "text" {
		t.Fatalf("mw_grant.resource_id must be text to accept subsystem keys, got %q", dataType)
	}

	permService := permsvc.NewService(postgresperm.NewRepository(pool))
	principal, err := permService.CreatePrincipal(ctx, domainperm.Principal{Name: "DMS Reviewer", Kind: domainperm.PrincipalKindUser})
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	role, err := permService.CreateRole(ctx, domainperm.Role{Name: "dms-reviewer"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if err := permService.AssignRole(ctx, principal.ID, role.ID, "admin"); err != nil {
		t.Fatalf("assign role: %v", err)
	}
	for _, action := range []string{"dms.read", "dms.write", "dms.finalize", "dms.admin"} {
		if _, err := permService.CreateGrant(ctx, domainperm.Grant{
			RoleID:     role.ID,
			ResourceID: "dms",
			Action:     action,
			Effect:     domainperm.EffectAllow,
		}, "admin"); err != nil {
			t.Fatalf("create dms grant %s: %v", action, err)
		}
	}
	for _, action := range []string{"dms.read", "dms.write", "dms.finalize", "dms.admin"} {
		decision, err := permService.Decide(ctx, principal.ID, "dms", action)
		if err != nil {
			t.Fatalf("decide %s: %v", action, err)
		}
		if !decision.Allowed {
			t.Fatalf("expected %s allowed for subsystem key dms", action)
		}
	}
	decision, err := permService.Decide(ctx, principal.ID, "dms", "dms.delete")
	if err != nil {
		t.Fatalf("decide ungranted dms action: %v", err)
	}
	if decision.Allowed {
		t.Fatal("expected deny for ungranted dms.delete")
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

func TestDocumentCRUD(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docRecordRepo := postgresdoc.NewRecordRepository(pool)

	auditService := auditsvc.NewService(auditRepo)
	schemaApplier := docsvc.NewSchemaApplier(pool, docSchemaRepo)
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier)
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)

	ctx := context.Background()

	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "crud", Name: "CRUD Test", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID,
		LogicalID: "article",
		Name:      "article",
		Kind:      domainmeta.ResourceKindEntity,
		Label:     "Article",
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
	if _, err := metaService.RegisterField(ctx, domainmeta.Field{
		ResourceID: res.ID,
		LogicalID:  "views",
		Name:       "views",
		Label:      "Views",
		FieldType:  domainmeta.FieldTypeInteger,
	}, "admin"); err != nil {
		t.Fatalf("register field: %v", err)
	}
	if _, err := metaService.PublishPackage(ctx, pkg.ID, "1.0.0", "admin"); err != nil {
		t.Fatalf("publish package: %v", err)
	}

	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil {
		t.Fatalf("get table: %v", err)
	}
	if table == nil {
		t.Fatal("expected physical table mapping after publish")
	}

	rec, err := docService.Create(ctx, table, domaindoc.CreateInput{
		Data:  map[string]any{"title": "Hello", "views": 42},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}
	if rec.Data["title"] != "Hello" {
		t.Fatalf("unexpected record data: %+v", rec.Data)
	}

	got, err := docService.Get(ctx, table, rec.ID)
	if err != nil {
		t.Fatalf("get record: %v", err)
	}
	if got == nil || got.Data["views"] != int64(42) {
		t.Fatalf("unexpected record: %+v", got)
	}

	updated, err := docService.Update(ctx, table, domaindoc.UpdateInput{
		ID:      rec.ID,
		Data:    map[string]any{"title": "World", "views": 43},
		Version: rec.Version,
		Actor:   "admin",
	})
	if err != nil {
		t.Fatalf("update record: %v", err)
	}
	if updated.Version != rec.Version+1 {
		t.Fatalf("expected version increment, got %d", updated.Version)
	}

	if err := docService.Delete(ctx, table, rec.ID, "admin"); err != nil {
		t.Fatalf("delete record: %v", err)
	}
	if _, err := docService.Get(ctx, table, rec.ID); !errors.Is(err, docsvc.ErrRecordNotFound) {
		t.Fatalf("expected ErrRecordNotFound after delete, got %v", err)
	}
}

// publishArticle 建立一个带物理表的已发布资源，并返回
// 接好连接池的元数据服务、资源与文档服务。
func publishArticle(t *testing.T, pool *pgxpool.Pool) (*appsvc.Service, *domainmeta.Resource, *docsvc.Service, *permsvc.Service) {
	t.Helper()
	metaRepo := postgresmeta.NewRepository(pool)
	permRepo := postgresperm.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docRecordRepo := postgresdoc.NewRecordRepository(pool)

	auditService := auditsvc.NewService(auditRepo)
	schemaApplier := docsvc.NewSchemaApplier(pool, docSchemaRepo)
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier)
	permService := permsvc.NewService(permRepo, permsvc.WithAudit(auditService))
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)

	ctx := context.Background()
	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "act", Name: "Action Test", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID, LogicalID: "article", Name: "article",
		Kind: domainmeta.ResourceKindEntity, Label: "Article",
	}, "admin")
	if err != nil {
		t.Fatalf("register resource: %v", err)
	}
	if _, err := metaService.RegisterField(ctx, domainmeta.Field{
		ResourceID: res.ID, LogicalID: "title", Name: "title", Label: "Title",
		FieldType: domainmeta.FieldTypeString, Required: true,
	}, "admin"); err != nil {
		t.Fatalf("register field: %v", err)
	}
	if _, err := metaService.PublishPackage(ctx, pkg.ID, "1.0.0", "admin"); err != nil {
		t.Fatalf("publish package: %v", err)
	}
	return metaService, res, docService, permService
}

func TestActionExecuteIdempotentAndOutbox(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	_, res, docService, permService := publishArticle(t, pool)
	actionRepo := postgresaction.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	auditService := auditsvc.NewService(auditRepo)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	actionService := actionsvc.NewService(actionRepo, pool, permService, docService, docSchemaRepo, auditService)

	ctx := context.Background()

	// 授予该主体在该资源上的创建权限。
	principal, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "alice", Active: true})
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	role, err := permService.CreateRole(ctx, domainperm.Role{Name: "editor"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if err := permService.AssignRole(ctx, principal.ID, role.ID, "admin"); err != nil {
		t.Fatalf("assign role: %v", err)
	}
	if _, err := permService.CreateGrant(ctx, domainperm.Grant{RoleID: role.ID, ResourceID: res.ID, Action: "create", Effect: domainperm.EffectAllow}, "admin"); err != nil {
		t.Fatalf("create grant: %v", err)
	}

	if _, err := actionService.RegisterAction(ctx, domainaction.Action{
		Name: "article.create", Kind: domainaction.KindDocumentCreate,
		ResourceID: res.ID, Permission: "create",
	}, "admin"); err != nil {
		t.Fatalf("register action: %v", err)
	}

	// 首次执行成功。
	first, err := actionService.Execute(ctx, "article.create", "key-1", principal.ID, map[string]any{"data": map[string]any{"title": "Hello"}})
	if err != nil {
		t.Fatalf("first execute: %v", err)
	}
	if first.Status != domainaction.StatusSucceeded {
		t.Fatalf("expected succeeded, got %s", first.Status)
	}

	// 使用相同幂等键重放会返回同一个执行。
	second, err := actionService.Execute(ctx, "article.create", "key-1", principal.ID, map[string]any{"data": map[string]any{"title": "Hello"}})
	if err != nil {
		t.Fatalf("second execute: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected idempotent replay, got %s and %s", first.ID, second.ID)
	}

	// 业务记录恰好存在一条。
	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil {
		t.Fatalf("get table: %v", err)
	}
	var recordCount int
	if err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, table.TableName)).Scan(&recordCount); err != nil {
		t.Fatalf("count records: %v", err)
	}
	if recordCount != 1 {
		t.Fatalf("expected 1 record, got %d", recordCount)
	}

	// outbox 事件恰好存在一条。
	var eventCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM mw_outbox").Scan(&eventCount); err != nil {
		t.Fatalf("count outbox: %v", err)
	}
	if eventCount != 1 {
		t.Fatalf("expected 1 outbox event, got %d", eventCount)
	}

	// 中继发布该事件。
	relay := actionsvc.NewRelay(actionRepo, nil)
	published, err := relay.PollOnce(ctx)
	if err != nil {
		t.Fatalf("relay poll: %v", err)
	}
	if published != 1 {
		t.Fatalf("expected 1 published event, got %d", published)
	}
	var unpublished int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM mw_outbox WHERE published_at IS NULL").Scan(&unpublished); err != nil {
		t.Fatalf("count unpublished: %v", err)
	}
	if unpublished != 0 {
		t.Fatalf("expected 0 unpublished events, got %d", unpublished)
	}

	// 该执行存在审计记录。
	var auditCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM mw_audit WHERE action='action.execute'").Scan(&auditCount); err != nil {
		t.Fatalf("count audit: %v", err)
	}
	if auditCount < 1 {
		t.Fatalf("expected at least 1 action audit record, got %d", auditCount)
	}
}

func TestActionExecuteForbidden(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	_, res, docService, permService := publishArticle(t, pool)
	actionRepo := postgresaction.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	auditService := auditsvc.NewService(auditRepo)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	actionService := actionsvc.NewService(actionRepo, pool, permService, docService, docSchemaRepo, auditService)

	ctx := context.Background()

	// 主体存在，但没有授权。
	principal, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "bob", Active: true})
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	if _, err := actionService.RegisterAction(ctx, domainaction.Action{
		Name: "article.create", Kind: domainaction.KindDocumentCreate,
		ResourceID: res.ID, Permission: "create",
	}, "admin"); err != nil {
		t.Fatalf("register action: %v", err)
	}

	_, err = actionService.Execute(ctx, "article.create", "key-1", principal.ID, map[string]any{"data": map[string]any{"title": "Nope"}})
	if err == nil {
		t.Fatal("expected forbidden error")
	}

	// 未产生业务记录，也未产生 outbox 事件。
	var eventCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM mw_outbox").Scan(&eventCount); err != nil {
		t.Fatalf("count outbox: %v", err)
	}
	if eventCount != 0 {
		t.Fatalf("expected 0 outbox events, got %d", eventCount)
	}
}

func TestDocumentFormulaLifecycle(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docRecordRepo := postgresdoc.NewRecordRepository(pool)

	auditService := auditsvc.NewService(auditRepo)
	schemaApplier := docsvc.NewSchemaApplier(pool, docSchemaRepo)
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier)
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)
	ctx := context.Background()

	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "fmla", Name: "Formula", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID, LogicalID: "invoice", Name: "invoice",
		Kind: domainmeta.ResourceKindEntity, Label: "Invoice",
	}, "admin")
	if err != nil {
		t.Fatalf("register resource: %v", err)
	}
	fields := []domainmeta.Field{
		{LogicalID: "amount", Name: "amount", FieldType: domainmeta.FieldTypeDecimal, Required: true},
		{LogicalID: "rate", Name: "rate", FieldType: domainmeta.FieldTypeDecimal, Required: true},
		{LogicalID: "total", Name: "total", FieldType: domainmeta.FieldTypeFormula, Formula: "amount * rate"},
		{LogicalID: "double_total", Name: "double_total", FieldType: domainmeta.FieldTypeFormula, Formula: "total * 2"},
	}
	for _, f := range fields {
		f.ResourceID = res.ID
		if _, err := metaService.RegisterField(ctx, f, "admin"); err != nil {
			t.Fatalf("register field %s: %v", f.LogicalID, err)
		}
	}
	if _, err := metaService.PublishPackage(ctx, pkg.ID, "1.0.0", "admin"); err != nil {
		t.Fatalf("publish package: %v", err)
	}

	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil {
		t.Fatalf("get table: %v", err)
	}
	if table == nil {
		t.Fatal("expected table mapping after publish")
	}
	formulas := 0
	for _, col := range table.Columns {
		if col.Formula != "" {
			formulas++
		}
	}
	if len(table.Columns) != 4 || formulas != 2 {
		t.Fatalf("expected 4 mapped columns and 2 formulas, got %+v", table.Columns)
	}

	rec, err := docService.Create(ctx, table, domaindoc.CreateInput{
		Data:  map[string]any{"amount": 10, "rate": 2},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}
	assertDecimal(t, rec.Data["total"], 20)
	assertDecimal(t, rec.Data["double_total"], 40)

	updated, err := docService.Update(ctx, table, domaindoc.UpdateInput{
		ID:      rec.ID,
		Data:    map[string]any{"rate": 3},
		Version: rec.Version,
		Actor:   "admin",
	})
	if err != nil {
		t.Fatalf("partial update: %v", err)
	}
	assertDecimal(t, updated.Data["amount"], 10)
	assertDecimal(t, updated.Data["total"], 30)
	assertDecimal(t, updated.Data["double_total"], 60)

	// 发布同一资源的第二个修订版本必须复用该物理
	// 表，且不能触发旧的 UNIQUE (table_name) 约束。
	if _, err := metaService.PublishPackage(ctx, pkg.ID, "1.0.1", "admin"); err != nil {
		t.Fatalf("publish second revision: %v", err)
	}
	latest, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil || latest == nil {
		t.Fatalf("get latest table: %v %+v", err, latest)
	}
}

func TestWorkflowLifecycle(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	_, res, _, permService := publishArticle(t, pool)
	auditRepo := postgresaudit.NewRepository(pool)
	auditService := auditsvc.NewService(auditRepo)
	workflowRepo := postgresworkflow.NewRepository(pool)
	workflowService := workflowsvc.NewService(workflowRepo, permService, auditService)

	ctx := context.Background()

	principal, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "reviewer", Active: true})
	if err != nil {
		t.Fatalf("create principal: %v", err)
	}
	role, err := permService.CreateRole(ctx, domainperm.Role{Name: "reviewer"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if err := permService.AssignRole(ctx, principal.ID, role.ID, "admin"); err != nil {
		t.Fatalf("assign role: %v", err)
	}
	for _, action := range []string{"submit", "approve"} {
		if _, err := permService.CreateGrant(ctx, domainperm.Grant{RoleID: role.ID, ResourceID: res.ID, Action: action, Effect: domainperm.EffectAllow}, "admin"); err != nil {
			t.Fatalf("create grant %s: %v", action, err)
		}
	}

	def, err := workflowService.RegisterDefinition(ctx, domainworkflow.Definition{
		ResourceID:   res.ID,
		LogicalID:    "article",
		Name:         "Article approval",
		InitialState: "draft",
		States: []domainworkflow.State{
			{Code: "draft", Name: "Draft"},
			{Code: "review", Name: "In review"},
			{Code: "approved", Name: "Approved", Final: true},
		},
		Transitions: []domainworkflow.Transition{
			{Action: "submit", From: "draft", To: "review", Permission: "submit"},
			{Action: "approve", From: "review", To: "approved", Permission: "approve"},
		},
	}, "admin")
	if err != nil {
		t.Fatalf("register workflow: %v", err)
	}

	const docID = "11111111-1111-1111-1111-111111111111"
	instance, err := workflowService.Start(ctx, def.ID, docID, "admin")
	if err != nil {
		t.Fatalf("start instance: %v", err)
	}
	if instance.CurrentState != "draft" || instance.Version != 1 {
		t.Fatalf("unexpected instance: %+v", instance)
	}
	// 对同一文档启动两次返回同一个实例。
	again, err := workflowService.Start(ctx, def.ID, docID, "admin")
	if err != nil || again.ID != instance.ID {
		t.Fatalf("idempotent start: %v %+v", err, again)
	}

	// 相同幂等键的重放返回已记录的结果。
	first, history, err := workflowService.Transition(ctx, instance.ID, "submit", principal.ID, "submit-key-1")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if first.CurrentState != "review" || first.Version != 2 {
		t.Fatalf("unexpected state after submit: %+v", first)
	}
	replayInstance, replayHistory, err := workflowService.Transition(ctx, instance.ID, "submit", principal.ID, "submit-key-1")
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if replayHistory.ID != history.ID || replayInstance.CurrentState != "review" || replayInstance.Version != 2 {
		t.Fatalf("replay changed outcome: %+v %+v", replayInstance, replayHistory)
	}

	// 最终状态为已关闭，不能再迁移。
	approved, _, err := workflowService.Transition(ctx, instance.ID, "approve", principal.ID, "approve-key-1")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if approved.CurrentState != "approved" || approved.Version != 3 {
		t.Fatalf("unexpected state after approve: %+v", approved)
	}
	if _, _, err := workflowService.Transition(ctx, instance.ID, "approve", principal.ID, "approve-key-2"); !errors.Is(err, domainworkflow.ErrInvalidTransition) {
		t.Fatalf("expected final state rejection, got %v", err)
	}

	items, err := workflowService.History(ctx, instance.ID)
	if err != nil || len(items) != 2 {
		t.Fatalf("history: %v %+v", err, items)
	}
	if items[0].Action != "submit" || items[1].Action != "approve" {
		t.Fatalf("unexpected history order: %+v", items)
	}

	// 没有授权的主体无法提交。
	outsider, err := permService.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: "outsider", Active: true})
	if err != nil {
		t.Fatalf("create outsider: %v", err)
	}
	other, err := workflowService.Start(ctx, def.ID, "22222222-2222-2222-2222-222222222222", "admin")
	if err != nil {
		t.Fatalf("start other: %v", err)
	}
	if _, _, err := workflowService.Transition(ctx, other.ID, "submit", outsider.ID, ""); !errors.Is(err, workflowsvc.ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	unchanged, err := workflowService.GetInstance(ctx, other.ID)
	if err != nil || unchanged.CurrentState != "draft" || unchanged.Version != 1 {
		t.Fatalf("forbidden transition changed state: %v %+v", err, unchanged)
	}

	var auditCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM mw_audit WHERE action = 'workflow.transition'").Scan(&auditCount); err != nil {
		t.Fatalf("count audit: %v", err)
	}
	if auditCount != 2 {
		t.Fatalf("expected 2 workflow.transition audit records, got %d", auditCount)
	}
	var definitionAudit int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM mw_audit WHERE action = 'workflow.register'").Scan(&definitionAudit); err != nil {
		t.Fatalf("count audit: %v", err)
	}
	if definitionAudit != 1 {
		t.Fatalf("expected 1 workflow.register audit record, got %d", definitionAudit)
	}
}

func assertDecimal(t *testing.T, value any, want int64) {
	t.Helper()
	var got decimal.Decimal
	switch v := value.(type) {
	case formula.DecimalValue:
		got = decimal.Decimal(v)
	case formula.IntValue:
		got = decimal.New(int64(v), 0)
	case int64:
		got = decimal.New(v, 0)
	case json.Number:
		d, err := decimal.FromString(v.String())
		if err != nil {
			t.Fatalf("invalid number %q: %v", v.String(), err)
		}
		got = d
	default:
		t.Fatalf("expected numeric value, got %T (%v)", value, value)
	}
	if got.Cmp(decimal.New(want, 0)) != 0 {
		t.Fatalf("expected %d, got %s", want, got.String())
	}
}

func TestDocumentLifecycle(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	ctx := context.Background()

	_, res, docService, _ := publishArticle(t, pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil || table == nil {
		t.Fatalf("get table: %v table=%+v", err, table)
	}

	rec, err := docService.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": "Lifecycle"}, Actor: "admin"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	submitted, err := docService.Submit(ctx, table, rec.ID, rec.Version, "admin")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if submitted.DocStatus != domaindoc.DocStatusSubmitted {
		t.Fatalf("expected submitted status, got %d", submitted.DocStatus)
	}
	if _, err := docService.Update(ctx, table, domaindoc.UpdateInput{ID: rec.ID, Data: map[string]any{"title": "X"}, Version: submitted.Version, Actor: "admin"}); !errors.Is(err, docsvc.ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState after submit, got %v", err)
	}
	if _, err := docService.Submit(ctx, table, rec.ID, submitted.Version, "admin"); !errors.Is(err, docsvc.ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState resubmitting, got %v", err)
	}

	archived, err := docService.Archive(ctx, table, rec.ID, submitted.Version, "admin")
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	if !archived.IsArchived() {
		t.Fatal("expected archived record")
	}
	if _, err := docService.Update(ctx, table, domaindoc.UpdateInput{ID: rec.ID, Data: map[string]any{"title": "X"}, Version: archived.Version, Actor: "admin"}); !errors.Is(err, docsvc.ErrArchived) {
		t.Fatalf("expected ErrArchived updating archived record, got %v", err)
	}
	if err := docService.Delete(ctx, table, rec.ID, "admin"); !errors.Is(err, docsvc.ErrArchived) {
		t.Fatalf("expected ErrArchived deleting archived record, got %v", err)
	}
	if _, err := docService.Unarchive(ctx, table, rec.ID, archived.Version, "admin"); err != nil {
		t.Fatalf("unarchive: %v", err)
	}
	if _, err := docService.Cancel(ctx, table, rec.ID, archived.Version+1, "admin"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := docService.Delete(ctx, table, rec.ID, "admin"); err != nil {
		t.Fatalf("delete cancelled record: %v", err)
	}
	if _, err := docService.Get(ctx, table, rec.ID); !errors.Is(err, docsvc.ErrRecordNotFound) {
		t.Fatalf("expected ErrRecordNotFound after soft delete, got %v", err)
	}

	var docStatus int
	var archivedAt, deletedAt *time.Time
	var version int64
	row := pool.QueryRow(ctx, fmt.Sprintf(`SELECT docstatus, archived_at, deleted_at, version FROM "%s" WHERE id=$1`, table.TableName), rec.ID)
	if err := row.Scan(&docStatus, &archivedAt, &deletedAt, &version); err != nil {
		t.Fatalf("scan lifecycle row: %v", err)
	}
	if docStatus != domaindoc.DocStatusCancelled || deletedAt == nil || archivedAt != nil {
		t.Fatalf("unexpected persisted lifecycle: status=%d archived=%v deleted=%v", docStatus, archivedAt, deletedAt)
	}

	// 批量：逐项返回结果，版本冲突被报告但不中断其他项。
	first, err := docService.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": "Batch A"}, Actor: "admin"})
	if err != nil {
		t.Fatalf("create batch doc: %v", err)
	}
	second, err := docService.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": "Batch B"}, Actor: "admin"})
	if err != nil {
		t.Fatalf("create batch doc: %v", err)
	}
	results, err := docService.Batch(ctx, table, "submit", []domaindoc.BatchItem{
		{ID: first.ID, Version: first.Version},
		{ID: second.ID, Version: second.Version + 9},
	}, "admin")
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if len(results) != 2 || !results[0].OK || results[1].OK {
		t.Fatalf("unexpected batch results: %+v", results)
	}
	if got, err := docService.Get(ctx, table, second.ID); err != nil || got.DocStatus != domaindoc.DocStatusDraft {
		t.Fatalf("expected second document to stay draft, got %+v err=%v", got, err)
	}

	var auditCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_audit WHERE action LIKE 'document.%'`).Scan(&auditCount); err != nil {
		t.Fatalf("count audit: %v", err)
	}
	if auditCount < 6 {
		t.Fatalf("expected at least 6 document audit events, got %d", auditCount)
	}
}

func TestMasterDetailAndReferenceIntegrity(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docRecordRepo := postgresdoc.NewRecordRepository(pool)

	auditService := auditsvc.NewService(auditRepo)
	schemaApplier := docsvc.NewSchemaApplier(pool, docSchemaRepo)
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier)
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)
	ctx := context.Background()

	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "md", Name: "Master Detail", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	master, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID, LogicalID: "purchase_order", Name: "purchase_order",
		Kind: domainmeta.ResourceKindEntity, Label: "Purchase Order",
	}, "admin")
	if err != nil {
		t.Fatalf("register master: %v", err)
	}
	child, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID, LogicalID: "purchase_order_line", Name: "purchase_order_line",
		Kind: domainmeta.ResourceKindEntity, Label: "Purchase Order Line",
	}, "admin")
	if err != nil {
		t.Fatalf("register child: %v", err)
	}

	for _, f := range []domainmeta.Field{
		{ResourceID: master.ID, LogicalID: "title", Name: "title", Label: "Title", FieldType: domainmeta.FieldTypeString, Required: true},
		{ResourceID: master.ID, LogicalID: "total", Name: "total", Label: "Total", FieldType: domainmeta.FieldTypeFormula, Formula: `sum(items, "line_total")`},
		{ResourceID: child.ID, LogicalID: "vendor", Name: "vendor", Label: "Vendor", FieldType: domainmeta.FieldTypeString},
		{ResourceID: child.ID, LogicalID: "amount", Name: "amount", Label: "Amount", FieldType: domainmeta.FieldTypeInteger, Required: true},
		{ResourceID: child.ID, LogicalID: "qty", Name: "qty", Label: "Qty", FieldType: domainmeta.FieldTypeInteger, Required: true},
		{ResourceID: child.ID, LogicalID: "line_total", Name: "line_total", Label: "Line Total", FieldType: domainmeta.FieldTypeFormula, Formula: "amount * qty"},
		{ResourceID: child.ID, LogicalID: "parent_id", Name: "parent_id", Label: "Order", FieldType: domainmeta.FieldTypeReference, Required: true, ReferenceResourceID: master.ID},
	} {
		if _, err := metaService.RegisterField(ctx, f, "admin"); err != nil {
			t.Fatalf("register field %q: %v", f.LogicalID, err)
		}
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO mw_relation (package_id, name, source_resource_id, target_resource_id, kind, owner_field) VALUES ($1::uuid, 'items', $2::uuid, $3::uuid, 'master_detail', 'parent_id')`,
		pkg.ID, master.ID, child.ID,
	); err != nil {
		t.Fatalf("insert relation: %v", err)
	}
	if _, err := metaService.PublishPackage(ctx, pkg.ID, "1.0.0", "admin"); err != nil {
		t.Fatalf("publish package: %v", err)
	}

	table, err := docSchemaRepo.GetTable(ctx, master.ID, "")
	if err != nil || table == nil {
		t.Fatalf("master table: %v (%v)", err, table)
	}
	if len(table.Relations) != 1 {
		t.Fatalf("expected 1 materialized relation, got %d", len(table.Relations))
	}
	rel := table.Relations[0]
	if rel.Name != "items" || rel.OwnerField != "parent_id" || rel.ChildTableName != "mw_doc_md_purchase_order_line" {
		t.Fatalf("unexpected relation: %+v", rel)
	}

	rec, err := docService.Create(ctx, table, domaindoc.CreateInput{
		Actor: "admin",
		Data: map[string]any{
			"title": "PO-1",
			"items": []any{
				map[string]any{"vendor": "acme", "amount": 2, "qty": 10},
				map[string]any{"vendor": "globex", "amount": 3, "qty": 5},
			},
		},
	})
	if err != nil {
		t.Fatalf("create master-detail: %v", err)
	}

	got, err := docService.Get(ctx, table, rec.ID)
	if err != nil {
		t.Fatalf("get master: %v", err)
	}
	if total, ok := got.Data["total"].(int64); !ok || total != 35 {
		t.Fatalf("expected total 35 from line formulas (2*10+3*5), got %#v", got.Data["total"])
	}
	children, err := docRecordRepo.ListByOwner(ctx, rel.ChildTableName, rel.OwnerField, rec.ID)
	if err != nil || len(children) != 2 {
		t.Fatalf("expected 2 children, got %d (%v)", len(children), err)
	}

	// Replace：更新第一行、追加一行、删除第二行。
	keptID := children[0].ID
	updated, err := docService.Update(ctx, table, domaindoc.UpdateInput{
		ID: rec.ID, Version: rec.Version, Actor: "admin",
		Data: map[string]any{
			"items": []any{
				map[string]any{"id": keptID, "vendor": "acme", "amount": 7, "qty": 1},
				map[string]any{"vendor": "initech", "amount": 3, "qty": 1},
			},
		},
	})
	if err != nil {
		t.Fatalf("update master-detail: %v", err)
	}
	if total, ok := updated.Data["total"].(formula.DecimalValue); !ok || total.Cmp(decimal.New(10, 0)) != 0 {
		t.Fatalf("expected total 10 after replace, got %#v", updated.Data["total"])
	}
	liveChildren, err := docRecordRepo.ListByOwner(ctx, rel.ChildTableName, rel.OwnerField, rec.ID)
	if err != nil || len(liveChildren) != 2 {
		t.Fatalf("expected 2 live children after replace, got %d (%v)", len(liveChildren), err)
	}

	if err := docService.Delete(ctx, table, rec.ID, "admin"); !errors.Is(err, docsvc.ErrHasChildren) {
		t.Fatalf("expected ErrHasChildren while children live, got %v", err)
	}
	if _, err := docService.Update(ctx, table, domaindoc.UpdateInput{
		ID: rec.ID, Version: updated.Version, Actor: "admin",
		Data: map[string]any{"items": []any{}},
	}); err != nil {
		t.Fatalf("clear children: %v", err)
	}
	if err := docService.Delete(ctx, table, rec.ID, "admin"); err != nil {
		t.Fatalf("delete after clearing children: %v", err)
	}
}

func TestPackageSeedInstallation(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	permRepo := postgresperm.NewRepository(pool)
	workflowRepo := postgresworkflow.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	seedSink := seeding.New(permRepo, workflowRepo)
	metaService := appsvc.NewService(metaRepo, auditsvc.NewService(auditRepo), nil, appsvc.WithSeedSink(seedSink))
	ctx := context.Background()

	manifest := domainmeta.Manifest{
		APIVersion:  domainmeta.ManifestAPIVersion,
		Kind:        domainmeta.ManifestKind,
		Namespace:   "seedtest",
		Name:        "Seed Test",
		PackageKind: domainmeta.PackageKindIndustry,
		Version:     "1.0.0",
		Resources: []domainmeta.ManifestResource{
			{
				LogicalID: "customer",
				Name:      "customer",
				Kind:      domainmeta.ResourceKindEntity,
				Fields: []domainmeta.ManifestField{
					{LogicalID: "name", Name: "name", Type: domainmeta.FieldTypeString, Required: true},
				},
			},
		},
		Seeds: &domainmeta.ManifestSeeds{
			Roles: []domainmeta.ManifestRole{
				{Key: "manager", Name: "IT Manager", Description: "first"},
			},
			Grants: []domainmeta.ManifestGrant{
				{Role: "manager", Resource: "customer", Action: "document.update", Effect: domainmeta.ManifestEffectAllow},
			},
			Workflows: []domainmeta.ManifestWorkflow{
				{
					LogicalID:    "customer_review",
					Name:         "Customer review",
					Resource:     "customer",
					InitialState: "draft",
					States: []domainmeta.ManifestWorkflowState{
						{Code: "draft"}, {Code: "approved", Final: true},
					},
					Transitions: []domainmeta.ManifestWorkflowTransition{
						{Action: "approve", From: "draft", To: "approved"},
					},
				},
			},
		},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	first, err := metaService.InstallPackage(ctx, raw, "admin")
	if err != nil {
		t.Fatalf("install: %v", err)
	}

	pkg, err := metaRepo.GetPackageByNamespace(ctx, "seedtest")
	if err != nil || pkg == nil {
		t.Fatalf("get package: %v", err)
	}
	res, err := metaRepo.GetResourceByLogicalID(ctx, pkg.ID, "customer")
	if err != nil || res == nil {
		t.Fatalf("get resource: %v", err)
	}

	role, err := permRepo.GetRoleByName(ctx, "IT Manager")
	if err != nil || role == nil {
		t.Fatalf("seeded role missing: %v", err)
	}
	if role.Description != "first" {
		t.Fatalf("role description = %q", role.Description)
	}
	grants, err := permRepo.ListGrantsByRolesAndResource(ctx, []string{role.ID}, res.ID)
	if err != nil || len(grants) != 1 || grants[0].Effect != domainperm.EffectAllow {
		t.Fatalf("seeded grant missing: %v %#v", err, grants)
	}
	def, err := workflowRepo.GetDefinitionByResourceLogical(ctx, res.ID, "customer_review")
	if err != nil || def == nil {
		t.Fatalf("seeded workflow missing: %v", err)
	}
	if def.InitialState != "draft" || len(def.States) != 2 || len(def.Transitions) != 1 {
		t.Fatalf("seeded workflow wrong: %+v", def)
	}

	// 升级会刷新种子数据。
	manifest.Version = "1.1.0"
	manifest.Seeds.Roles[0].Description = "second"
	manifest.Seeds.Workflows[0].States = append(manifest.Seeds.Workflows[0].States,
		domainmeta.ManifestWorkflowState{Code: "archived", Final: true})
	manifest.Seeds.Workflows[0].Transitions = append(manifest.Seeds.Workflows[0].Transitions,
		domainmeta.ManifestWorkflowTransition{Action: "archive", From: "draft", To: "archived"})
	raw, _ = json.Marshal(manifest)
	if _, err := metaService.InstallPackage(ctx, raw, "admin"); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	role, err = permRepo.GetRoleByName(ctx, "IT Manager")
	if err != nil || role == nil || role.Description != "second" {
		t.Fatalf("upgrade did not refresh role: %v %#v", err, role)
	}
	def, err = workflowRepo.GetDefinitionByResourceLogical(ctx, res.ID, "customer_review")
	if err != nil || def == nil || len(def.States) != 3 || len(def.Transitions) != 2 {
		t.Fatalf("upgrade did not refresh workflow: %v %#v", err, def)
	}

	// 回滚恢复首个修订版本中记录的种子数据。
	if _, err := metaService.RollbackPackage(ctx, "seedtest", first.RevisionID, "admin"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	role, err = permRepo.GetRoleByName(ctx, "IT Manager")
	if err != nil || role == nil || role.Description != "first" {
		t.Fatalf("rollback did not restore role: %v %#v", err, role)
	}
	def, err = workflowRepo.GetDefinitionByResourceLogical(ctx, res.ID, "customer_review")
	if err != nil || def == nil || len(def.States) != 2 || len(def.Transitions) != 1 {
		t.Fatalf("rollback did not restore workflow: %v %#v", err, def)
	}

	// 停用会保留种子数据，已指派的操作者不会丢失任何内容。
	if _, err := metaService.DeactivatePackage(ctx, "seedtest", "admin"); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if role, err = permRepo.GetRoleByName(ctx, "IT Manager"); err != nil || role == nil {
		t.Fatalf("deactivation removed role: %v", err)
	}
	if _, err := metaService.ReactivatePackage(ctx, "seedtest", "admin"); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
}

// TestDocumentList 验证列表查询的 SQL 语义：默认排除软删除、
// 过滤、状态筛选、稳定分页与总数。
func TestDocumentList(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docRecordRepo := postgresdoc.NewRecordRepository(pool)

	auditService := auditsvc.NewService(auditRepo)
	schemaApplier := docsvc.NewSchemaApplier(pool, docSchemaRepo)
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier)
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)

	ctx := context.Background()
	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "list", Name: "List Test", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID,
		LogicalID: "article",
		Name:      "article",
		Kind:      domainmeta.ResourceKindEntity,
		Label:     "Article",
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
	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil || table == nil {
		t.Fatalf("get table: %v", err)
	}

	titles := []string{"alpha", "bravo", "charlie", "delta", "echo"}
	created := make([]*domaindoc.Record, 0, len(titles))
	for _, title := range titles {
		rec, err := docService.Create(ctx, table, domaindoc.CreateInput{
			Data:  map[string]any{"title": title},
			Actor: "admin",
		})
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		created = append(created, rec)
		time.Sleep(2 * time.Millisecond)
	}
	submitted, err := docService.Submit(ctx, table, created[0].ID, created[0].Version, "admin")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := docService.Delete(ctx, table, created[4].ID, "admin"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	all, err := docService.List(ctx, table, domaindoc.ListQuery{Limit: 10, Sort: "created_at"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if all.Total != 4 || len(all.Items) != 4 {
		t.Fatalf("default list total=%d items=%d, want 4", all.Total, len(all.Items))
	}
	for i, item := range all.Items {
		if item.ID == created[4].ID {
			t.Fatalf("soft-deleted record leaked into list")
		}
		if i > 0 && all.Items[i-1].CreatedAt.After(item.CreatedAt) {
			t.Fatalf("created_at sort not ascending")
		}
	}

	page, err := docService.List(ctx, table, domaindoc.ListQuery{Limit: 2, Offset: 1, Sort: "-created_at"})
	if err != nil {
		t.Fatalf("list page: %v", err)
	}
	if page.Total != 4 || len(page.Items) != 2 {
		t.Fatalf("page total=%d items=%d, want total 4 items 2", page.Total, len(page.Items))
	}

	filtered, err := docService.List(ctx, table, domaindoc.ListQuery{Filters: map[string]string{"title": "bravo"}})
	if err != nil {
		t.Fatalf("list filtered: %v", err)
	}
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].Data["title"] != "bravo" {
		t.Fatalf("filtered = %+v", filtered.Items)
	}

	status := domaindoc.DocStatusSubmitted
	byStatus, err := docService.List(ctx, table, domaindoc.ListQuery{Status: &status})
	if err != nil {
		t.Fatalf("list by status: %v", err)
	}
	if byStatus.Total != 1 || byStatus.Items[0].ID != submitted.ID {
		t.Fatalf("by status = %+v", byStatus.Items)
	}

	onlyDeleted, err := docService.List(ctx, table, domaindoc.ListQuery{Deleted: "only"})
	if err != nil {
		t.Fatalf("list deleted only: %v", err)
	}
	if onlyDeleted.Total != 1 || onlyDeleted.Items[0].ID != created[4].ID {
		t.Fatalf("deleted only = %+v", onlyDeleted.Items)
	}

	includeDeleted, err := docService.List(ctx, table, domaindoc.ListQuery{Deleted: "include"})
	if err != nil {
		t.Fatalf("list include deleted: %v", err)
	}
	if includeDeleted.Total != 5 {
		t.Fatalf("include deleted total=%d, want 5", includeDeleted.Total)
	}
}

// TestDocumentRestore 验证软删除记录的恢复：可见性、重复恢复拒绝、
// 乐观锁与恢复后列表语义。
func TestDocumentRestore(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)

	metaRepo := postgresmeta.NewRepository(pool)
	auditRepo := postgresaudit.NewRepository(pool)
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docRecordRepo := postgresdoc.NewRecordRepository(pool)

	auditService := auditsvc.NewService(auditRepo)
	schemaApplier := docsvc.NewSchemaApplier(pool, docSchemaRepo)
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier)
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)

	ctx := context.Background()
	pkg, err := metaService.RegisterPackage(ctx, domainmeta.Package{Namespace: "restore", Name: "Restore Test", Kind: domainmeta.PackageKindIndustry}, "admin")
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	res, err := metaService.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID, LogicalID: "article", Name: "article",
		Kind: domainmeta.ResourceKindEntity, Label: "Article",
	}, "admin")
	if err != nil {
		t.Fatalf("register resource: %v", err)
	}
	if _, err := metaService.RegisterField(ctx, domainmeta.Field{
		ResourceID: res.ID, LogicalID: "title", Name: "title", Label: "Title",
		FieldType: domainmeta.FieldTypeString, Required: true,
	}, "admin"); err != nil {
		t.Fatalf("register field: %v", err)
	}
	if _, err := metaService.PublishPackage(ctx, pkg.ID, "1.0.0", "admin"); err != nil {
		t.Fatalf("publish package: %v", err)
	}
	table, err := docSchemaRepo.GetTable(ctx, res.ID, "")
	if err != nil || table == nil {
		t.Fatalf("get table: %v", err)
	}

	first, err := docService.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": "one"}, Actor: "admin"})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := docService.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": "two"}, Actor: "admin"})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	if err := docService.Delete(ctx, table, second.ID, "admin"); err != nil {
		t.Fatalf("delete second: %v", err)
	}
	if _, err := docService.Get(ctx, table, second.ID); !errors.Is(err, docsvc.ErrRecordNotFound) {
		t.Fatalf("expected deleted record hidden, got %v", err)
	}

	trash, err := docService.List(ctx, table, domaindoc.ListQuery{Deleted: "only"})
	if err != nil || trash.Total != 1 || trash.Items[0].ID != second.ID {
		t.Fatalf("deleted list = %+v err=%v", trash, err)
	}

	restored, err := docService.Restore(ctx, table, second.ID, trash.Items[0].Version, "admin")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.DeletedAt != nil || restored.Version != second.Version+2 {
		t.Fatalf("restored record = %+v", restored)
	}
	live, err := docService.List(ctx, table, domaindoc.ListQuery{})
	if err != nil || live.Total != 2 {
		t.Fatalf("live list total=%d err=%v", live.Total, err)
	}
	trash, err = docService.List(ctx, table, domaindoc.ListQuery{Deleted: "only"})
	if err != nil || trash.Total != 0 {
		t.Fatalf("deleted list after restore total=%d err=%v", trash.Total, err)
	}

	if _, err := docService.Restore(ctx, table, second.ID, restored.Version, "admin"); !errors.Is(err, docsvc.ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState restoring live record, got %v", err)
	}

	third, err := docService.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": "three"}, Actor: "admin"})
	if err != nil {
		t.Fatalf("create third: %v", err)
	}
	if err := docService.Delete(ctx, table, third.ID, "admin"); err != nil {
		t.Fatalf("delete third: %v", err)
	}
	if _, err := docService.Restore(ctx, table, third.ID, third.Version, "admin"); !errors.Is(err, docsvc.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict, got %v", err)
	}
	if _, err := docService.Restore(ctx, table, third.ID, 0, ""); !errors.Is(err, docsvc.ErrActorRequired) {
		t.Fatalf("expected ErrActorRequired, got %v", err)
	}
	_ = first
}
