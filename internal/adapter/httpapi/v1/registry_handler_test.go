package v1

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appregistry "github.com/huzibaile/metaweave/internal/app/registry"
	domain "github.com/huzibaile/metaweave/internal/domain/registry"
)

const registryTestActor = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

type fakeRegistryService struct {
	publishFn      func(context.Context, string, appregistry.PublishRequest) (*domain.Artifact, bool, error)
	manifestFn     func(context.Context, string, string, string, string) (*domain.Artifact, error)
	archiveFn      func(context.Context, string, string, string, string) (*domain.Artifact, error)
	listPackagesFn func(context.Context, string, domain.ListFilter) (*domain.PackageList, error)
	listVersionsFn func(context.Context, string, string, string, domain.ListFilter) (*domain.VersionList, error)
	yankFn         func(context.Context, string, string, string, string, string) (*domain.Artifact, error)
	unyankFn       func(context.Context, string, string, string, string) (*domain.Artifact, error)
}

func (f *fakeRegistryService) Publish(ctx context.Context, actor string, req appregistry.PublishRequest) (*domain.Artifact, bool, error) {
	if f.publishFn == nil {
		return nil, false, errors.New("unexpected Publish call")
	}
	return f.publishFn(ctx, actor, req)
}

func (f *fakeRegistryService) GetManifest(ctx context.Context, actor, namespace, name, version string) (*domain.Artifact, error) {
	if f.manifestFn == nil {
		return nil, errors.New("unexpected GetManifest call")
	}
	return f.manifestFn(ctx, actor, namespace, name, version)
}

func (f *fakeRegistryService) GetArchive(ctx context.Context, actor, namespace, name, version string) (*domain.Artifact, error) {
	if f.archiveFn == nil {
		return nil, errors.New("unexpected GetArchive call")
	}
	return f.archiveFn(ctx, actor, namespace, name, version)
}

func (f *fakeRegistryService) ListPackages(ctx context.Context, actor string, filter domain.ListFilter) (*domain.PackageList, error) {
	if f.listPackagesFn == nil {
		return nil, errors.New("unexpected ListPackages call")
	}
	return f.listPackagesFn(ctx, actor, filter)
}

func (f *fakeRegistryService) ListVersions(ctx context.Context, actor, namespace, name string, filter domain.ListFilter) (*domain.VersionList, error) {
	if f.listVersionsFn == nil {
		return nil, errors.New("unexpected ListVersions call")
	}
	return f.listVersionsFn(ctx, actor, namespace, name, filter)
}

func (f *fakeRegistryService) Yank(ctx context.Context, actor, namespace, name, version, reason string) (*domain.Artifact, error) {
	if f.yankFn == nil {
		return nil, errors.New("unexpected Yank call")
	}
	return f.yankFn(ctx, actor, namespace, name, version, reason)
}

func (f *fakeRegistryService) Unyank(ctx context.Context, actor, namespace, name, version string) (*domain.Artifact, error) {
	if f.unyankFn == nil {
		return nil, errors.New("unexpected Unyank call")
	}
	return f.unyankFn(ctx, actor, namespace, name, version)
}

func newRegistryTestHTTP(svc RegistryService) http.Handler {
	h := &Handler{router: http.NewServeMux(), opsRouter: http.NewServeMux()}
	h.registerRegistryRoutes(svc)
	// 与生产挂载一致：处理器内部路径无 /api/v1，上层剥离版本前缀。
	return http.StripPrefix("/api/v1", h.router)
}

