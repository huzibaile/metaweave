//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

func TestPackageAssetsAreVersionedAndServed(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	ctx := context.Background()

	repo := postgresmeta.NewRepository(pool)
	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	svc := appsvc.NewService(repo, auditService, docsvc.NewSchemaApplier(pool, postgresdoc.NewSchemaRepository(pool)))

	manifest := domainmeta.Manifest{
		APIVersion: domainmeta.ManifestAPIVersion, Kind: domainmeta.ManifestKind,
		Namespace: "acme", Name: "Acme", PackageKind: domainmeta.PackageKindIndustry, Version: "1.0.0",
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	makeAsset := func(content string) domainmeta.PackageAsset {
		digest := sha256.Sum256([]byte(content))
		return domainmeta.PackageAsset{
			Path: "assets/logo.txt", MediaType: "text/plain", Size: int64(len(content)),
			SHA256: hex.EncodeToString(digest[:]), Content: []byte(content),
		}
	}
	first := makeAsset("v1")
	manifest.Assets = []domainmeta.ManifestAsset{{Path: first.Path, SHA256: first.SHA256}}
	raw, err = json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if _, err := svc.InstallPackageWithAssets(ctx, raw, []domainmeta.PackageAsset{first}, "admin"); err != nil {
		t.Fatalf("install: %v", err)
	}
	asset, err := svc.GetPackageAsset(ctx, "acme", "assets/logo.txt")
	if err != nil {
		t.Fatalf("get asset: %v", err)
	}
	if string(asset.Content) != "v1" || asset.MediaType != "text/plain" {
		t.Fatalf("asset = %+v", asset)
	}

	// 同一清单版本但资产内容不同属于冲突，必须整体拒绝。
	second := makeAsset("v2")
	manifest.Assets = []domainmeta.ManifestAsset{{Path: second.Path, SHA256: second.SHA256}}
	raw2, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal second manifest: %v", err)
	}
	_, err = svc.InstallPackageWithAssets(ctx, raw2, []domainmeta.PackageAsset{second}, "admin")
	if !errors.Is(err, appsvc.ErrInstallConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	asset, err = svc.GetPackageAsset(ctx, "acme", "assets/logo.txt")
	if err != nil || string(asset.Content) != "v1" {
		t.Fatalf("asset changed after conflict: %+v err=%v", asset, err)
	}
}

func TestPackageAssetsFollowPublishedRevision(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	ctx := context.Background()

	repo := postgresmeta.NewRepository(pool)
	auditService := auditsvc.NewService(postgresaudit.NewRepository(pool))
	svc := appsvc.NewService(repo, auditService, nil)

	install := func(version, content string) {
		t.Helper()
		manifest := domainmeta.Manifest{
			APIVersion: domainmeta.ManifestAPIVersion, Kind: domainmeta.ManifestKind,
			Namespace: "acme", Name: "Acme", PackageKind: domainmeta.PackageKindIndustry, Version: version,
		}
		digest := sha256.Sum256([]byte(content))
		asset := domainmeta.PackageAsset{
			Path: "assets/logo.txt", MediaType: "text/plain", Size: int64(len(content)),
			SHA256: hex.EncodeToString(digest[:]), Content: []byte(content),
		}
		manifest.Assets = []domainmeta.ManifestAsset{{Path: asset.Path, SHA256: asset.SHA256}}
		raw, err := json.Marshal(manifest)
		if err != nil {
			t.Fatalf("marshal manifest: %v", err)
		}
		if _, err := svc.InstallPackageWithAssets(ctx, raw, []domainmeta.PackageAsset{asset}, "admin"); err != nil {
			t.Fatalf("install %s: %v", version, err)
		}
	}
	install("1.0.0", "v1")
	install("1.1.0", "v2")
	asset, err := svc.GetPackageAsset(ctx, "acme", "assets/logo.txt")
	if err != nil || string(asset.Content) != "v2" {
		t.Fatalf("asset after upgrade = %+v err=%v", asset, err)
	}
	var firstRevision string
	if err := pool.QueryRow(ctx, `SELECT r.id FROM mw_metadata_revision r JOIN mw_package p ON p.id = r.package_id WHERE p.namespace = 'acme' AND r.version = '1.0.0'`).Scan(&firstRevision); err != nil {
		t.Fatalf("find first revision: %v", err)
	}
	if _, err := svc.RollbackPackage(ctx, "acme", firstRevision, "admin"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	asset, err = svc.GetPackageAsset(ctx, "acme", "assets/logo.txt")
	if err != nil || string(asset.Content) != "v1" {
		t.Fatalf("asset after rollback = %+v err=%v", asset, err)
	}
}
