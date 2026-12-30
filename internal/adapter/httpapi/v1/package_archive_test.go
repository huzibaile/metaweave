package v1

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

func buildArchive(t *testing.T, files []archiveFile) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, file := range files {
		header := &zip.FileHeader{Name: file.name, Method: zip.Deflate}
		if file.mode != 0 {
			header.SetMode(file.mode)
		}
		entry, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatalf("create archive entry: %v", err)
		}
		if _, err := entry.Write(file.content); err != nil {
			t.Fatalf("write archive entry: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	return buffer.Bytes()
}

type archiveFile struct {
	name    string
	content []byte
	mode    os.FileMode
}

func TestReadPackageArchive(t *testing.T) {
	raw := buildArchive(t, []archiveFile{
		{name: "manifest.json", content: []byte(`{"namespace":"acme"}`)},
		{name: "assets/logo.png", content: []byte("png-bytes")},
		{name: "assets/docs/readme.txt", content: []byte("hello")},
	})
	manifest, assets, err := readPackageArchive(raw)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	if string(manifest) != `{"namespace":"acme"}` {
		t.Fatalf("manifest = %s", manifest)
	}
	if len(assets) != 2 {
		t.Fatalf("assets = %d", len(assets))
	}
	if assets[0].Path != "assets/logo.png" || assets[0].MediaType != "image/png" || assets[0].Size != int64(len("png-bytes")) {
		t.Fatalf("asset = %+v", assets[0])
	}
	if len(assets[0].SHA256) != 64 {
		t.Fatalf("sha256 = %q", assets[0].SHA256)
	}
}

func TestReadPackageArchiveRejectsUnsafeInput(t *testing.T) {
	cases := map[string][]archiveFile{
		"missing manifest": {{name: "assets/a.txt", content: []byte("x")}},
		"duplicate manifest": {
			{name: "manifest.json", content: []byte("{}")},
			{name: "manifest.json", content: []byte("{}")},
		},
		"root file": {
			{name: "manifest.json", content: []byte("{}")},
			{name: "other.txt", content: []byte("x")},
		},
		"traversal": {
			{name: "manifest.json", content: []byte("{}")},
			{name: "assets/../evil.txt", content: []byte("x")},
		},
		"backslash": {
			{name: "manifest.json", content: []byte("{}")},
			{name: `assets\evil.txt`, content: []byte("x")},
		},
		"symlink": {
			{name: "manifest.json", content: []byte("{}")},
			{name: "assets/link", content: []byte("target"), mode: os.ModeSymlink | 0o777},
		},
		"duplicate asset": {
			{name: "manifest.json", content: []byte("{}")},
			{name: "assets/a.txt", content: []byte("x")},
			{name: "assets/a.txt", content: []byte("y")},
		},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := readPackageArchive(buildArchive(t, files)); err == nil {
				t.Fatal("expected archive to be rejected")
			}
		})
	}
}

func TestInstallPackageZIPEndpoint(t *testing.T) {
	meta := &mockMetadataService{installRecord: &domainmeta.InstallRecord{ID: "rec-1", Operation: domainmeta.InstallOpInstall}}
	handler := NewHandler(Services{Metadata: meta, Permission: &mockPermissionService{decision: testAllowDecision}})
	raw := buildArchive(t, []archiveFile{
		{name: "manifest.json", content: []byte(`{"namespace":"acme"}`)},
		{name: "assets/logo.png", content: []byte("png")},
	})
	req := httptest.NewRequest(http.MethodPost, "/packages/install", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/zip")
	req.Header.Set("X-Actor-ID", testActorID)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.String())
	}
	if len(meta.lastAssets) != 1 || meta.lastAssets[0].Path != "assets/logo.png" {
		t.Fatalf("assets = %+v", meta.lastAssets)
	}
}

func TestInstallPackageZIPEndpointRejectsInvalidArchive(t *testing.T) {
	handler := NewHandler(Services{Metadata: &mockMetadataService{}, Permission: &mockPermissionService{decision: testAllowDecision}})
	req := httptest.NewRequest(http.MethodPost, "/packages/install", strings.NewReader("not a zip"))
	req.Header.Set("Content-Type", "application/zip")
	req.Header.Set("X-Actor-ID", testActorID)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rr.Code)
	}
}

func TestGetPackageAssetEndpoint(t *testing.T) {
	meta := &mockMetadataService{assets: map[string]*domainmeta.PackageAsset{
		"acme/assets/logo.png": {Path: "assets/logo.png", MediaType: "image/png", SHA256: strings.Repeat("a", 64), Content: []byte("png")},
	}}
	handler := NewHandler(Services{Metadata: meta})
	req := httptest.NewRequest(http.MethodGet, "/apps/acme/assets/logo.png", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || rr.Body.String() != "png" {
		t.Fatalf("status = %d body = %q", rr.Code, rr.Body.String())
	}
	if rr.Header().Get("Content-Type") != "image/png" || rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers = %v", rr.Header())
	}
	if rr.Header().Get("ETag") == "" {
		t.Fatal("expected etag")
	}
}

func TestGetPackageAssetNotModified(t *testing.T) {
	meta := &mockMetadataService{assets: map[string]*domainmeta.PackageAsset{
		"acme/assets/a.txt": {Path: "assets/a.txt", MediaType: "text/plain", SHA256: "abc", Content: []byte("data")},
	}}
	handler := NewHandler(Services{Metadata: meta})
	req := httptest.NewRequest(http.MethodGet, "/apps/acme/assets/a.txt", nil)
	req.Header.Set("If-None-Match", `"abc"`)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotModified {
		t.Fatalf("status = %d", rr.Code)
	}
}

func TestReadPackageArchiveEnforcesLimits(t *testing.T) {
	tooMany := []archiveFile{{name: "manifest.json", content: []byte("{}")}}
	for i := 0; i <= maxAssetFiles; i++ {
		tooMany = append(tooMany, archiveFile{name: "assets/f" + strings.Repeat("x", 1) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + ".txt", content: []byte("x")})
	}
	if _, _, err := readPackageArchive(buildArchive(t, tooMany)); err == nil {
		t.Fatal("expected too many assets to be rejected")
	}
	oversized := []archiveFile{
		{name: "manifest.json", content: []byte("{}")},
		{name: "assets/big.bin", content: bytes.Repeat([]byte("x"), maxAssetFileBytes+1)},
	}
	if _, _, err := readPackageArchive(buildArchive(t, oversized)); err == nil {
		t.Fatal("expected oversized asset to be rejected")
	}
}
