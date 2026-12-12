package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
)

const testAssetDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestManifestValidatesAssetDeclarations(t *testing.T) {
	valid := &domain.Manifest{
		APIVersion: domain.ManifestAPIVersion, Kind: domain.ManifestKind,
		Namespace: "acme", Name: "Acme", PackageKind: domain.PackageKindIndustry, Version: "1.0.0",
		Assets: []domain.ManifestAsset{{Path: "assets/logo.txt", SHA256: testAssetDigest}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	cases := map[string]domain.ManifestAsset{
		"uppercase digest": {Path: "assets/a.txt", SHA256: strings.ToUpper(testAssetDigest)},
		"short digest":     {Path: "assets/a.txt", SHA256: "abc"},
		"traversal":        {Path: "assets/../evil.txt", SHA256: testAssetDigest},
		"backslash":        {Path: `assets\evil.txt`, SHA256: testAssetDigest},
		"outside assets":   {Path: "other/a.txt", SHA256: testAssetDigest},
		"absolute":         {Path: "/assets/a.txt", SHA256: testAssetDigest},
		"empty path":       {Path: "", SHA256: testAssetDigest},
	}
	for name, asset := range cases {
		t.Run(name, func(t *testing.T) {
			m := *valid
			m.Assets = []domain.ManifestAsset{asset}
			if err := m.Validate(); err == nil {
				t.Fatal("expected invalid asset declaration to be rejected")
			}
		})
	}
	duplicate := *valid
	duplicate.Assets = []domain.ManifestAsset{
		{Path: "assets/a.txt", SHA256: testAssetDigest},
		{Path: "assets/a.txt", SHA256: strings.Repeat("a", 64)},
	}
	if err := duplicate.Validate(); err == nil {
		t.Fatal("expected duplicate asset path to be rejected")
	}
}

func TestInstallRequiresDeclaredAssets(t *testing.T) {
	svc, _ := installSvc()
	m := &domain.Manifest{
		APIVersion: domain.ManifestAPIVersion, Kind: domain.ManifestKind,
		Namespace: "acme", Name: "Acme", PackageKind: domain.PackageKindIndustry, Version: "1.0.0",
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	asset := domain.PackageAsset{Path: "assets/a.txt", SHA256: testAssetDigest, Content: []byte("x")}
	if _, err := svc.InstallPackageWithAssets(context.Background(), raw, []domain.PackageAsset{asset}, "tester"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected undeclared assets to be rejected, got %v", err)
	}
}

func TestInstallRejectsTamperedAssets(t *testing.T) {
	declared := domain.PackageAsset{Path: "assets/a.txt", SHA256: testAssetDigest, Content: []byte("x")}
	cases := map[string]struct {
		assets []domain.PackageAsset
		mutate func(*domain.Manifest)
	}{
		"digest mismatch": {assets: []domain.PackageAsset{{Path: "assets/a.txt", SHA256: strings.Repeat("b", 64), Content: []byte("y")}}},
		"undeclared path": {assets: []domain.PackageAsset{{Path: "assets/b.txt", SHA256: testAssetDigest, Content: []byte("x")}}},
		"missing asset":   {assets: nil},
		"extra asset":     {assets: []domain.PackageAsset{declared, {Path: "assets/b.txt", SHA256: testAssetDigest, Content: []byte("x")}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			svc, _ := installSvc()
			m := &domain.Manifest{
				APIVersion: domain.ManifestAPIVersion, Kind: domain.ManifestKind,
				Namespace: "acme", Name: "Acme", PackageKind: domain.PackageKindIndustry, Version: "1.0.0",
				Assets: []domain.ManifestAsset{{Path: "assets/a.txt", SHA256: testAssetDigest}},
			}
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if _, err := svc.InstallPackageWithAssets(context.Background(), raw, tc.assets, "tester"); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected invalid input, got %v", err)
			}
		})
	}
}

func TestInstallAcceptsMatchingDeclaredAssets(t *testing.T) {
	svc, _ := installSvc()
	m := &domain.Manifest{
		APIVersion: domain.ManifestAPIVersion, Kind: domain.ManifestKind,
		Namespace: "acme", Name: "Acme", PackageKind: domain.PackageKindIndustry, Version: "1.0.0",
		Assets: []domain.ManifestAsset{{Path: "assets/a.txt", SHA256: testAssetDigest}},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	asset := domain.PackageAsset{Path: "assets/a.txt", SHA256: testAssetDigest, Content: []byte("x"), MediaType: "text/plain"}
	if _, err := svc.InstallPackageWithAssets(context.Background(), raw, []domain.PackageAsset{asset}, "tester"); err != nil {
		t.Fatalf("install: %v", err)
	}
	if _, err := svc.GetPackageAsset(context.Background(), "acme", "assets/a.txt"); err != nil {
		t.Fatalf("get asset: %v", err)
	}
}
