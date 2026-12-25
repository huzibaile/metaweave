//go:build integration

package registry_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	postgresadapter "github.com/huzibaile/metaweave/internal/adapter/postgres"
	postgresregistry "github.com/huzibaile/metaweave/internal/adapter/postgres/registry"
	appregistry "github.com/huzibaile/metaweave/internal/app/registry"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domain "github.com/huzibaile/metaweave/internal/domain/registry"
	"github.com/huzibaile/metaweave/migrations"
)

const integrationActor = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

type integrationKey struct {
	id   string
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
}

func newIntegrationKey(t *testing.T, id string) integrationKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	return integrationKey{id: id, pub: pub, priv: priv}
}

func integrationRequest(t *testing.T, key integrationKey, namespace, name, version, description string, archive []byte) appregistry.PublishRequest {
	t.Helper()
	manifest := &domainmeta.Manifest{
		APIVersion:  domainmeta.ManifestAPIVersion,
		Kind:        domainmeta.ManifestKind,
		Namespace:   namespace,
		Name:        name,
		PackageKind: domainmeta.PackageKindApplication,
		Version:     version,
		Description: description,
	}
	if err := manifest.Sign(key.id, key.priv); err != nil {
		t.Fatalf("sign manifest: %v", err)
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return appregistry.PublishRequest{Manifest: raw, Archive: append([]byte(nil), archive...)}
}

// newIntegrationDatabase 只创建一次性数据库，绝不连接 metaweave_demo 或其他业务库。
// 管理 URL 由测试运行者显式注入，默认跳过。
func newIntegrationDatabase(t *testing.T) (string, *pgxpool.Pool) {
	t.Helper()
	adminURL := os.Getenv("METAWEAVE_TEST_DATABASE_URL")
	if adminURL == "" {
		t.Skip("METAWEAVE_TEST_DATABASE_URL not set; PostgreSQL integration test skipped")
	}
	parsed, err := url.Parse(adminURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || strings.Trim(parsed.Path, "/") == "" {
		t.Fatalf("METAWEAVE_TEST_DATABASE_URL must be a postgres URL with a database path")
	}
	dbName := fmt.Sprintf("metaweave_registry_%d_%d", os.Getpid(), time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect admin database for isolated registry test: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{dbName}.Sanitize()); err != nil {
		_ = admin.Close(ctx)
		t.Fatalf("create isolated registry test database: %v", err)
	}
	_ = admin.Close(ctx)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		admin, err := pgx.Connect(ctx, adminURL)
		if err != nil {
			t.Logf("registry test cleanup: connect admin database: %v", err)
			return
		}
		defer admin.Close(ctx)
		if _, err := admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{dbName}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Logf("registry test cleanup: drop isolated database: %v", err)
		}
	})

	testURL := *parsed
	testURL.Path = "/" + dbName
	dsn := testURL.String()
	pool, err := postgresadapter.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open isolated registry test database: %v", err)
	}
	t.Cleanup(pool.Close)
	// 本切片只依赖 000037。直接执行该嵌入迁移的 Up 段，避免被同一迁移目录中
	// 其他切片尚未稳定的 000038+ 阻塞；Down 段由 DROP DATABASE 清理整库覆盖。
	// 000037 的 goose 兼容性另由实际 goose.Up 跑至 000037 的输出验证。
	rawMigration, err := migrations.FS.ReadFile("000037_package_registry.sql")
	if err != nil {
		t.Fatalf("read embedded 000037 migration: %v", err)
	}
	up := string(rawMigration)
	if idx := strings.Index(up, "-- +goose Up"); idx >= 0 {
		up = up[idx+len("-- +goose Up"):]
	}
	if idx := strings.Index(up, "-- +goose Down"); idx >= 0 {
		up = up[:idx]
	}
	if strings.TrimSpace(up) == "" {
		t.Fatal("embedded 000037 migration has empty Up section")
	}
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatalf("apply embedded 000037 migration to isolated test database: %v", err)
	}
	return dsn, pool
}