func registryHTTPRequest(method, path, actor, body, contentType string) *http.Request {
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	if actor != "" {
		req.Header.Set("X-Actor-ID", actor)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req
}

func serveRegistryHTTP(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRegistryRoutesNilServiceAndAuthentication(t *testing.T) {
	// nil 服务不注册路由，已有同路径 mux 行为（404）不受影响。
	h := &Handler{router: http.NewServeMux(), opsRouter: http.NewServeMux()}
	h.registerRegistryRoutes(nil)
	rec := serveRegistryHTTP(http.StripPrefix("/api/v1", h.router),
		registryHTTPRequest(http.MethodGet, "/registry/packages", registryTestActor, "", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("nil service registered routes: status=%d", rec.Code)
	}

	called := false
	fake := &fakeRegistryService{
		publishFn: func(context.Context, string, appregistry.PublishRequest) (*domain.Artifact, bool, error) {
			called = true
			return nil, false, nil
		},
		manifestFn: func(context.Context, string, string, string, string) (*domain.Artifact, error) {
			called = true
			return nil, nil
		},
		archiveFn: func(context.Context, string, string, string, string) (*domain.Artifact, error) {
			called = true
			return nil, nil
		},
		listPackagesFn: func(context.Context, string, domain.ListFilter) (*domain.PackageList, error) {
			called = true
			return nil, nil
		},
		listVersionsFn: func(context.Context, string, string, string, domain.ListFilter) (*domain.VersionList, error) {
			called = true
			return nil, nil
		},
		yankFn: func(context.Context, string, string, string, string, string) (*domain.Artifact, error) {
			called = true
			return nil, nil
		},
		unyankFn: func(context.Context, string, string, string, string) (*domain.Artifact, error) {
			called = true
			return nil, nil
		},
	}
	handler := newRegistryTestHTTP(fake)
	routes := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/registry/packages", ""},
		{http.MethodGet, "/registry/packages/acme/billing", ""},
		{http.MethodGet, "/registry/packages/acme/billing/1.0.0", ""},
		{http.MethodGet, "/registry/packages/acme/billing/1.0.0/archive", ""},
		{http.MethodPost, "/registry/packages", `{"manifest":{},"archive":""}`},
		{http.MethodPost, "/registry/packages/acme/billing/1.0.0/yank", `{}`},
		{http.MethodPost, "/registry/packages/acme/billing/1.0.0/unyank", ""},
	}
	for _, route := range routes {
		t.Run(route.method+" "+route.path+"/no-actor", func(t *testing.T) {
			called = false
			rec := serveRegistryHTTP(handler, registryHTTPRequest(route.method, route.path, "", route.body, "application/json"))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if called {
				t.Fatal("unauthenticated request reached service")
			}
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
				t.Fatalf("error JSON missing: %s", rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "registry operation") {
				t.Fatal("unexpected internal error envelope")
			}
		})
		t.Run(route.method+" "+route.path+"/invalid-actor", func(t *testing.T) {
			called = false
			rec := serveRegistryHTTP(handler, registryHTTPRequest(route.method, route.path, "not-a-uuid", route.body, "application/json"))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if called {
				t.Fatal("invalid actor reached service")
			}
		})
		// 确保鉴权失败没有意外命中已知请求体超限等分支。
		if called {
			t.Fatal("auth failure reached service")
		}
	}
}

func TestRegistryPublishHandler(t *testing.T) {
	archive := []byte("opaque package archive; never executed by registry")
	manifest := []byte("{\n  \"namespace\": \"acme\",  \"name\": \"billing\" }\n")
	artifact := &domain.Artifact{
		Namespace: "acme", Name: "billing", Version: "1.2.3", Kind: "application",
		SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Size:   int64(len(archive)), ManifestDigest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		SignatureKeyID: "release-1", Status: domain.StatusActive, PublishedBy: registryTestActor,
		Manifest: manifest, Archive: archive,
	}
	var gotActor string
	var gotReq appregistry.PublishRequest
	created := true
	fake := &fakeRegistryService{publishFn: func(_ context.Context, actor string, req appregistry.PublishRequest) (*domain.Artifact, bool, error) {
		gotActor, gotReq = actor, req
		result := *artifact
		if !created {
			result.Archive = nil // replay 元数据响应不含 archive
		}
		return &result, created, nil
	}}
	handler := newRegistryTestHTTP(fake)
	body := `{"manifest":` + string(manifest) + `,"archive":"` + base64.StdEncoding.EncodeToString(archive) + `"}`

	rec := serveRegistryHTTP(handler, registryHTTPRequest(http.MethodPost, "/registry/packages", registryTestActor, body, "application/json; charset=utf-8"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status=%d body=%s", rec.Code, rec.Body.String())
	}
	// JSON 解码会去掉 RawMessage 末尾的分隔空白，但保留清单内部字节。
	if gotActor != registryTestActor || !bytes.Equal(gotReq.Manifest, bytes.TrimSpace(manifest)) || !bytes.Equal(gotReq.Archive, archive) {
		t.Fatalf("publish decoded/forwarded wrong data: actor=%q manifest=%q archive=%q", gotActor, gotReq.Manifest, gotReq.Archive)
	}
	if rec.Header().Get("ETag") != `"`+artifact.ManifestDigest+`"` {
		t.Fatalf("publish ETag=%q", rec.Header().Get("ETag"))
	}
	var response map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response["sha256"] != artifact.SHA256 || response["signatureKeyId"] != "release-1" || response["status"] != "active" {
		t.Fatalf("metadata response wrong: %v", response)
	}
	for _, leaked := range []string{"manifest", "archive"} {
		if _, ok := response[leaked]; ok {
			t.Fatalf("publish metadata response leaked %q", leaked)
		}
	}

	created = false
	rec = serveRegistryHTTP(handler, registryHTTPRequest(http.MethodPost, "/registry/packages", registryTestActor, body, "application/json"))
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent publish status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), base64.StdEncoding.EncodeToString(archive)) {
		t.Fatal("idempotent response contains archive")
	}
}

func TestRegistryPublishHandlerRejectsBadRequests(t *testing.T) {
	called := false
	fake := &fakeRegistryService{publishFn: func(context.Context, string, appregistry.PublishRequest) (*domain.Artifact, bool, error) {
		called = true
		return nil, false, nil
	}}
	handler := newRegistryTestHTTP(fake)
	cases := []struct {
		name        string
		body        string
		contentType string
		want        int
	}{
		{"missing content type", `{}`, "", http.StatusBadRequest},
		{"wrong content type", `{}`, "text/plain", http.StatusBadRequest},
		{"malformed JSON", `{"manifest":`, "application/json", http.StatusBadRequest},
		{"missing manifest", `{"archive":"eA=="}`, "application/json", http.StatusBadRequest},
		{"null manifest", `{"manifest":null,"archive":"eA=="}`, "application/json", http.StatusBadRequest},
		{"invalid base64", `{"manifest":{"namespace":"acme"},"archive":"%%%"}`, "application/json", http.StatusBadRequest},
		{"noncanonical base64", `{"manifest":{"namespace":"acme"},"archive":"eB=="}`, "application/json", http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			rec := serveRegistryHTTP(handler, registryHTTPRequest(http.MethodPost, "/registry/packages", registryTestActor, tc.body, tc.contentType))
			if rec.Code != tc.want {
				t.Fatalf("status=%d want %d body=%s", rec.Code, tc.want, rec.Body.String())
			}
			if called {
				t.Fatal("malformed publish reached service")
			}
		})
	}

	// MaxBytesReader 在读取超过硬上限时返回 *http.MaxBytesError；此处不分配真的 22MB 正文，
	// 用不断产生空格的 reader 达到与线上流式请求一致的路径。
	tooBig := registryHTTPRequest(http.MethodPost, "/registry/packages", registryTestActor, "", "application/json")
	tooBig.Body = io.NopCloser(&repeatingReader{byte: ' ', remaining: registryPushBodyBytes + 1})
	rec := serveRegistryHTTP(handler, tooBig)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized publish status=%d body=%s", rec.Code, rec.Body.String())
	}
	if called {
		t.Fatal("oversized publish reached service")
	}
}