func TestRegistryPostgresPublishYankKeysAndAudit(t *testing.T) {
	_, pool := newIntegrationDatabase(t)
	ctx := context.Background()
	store := postgresregistry.NewStore(pool)
	keyA := newIntegrationKey(t, "integration-release-a")
	keyB := newIntegrationKey(t, "integration-release-b")
	trusted := map[string]ed25519.PublicKey{keyA.id: keyA.pub, keyB.id: keyB.pub}
	svc := appregistry.NewService(store, appregistry.WithTrustedKeys(trusted))

	req := integrationRequest(t, keyA, "acme", "billing", "1.0.0", "first signed release",
		[]byte("opaque registry archive: never executed by the registry"))
	artifact, created, err := svc.Publish(ctx, integrationActor, req)
	if err != nil || !created {
		t.Fatalf("publish first artifact: created=%v err=%v", created, err)
	}
	if artifact.Status != domain.StatusActive || artifact.SignatureKeyID != keyA.id || artifact.Size != int64(len(req.Archive)) {
		t.Fatalf("unexpected published metadata: %#v", artifact)
	}
	var storedManifest []byte
	var storedArchive []byte
	var storedStatus, storedBy string
	if err := pool.QueryRow(ctx, `SELECT manifest, archive, status, published_by FROM mw_package_artifact
		WHERE namespace='acme' AND name='billing' AND version='1.0.0'`).Scan(&storedManifest, &storedArchive, &storedStatus, &storedBy); err != nil {
		t.Fatalf("query stored artifact: %v", err)
	}
	if !bytes.Equal(storedArchive, req.Archive) || storedStatus != "active" || storedBy != integrationActor {
		t.Fatalf("stored artifact row wrong: status=%q by=%q archiveLen=%d", storedStatus, storedBy, len(storedArchive))
	}
	var storedObject map[string]any
	if err := json.Unmarshal(storedManifest, &storedObject); err != nil {
		t.Fatalf("stored jsonb manifest is not JSON: %v", err)
	}
	if storedObject["namespace"] != "acme" || storedObject["name"] != "billing" || storedObject["version"] != "1.0.0" {
		t.Fatalf("stored manifest coordinates wrong: %v", storedObject)
	}

	// jsonb 往返可能重排空白/键序，但服务返回的清单仍须能通过同一验签链。
	pulled, err := svc.GetManifest(ctx, integrationActor, "acme", "billing", "1.0.0")
	if err != nil {
		t.Fatalf("pull stored manifest after jsonb round trip: %v", err)
	}
	if pulled.Archive != nil || !bytes.Equal(pulled.Manifest, storedManifest) {
		t.Fatalf("pulled manifest differs from stored jsonb (archiveLen=%d manifestLen=%d)", len(pulled.Archive), len(pulled.Manifest))
	}
	archive, err := svc.GetArchive(ctx, integrationActor, "acme", "billing", "1.0.0")
	if err != nil {
		t.Fatalf("pull archive: %v", err)
	}
	if !bytes.Equal(archive.Archive, req.Archive) || !bytes.Equal(archive.Manifest, storedManifest) {
		t.Fatalf("pull archive returned wrong bytes (archiveEqual=%v manifestEqual=%v)",
			bytes.Equal(archive.Archive, req.Archive), bytes.Equal(archive.Manifest, storedManifest))
	}

	// 幂等重放不得改写原始 archive/时间，但记录一次审计；冲突不得新增审计。
	replayed, created, err := svc.Publish(ctx, integrationActor, req)
	if err != nil || created {
		t.Fatalf("idempotent replay: created=%v err=%v", created, err)
	}
	if !replayed.PublishedAt.Equal(artifact.PublishedAt.Truncate(time.Microsecond)) || replayed.SHA256 != artifact.SHA256 {
		t.Fatalf("replay changed publication metadata: %#v", replayed)
	}
	conflicting := integrationRequest(t, keyA, "acme", "billing", "1.0.0", "attempted replacement", req.Archive)
	if _, _, err := svc.Publish(ctx, integrationActor, conflicting); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("different content at same version: err=%v, want conflict", err)
	}
	if err := pool.QueryRow(ctx, `SELECT archive FROM mw_package_artifact WHERE namespace='acme' AND name='billing' AND version='1.0.0'`).Scan(&storedArchive); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedArchive, req.Archive) {
		t.Fatal("conflicting publish overwrote immutable archive")
	}

	// SemVer 列表与 yank/unyank 状态在真实 SQL 条件更新中保持不可变归档。
	yanked, err := svc.Yank(ctx, integrationActor, "acme", "billing", "1.0.0", "CVE-INTEGRATION-1")
	if err != nil || yanked.Status != domain.StatusYanked || yanked.YankReason != "CVE-INTEGRATION-1" {
		t.Fatalf("yank: %#v err=%v", yanked, err)
	}
	if _, err := svc.GetManifest(ctx, integrationActor, "acme", "billing", "1.0.0"); !errors.Is(err, domain.ErrYanked) {
		t.Fatalf("pull yanked manifest err=%v, want yanked", err)
	}
	if _, _, err := svc.Publish(ctx, integrationActor, req); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("republish yanked version err=%v, want conflict", err)
	}
	versions, err := svc.ListVersions(ctx, integrationActor, "acme", "billing", domain.ListFilter{})
	if err != nil || versions.Total != 0 {
		t.Fatalf("default list after yank: total=%d err=%v", versions.Total, err)
	}
	versions, err = svc.ListVersions(ctx, integrationActor, "acme", "billing", domain.ListFilter{IncludeYanked: true})
	if err != nil || versions.Total != 1 || versions.Versions[0].Manifest != nil || versions.Versions[0].Archive != nil {
		t.Fatalf("includeYanked list wrong: %#v err=%v", versions, err)
	}
	restored, err := svc.Unyank(ctx, integrationActor, "acme", "billing", "1.0.0")
	if err != nil || restored.Status != domain.StatusActive || restored.YankReason != "" || restored.YankedAt != nil {
		t.Fatalf("unyank: %#v err=%v", restored, err)
	}
	archive, err = svc.GetArchive(ctx, integrationActor, "acme", "billing", "1.0.0")
	if err != nil || !bytes.Equal(archive.Archive, req.Archive) {
		t.Fatalf("archive changed across yank lifecycle: err=%v", err)
	}

	// 管理 B 公钥；B 发布第二个版本，随后吊销。吊销与已发布制品的拒绝关系必须跨重启保持。
	registered, err := svc.RegisterKey(ctx, integrationActor, keyB.id, base64.StdEncoding.EncodeToString(keyB.pub))
	if err != nil || registered.Status != domain.KeyActive {
		t.Fatalf("register key B: %#v err=%v", registered, err)
	}
	reqB := integrationRequest(t, keyB, "acme", "billing", "1.1.0", "signed by managed key B", []byte("archive signed by B"))
	if _, created, err := svc.Publish(ctx, integrationActor, reqB); err != nil || !created {
		t.Fatalf("publish with registered key B: created=%v err=%v", created, err)
	}
	revoked, err := svc.RevokeKey(ctx, integrationActor, keyB.id)
	if err != nil || revoked.Status != domain.KeyRevoked || revoked.RevokedAt == nil {
		t.Fatalf("revoke key B: %#v err=%v", revoked, err)
	}
	restarted := appregistry.NewService(postgresregistry.NewStore(pool), appregistry.WithTrustedKeys(trusted))
	if _, err := restarted.GetManifest(ctx, integrationActor, "acme", "billing", "1.1.0"); !errors.Is(err, domain.ErrKeyRevoked) {
		t.Fatalf("pull artifact signed by revoked key after restart: err=%v", err)
	}
	postRevoke := integrationRequest(t, keyB, "acme", "billing", "1.2.0", "post-revoke", []byte("must not publish"))
	if _, _, err := restarted.Publish(ctx, integrationActor, postRevoke); !errors.Is(err, domain.ErrKeyRevoked) {
		t.Fatalf("publish after key revoke: err=%v", err)
	}
	if _, err := restarted.GetArchive(ctx, integrationActor, "acme", "billing", "1.0.0"); err != nil {
		t.Fatalf("key A artifact must remain pullable after key B revoke: %v", err)
	}
	keys, err := restarted.ListKeys(ctx, integrationActor)
	if err != nil || len(keys) != 1 || keys[0].KeyID != keyB.id || keys[0].Status != domain.KeyRevoked {
		t.Fatalf("persisted key list wrong: %#v err=%v", keys, err)
	}
	packages, err := restarted.ListPackages(ctx, integrationActor, domain.ListFilter{NamespacePrefix: "acme"})
	if err != nil || packages.Total != 1 || len(packages.Packages) != 1 || packages.Packages[0].Versions != 2 ||
		packages.Packages[0].LatestVersion != "1.1.0" {
		t.Fatalf("package summary after restart wrong: %#v err=%v", packages, err)
	}

	// 事务回滚验证：让 audit 插入失败（触发器），发布必须整体回滚而不是留下无审计制品。
	_, err = pool.Exec(ctx, `
		CREATE FUNCTION registry_itest_fail_audit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.action = 'registry.publish' AND NEW.version = '9.9.9' THEN
				RAISE EXCEPTION 'injected audit failure';
			END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER registry_itest_fail_audit BEFORE INSERT ON mw_package_registry_audit
		FOR EACH ROW EXECUTE FUNCTION registry_itest_fail_audit();`)
	if err != nil {
		t.Fatalf("install audit failure trigger: %v", err)
	}
	reqRollback := integrationRequest(t, keyA, "acme", "rollback", "9.9.9", "must roll back", []byte("never committed"))
	if _, _, err := svc.Publish(ctx, integrationActor, reqRollback); err == nil {
		t.Fatal("publish with failing audit insert unexpectedly succeeded")
	}
	var rollbackCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_package_artifact WHERE namespace='acme' AND name='rollback'`).Scan(&rollbackCount); err != nil {
		t.Fatal(err)
	}
	if rollbackCount != 0 {
		t.Fatalf("artifact row survived audit failure: count=%d", rollbackCount)
	}

	actions := map[string]int{}
	rows, err := pool.Query(ctx, `SELECT action, count(*) FROM mw_package_registry_audit GROUP BY action`)
	if err != nil {
		t.Fatalf("audit aggregate: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var action string
		var count int
		if err := rows.Scan(&action, &count); err != nil {
			t.Fatal(err)
		}
		actions[action] = count
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	wantActions := map[string]int{
		"registry.publish":      3,
		"registry.yank":         1,
		"registry.unyank":       1,
		"registry.key.register": 1,
		"registry.key.revoke":   1,
	}
	if fmt.Sprint(actions) != fmt.Sprint(wantActions) {
		t.Fatalf("audit actions=%v, want %v", actions, wantActions)
	}
	var idempotentReplayCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_package_registry_audit
		WHERE action='registry.publish' AND (detail->>'idempotent')::boolean = true`).Scan(&idempotentReplayCount); err != nil {
		t.Fatalf("audit jsonb detail query: %v", err)
	}
	if idempotentReplayCount != 1 {
		t.Fatalf("idempotent publish audit count=%d, want 1", idempotentReplayCount)
	}
}