type repeatingReader struct {
	byte      byte
	remaining int64
}

func (r *repeatingReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.remaining {
		n = r.remaining
	}
	for i := int64(0); i < n; i++ {
		p[i] = r.byte
	}
	r.remaining -= n
	return int(n), nil
}

func TestRegistryYankAndUnyankHandler(t *testing.T) {
	now := "2026-12-20T07:00:00Z"
	yanked := &domain.Artifact{
		Namespace: "acme", Name: "billing", Version: "1.2.3", Status: domain.StatusYanked,
		SHA256: strings.Repeat("a", 64), ManifestDigest: strings.Repeat("b", 64),
		PublishedBy: registryTestActor, YankReason: "CVE-2026-0001",
	}
	_ = now
	var gotActor, gotReason, gotNamespace, gotName, gotVersion string
	unyankCalled := false
	fake := &fakeRegistryService{
		yankFn: func(_ context.Context, actor, namespace, name, version, reason string) (*domain.Artifact, error) {
			gotActor, gotNamespace, gotName, gotVersion, gotReason = actor, namespace, name, version, reason
			return yanked, nil
		},
		unyankFn: func(_ context.Context, actor, namespace, name, version string) (*domain.Artifact, error) {
			gotActor, gotNamespace, gotName, gotVersion = actor, namespace, name, version
			unyankCalled = true
			return &domain.Artifact{Namespace: namespace, Name: name, Version: version, Status: domain.StatusActive}, nil
		},
	}
	handler := newRegistryTestHTTP(fake)

	rec := serveRegistryHTTP(handler, registryHTTPRequest(http.MethodPost,
		"/registry/packages/acme/billing/1.2.3/yank", registryTestActor, `{"reason":"CVE-2026-0001"}`, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("yank status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotActor != registryTestActor || gotNamespace != "acme" || gotName != "billing" || gotVersion != "1.2.3" || gotReason != "CVE-2026-0001" {
		t.Fatalf("yank arguments wrong: %q %q %q %q %q", gotActor, gotNamespace, gotName, gotVersion, gotReason)
	}
	var response domain.Artifact
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Status != domain.StatusYanked || response.YankReason != "CVE-2026-0001" {
		t.Fatalf("yank response=%#v", response)
	}

	rec = serveRegistryHTTP(handler, registryHTTPRequest(http.MethodPost,
		"/registry/packages/acme/billing/1.2.3/unyank", registryTestActor, "", ""))
	if rec.Code != http.StatusOK || !unyankCalled || gotVersion != "1.2.3" {
		t.Fatalf("unyank status=%d called=%v args=%q/%q/%q/%q body=%s", rec.Code, unyankCalled, gotActor, gotNamespace, gotName, gotVersion, rec.Body.String())
	}

	rec = serveRegistryHTTP(handler, registryHTTPRequest(http.MethodPost,
		"/registry/packages/acme/billing/1.2.3/yank", registryTestActor, `{bad`, "application/json"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed yank JSON status=%d body=%s", rec.Code, rec.Body.String())
	}
	tooBig := registryHTTPRequest(http.MethodPost, "/registry/packages/acme/billing/1.2.3/yank", registryTestActor, "", "application/json")
	tooBig.Body = io.NopCloser(&repeatingReader{byte: ' ', remaining: registryYankBodyBytes + 1})
	rec = serveRegistryHTTP(handler, tooBig)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized yank status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRegistryListHandlers(t *testing.T) {
	includeYanked := true
	var gotActor string
	var gotPackagesFilter, gotVersionsFilter domain.ListFilter
	var gotVersionsNamespace, gotVersionsName string
	fake := &fakeRegistryService{
		listPackagesFn: func(_ context.Context, actor string, filter domain.ListFilter) (*domain.PackageList, error) {
			gotActor, gotPackagesFilter = actor, filter
			return &domain.PackageList{
				Packages: []domain.PackageSummary{{Namespace: "acme", Name: "billing", LatestVersion: "1.2.3", Versions: 1}},
				Total:    1, Limit: filter.Limit, Offset: filter.Offset,
			}, nil
		},
		listVersionsFn: func(_ context.Context, actor, namespace, name string, filter domain.ListFilter) (*domain.VersionList, error) {
			gotActor, gotVersionsNamespace, gotVersionsName, gotVersionsFilter = actor, namespace, name, filter
			return &domain.VersionList{
				Namespace: namespace, Name: name,
				Versions: []domain.Artifact{{
					Namespace: namespace, Name: name, Version: "1.2.3", Status: domain.StatusYanked,
					SHA256: strings.Repeat("a", 64), ManifestDigest: strings.Repeat("b", 64),
					Manifest: []byte("must-not-be-serialized"), Archive: []byte("must-not-be-serialized"),
				}},
				Total: 1, Limit: filter.Limit, Offset: filter.Offset,
			}, nil
		},
	}
	handler := newRegistryTestHTTP(fake)
	rec := serveRegistryHTTP(handler, registryHTTPRequest(http.MethodGet,
		"/registry/packages?namespace=acme&name=bill&includeYanked=true&limit=7&offset=3", registryTestActor, "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("list packages status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotActor != registryTestActor || gotPackagesFilter != (domain.ListFilter{NamespacePrefix: "acme", NamePrefix: "bill", IncludeYanked: includeYanked, Limit: 7, Offset: 3}) {
		t.Fatalf("package filter/actor wrong: %q %#v", gotActor, gotPackagesFilter)
	}
	if !strings.Contains(rec.Body.String(), `"latestVersion":"1.2.3"`) || strings.Contains(rec.Body.String(), "manifest") || strings.Contains(rec.Body.String(), "archive") {
		t.Fatalf("list packages body wrong: %s", rec.Body.String())
	}

	rec = serveRegistryHTTP(handler, registryHTTPRequest(http.MethodGet,
		"/registry/packages/acme/billing?namespace=ignored&name=ignored&includeYanked=true&limit=2&offset=1", registryTestActor, "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("list versions status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotActor != registryTestActor || gotVersionsNamespace != "acme" || gotVersionsName != "billing" ||
		gotVersionsFilter != (domain.ListFilter{IncludeYanked: true, Limit: 2, Offset: 1}) {
		t.Fatalf("version filter/args wrong: %q %q/%q %#v", gotActor, gotVersionsNamespace, gotVersionsName, gotVersionsFilter)
	}
	if !strings.Contains(rec.Body.String(), `"status":"yanked"`) || strings.Contains(rec.Body.String(), "must-not-be-serialized") ||
		strings.Contains(rec.Body.String(), `"manifest"`) || strings.Contains(rec.Body.String(), `"archive"`) {
		t.Fatalf("list versions leaked bytes or omitted metadata: %s", rec.Body.String())
	}

	for _, rawQuery := range []string{"includeYanked=maybe", "limit=0", "limit=-1", "limit=abc", "offset=-1", "offset=abc"} {
		path := "/registry/packages"
		if strings.HasPrefix(rawQuery, "limit") || strings.HasPrefix(rawQuery, "offset") {
			path = "/registry/packages/acme/billing"
		}
		rec := serveRegistryHTTP(handler, registryHTTPRequest(http.MethodGet, path+"?"+rawQuery, registryTestActor, "", ""))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("query %q status=%d body=%s", rawQuery, rec.Code, rec.Body.String())
		}
	}
}

func TestRegistryPullManifestAndArchiveHandlers(t *testing.T) {
	manifest := []byte("{\n \"namespace\":\"acme\", \"name\":\"billing\", \"version\":\"1.2.3\"\n}\n")
	archive := []byte{0x00, 0x01, 0xff, 0xfe, 'P', 'K'}
	manifestDigest := strings.Repeat("b", 64)
	archiveSHA := strings.Repeat("a", 64)
	var gotNamespace, gotName, gotVersion, gotActor string
	fake := &fakeRegistryService{
		manifestFn: func(_ context.Context, actor, namespace, name, version string) (*domain.Artifact, error) {
			gotActor, gotNamespace, gotName, gotVersion = actor, namespace, name, version
			return &domain.Artifact{Namespace: namespace, Name: name, Version: version, SHA256: archiveSHA,
				ManifestDigest: manifestDigest, Manifest: manifest}, nil
		},
		archiveFn: func(_ context.Context, actor, namespace, name, version string) (*domain.Artifact, error) {
			gotActor, gotNamespace, gotName, gotVersion = actor, namespace, name, version
			return &domain.Artifact{Namespace: namespace, Name: name, Version: version, SHA256: archiveSHA,
				ManifestDigest: manifestDigest, Archive: archive}, nil
		},
	}
	handler := newRegistryTestHTTP(fake)

	manifestPath := "/registry/packages/acme/billing/1.2.3"
	rec := serveRegistryHTTP(handler, registryHTTPRequest(http.MethodGet, manifestPath, registryTestActor, "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("manifest status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotActor != registryTestActor || gotNamespace != "acme" || gotName != "billing" || gotVersion != "1.2.3" {
		t.Fatalf("manifest args wrong: %q %q/%q/%q", gotActor, gotNamespace, gotName, gotVersion)
	}
	if !bytes.Equal(rec.Body.Bytes(), manifest) {
		t.Fatal("manifest HTTP response must be installable raw bytes, not re-encoded JSON")
	}
	if rec.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
		rec.Header().Get("ETag") != `"`+manifestDigest+`"` ||
		rec.Header().Get("X-Registry-Artifact-SHA256") != archiveSHA ||
		rec.Header().Get("Cache-Control") != "private, no-cache" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("Content-Length") != fmt.Sprint(len(manifest)) {
		t.Fatalf("manifest headers wrong: %v", rec.Header())
	}
	if strings.Contains(rec.Body.String(), string(archive)) && len(archive) > 3 {
		t.Fatal("manifest response contains archive")
	}
	for _, inm := range []string{`"` + manifestDigest + `"`, `"other", W/"` + manifestDigest + `"`, `*`} {
		req := registryHTTPRequest(http.MethodGet, manifestPath, registryTestActor, "", "")
		req.Header.Set("If-None-Match", inm)
		rec := serveRegistryHTTP(handler, req)
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Fatalf("manifest If-None-Match=%q status=%d bodylen=%d", inm, rec.Code, rec.Body.Len())
		}
	}
	req := registryHTTPRequest(http.MethodGet, manifestPath, registryTestActor, "", "")
	req.Header.Set("If-None-Match", `"not-the-digest"`)
	if rec := serveRegistryHTTP(handler, req); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), manifest) {
		t.Fatalf("manifest mismatching If-None-Match status=%d", rec.Code)
	}
	head := registryHTTPRequest(http.MethodHead, manifestPath, registryTestActor, "", "")
	if rec := serveRegistryHTTP(handler, head); rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != fmt.Sprint(len(manifest)) {
		t.Fatalf("HEAD manifest status=%d bodylen=%d cl=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}

	archivePath := "/registry/packages/acme/billing/1.2.3/archive"
	rec = serveRegistryHTTP(handler, registryHTTPRequest(http.MethodGet, archivePath, registryTestActor, "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("archive status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), archive) {
		t.Fatal("archive response bytes changed")
	}
	if rec.Header().Get("Content-Type") != "application/octet-stream" ||
		rec.Header().Get("ETag") != `"`+archiveSHA+`"` ||
		rec.Header().Get("X-Registry-Manifest-Digest") != manifestDigest ||
		rec.Header().Get("Cache-Control") != "private, no-cache" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("Content-Length") != fmt.Sprint(len(archive)) ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "billing-1.2.3.archive") {
		t.Fatalf("archive headers wrong: %v", rec.Header())
	}
	req = registryHTTPRequest(http.MethodGet, archivePath, registryTestActor, "", "")
	req.Header.Set("If-None-Match", `W/"`+archiveSHA+`"`)
	rec = serveRegistryHTTP(handler, req)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("archive 304 status=%d bodylen=%d", rec.Code, rec.Body.Len())
	}
	head = registryHTTPRequest(http.MethodHead, archivePath, registryTestActor, "", "")
	rec = serveRegistryHTTP(handler, head)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != fmt.Sprint(len(archive)) {
		t.Fatalf("HEAD archive status=%d bodylen=%d cl=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}
}

func TestRegistryErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		want int
		code string
	}{
		{domain.ErrUnauthenticated, http.StatusUnauthorized, "unauthenticated"},
		{domain.ErrForbidden, http.StatusForbidden, "forbidden"},
		{domain.ErrUntrustedKey, http.StatusForbidden, "untrusted_key"},
		{domain.ErrKeyRevoked, http.StatusForbidden, "key_revoked"},
		{domain.ErrInvalidSignature, http.StatusBadRequest, "invalid_signature"},
		{domain.ErrSignatureRequired, http.StatusBadRequest, "signature_required"},
		{domain.ErrInvalidInput, http.StatusBadRequest, "invalid_input"},
		{domain.ErrNotFound, http.StatusNotFound, "not_found"},
		{domain.ErrYanked, http.StatusGone, "artifact_yanked"},
		{domain.ErrConflict, http.StatusConflict, "conflict"},
		{domain.ErrKeyConflict, http.StatusConflict, "conflict"},
		{domain.ErrTooLarge, http.StatusRequestEntityTooLarge, "payload_too_large"},
		{domain.ErrIntegrity, http.StatusInternalServerError, "internal_error"},
		{errors.New("postgres connection failure with secret DSN"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			// 用 manifest 拉取路径验证映射；包装错误也必须能 errors.Is。
			fake := &fakeRegistryService{manifestFn: func(context.Context, string, string, string, string) (*domain.Artifact, error) {
				return nil, fmt.Errorf("outer context: %w", tc.err)
			}}
			rec := serveRegistryHTTP(newRegistryTestHTTP(fake),
				registryHTTPRequest(http.MethodGet, "/registry/packages/acme/billing/1.2.3", registryTestActor, "", ""))
			if rec.Code != tc.want {
				t.Fatalf("status=%d want %d body=%s", rec.Code, tc.want, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "outer context") || strings.Contains(rec.Body.String(), "secret DSN") {
				t.Fatalf("internal error detail leaked: %s", rec.Body.String())
			}
			var response struct {
				Message string `json:"message"`
				Code    string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Code != tc.code || response.Message == "" {
				t.Fatalf("error envelope=%#v body=%s", response, rec.Body.String())
			}
		})
	}
}

func TestRegistryArchiveServiceErrorsMapping(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{domain.ErrNotFound, http.StatusNotFound},
		{domain.ErrYanked, http.StatusGone},
		{domain.ErrForbidden, http.StatusForbidden},
		{domain.ErrIntegrity, http.StatusInternalServerError},
	} {
		fake := &fakeRegistryService{archiveFn: func(context.Context, string, string, string, string) (*domain.Artifact, error) {
			return nil, tc.err
		}}
		rec := serveRegistryHTTP(newRegistryTestHTTP(fake),
			registryHTTPRequest(http.MethodGet, "/registry/packages/acme/billing/9.9.9/archive", registryTestActor, "", ""))
		if rec.Code != tc.want || rec.Body.Len() == 0 {
			t.Fatalf("archive err %v: status=%d body=%q", tc.err, rec.Code, rec.Body.String())
		}
	}
}
