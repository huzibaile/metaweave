package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	domaindms "github.com/huzibaile/metaweave/internal/domain/dms"
	"github.com/huzibaile/metaweave/internal/platform/auth"
)

const (
	previewHTTPActor      = "11111111-1111-4111-8111-111111111111"
	previewHTTPOtherActor = "22222222-2222-4222-8222-222222222222"
)

type previewHTTPContextKey struct{}

type previewHTTPCall struct {
	ctx         context.Context
	documentID  string
	principalID string
}

type previewStubService struct {
	mu        sync.Mutex
	previews  []previewHTTPCall
	opens     []previewHTTPCall
	previewFn func(ctx context.Context, docID, principalID string) (*appdms.PreviewInfo, error)
	openFn    func(ctx context.Context, docID, principalID string) (io.ReadCloser, *appdms.PreviewInfo, error)
}

func (s *previewStubService) Preview(ctx context.Context, docID, principalID string) (*appdms.PreviewInfo, error) {
	s.mu.Lock()
	s.previews = append(s.previews, previewHTTPCall{ctx: ctx, documentID: docID, principalID: principalID})
	fn := s.previewFn
	s.mu.Unlock()
	if fn == nil {
		return nil, errors.New("unexpected Preview call")
	}
	return fn(ctx, docID, principalID)
}

func (s *previewStubService) OpenPreview(ctx context.Context, docID, principalID string) (io.ReadCloser, *appdms.PreviewInfo, error) {
	s.mu.Lock()
	s.opens = append(s.opens, previewHTTPCall{ctx: ctx, documentID: docID, principalID: principalID})
	fn := s.openFn
	s.mu.Unlock()
	if fn == nil {
		return nil, nil, errors.New("unexpected OpenPreview call")
	}
	return fn(ctx, docID, principalID)
}

func (s *previewStubService) calls() ([]previewHTTPCall, []previewHTTPCall) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]previewHTTPCall(nil), s.previews...), append([]previewHTTPCall(nil), s.opens...)
}

func (s *previewStubService) totalCalls() int {
	previews, opens := s.calls()
	return len(previews) + len(opens)
}

type previewTrackingReadCloser struct {
	reader *bytes.Reader
	closed bool
}

func (r *previewTrackingReadCloser) Read(p []byte) (int, error) { return r.reader.Read(p) }

func (r *previewTrackingReadCloser) Close() error {
	r.closed = true
	return nil
}

func newPreviewHTTPTestHandler(t *testing.T, svc DMSPreviewService) (http.Handler, *Handler) {
	t.Helper()
	authenticator, err := auth.NewJWTAuthenticator(auth.JWTConfig{
		Secret: []byte(handlerTestSecret),
		Issuer: "metaweave-test",
	})
	if err != nil {
		t.Fatalf("new preview test authenticator: %v", err)
	}
	h := &Handler{router: http.NewServeMux()}
	h.registerDMSPreviewRoutes(svc)
	WithAuthenticator(authenticator)(h)
	if h.authenticator == nil {
		t.Fatal("WithAuthenticator did not install the authenticator")
	}
	return h.authenticated(h.router), h
}

func previewHTTPToken(t *testing.T, actor string, ttl time.Duration) string {
	t.Helper()
	token, err := auth.NewToken([]byte(handlerTestSecret), "metaweave-test", actor, auth.KindUser, time.Now().Add(ttl))
	if err != nil {
		t.Fatalf("new preview test token: %v", err)
	}
	return token
}

func previewHTTPRequest(method, target, token string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func decodePreviewHTTPError(t *testing.T, rec *httptest.ResponseRecorder) errorResponse {
	t.Helper()
	if rec.Code == http.StatusOK {
		t.Fatalf("expected an error response, got 200: %s", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("unexpected error content type %q", ct)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("error response missing nosniff, got %q", got)
	}
	var payload errorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error response %q: %v", rec.Body.String(), err)
	}
	return payload
}

func TestDMSPreviewMetaEndpointAuthorizationAndJSON(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	info := &appdms.PreviewInfo{
		DocumentID: "doc-preview-1", VersionNo: 3, SHA256: sha,
		Status: appdms.PreviewStatusReady, Format: appdms.PreviewFormatPDF,
		Filename: "方案.pdf", Size: 123, Cached: true,
	}
	svc := &previewStubService{
		previewFn: func(ctx context.Context, docID, principalID string) (*appdms.PreviewInfo, error) {
			if marker, _ := ctx.Value(previewHTTPContextKey{}).(string); marker != "request-context" {
				t.Errorf("handler did not pass request context to Preview: %v", ctx.Value(previewHTTPContextKey{}))
			}
			if docID != "doc-preview-1" {
				t.Errorf("Preview docID = %q, want doc-preview-1", docID)
			}
			if principalID != previewHTTPActor {
				t.Errorf("Preview principalID = %q, want authenticated token subject", principalID)
			}
			return info, nil
		},
	}
	handler, _ := newPreviewHTTPTestHandler(t, svc)
	token := previewHTTPToken(t, previewHTTPActor, time.Hour)
	req := previewHTTPRequest(http.MethodGet, "/dms/documents/doc-preview-1/preview/meta", token)
	req.Header.Set("X-Actor-ID", previewHTTPOtherActor)
	req = req.WithContext(context.WithValue(req.Context(), previewHTTPContextKey{}, "request-context"))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("meta status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("meta content type = %q", ct)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("meta nosniff header = %q", got)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode meta JSON: %v; body=%q", err, rec.Body.String())
	}
	for _, field := range []string{"documentId", "versionNo", "sha256", "status", "format", "filename", "size", "cached"} {
		if _, ok := body[field]; !ok {
			t.Errorf("meta response missing field %q: %s", field, rec.Body.String())
		}
	}
	if _, ok := body["reason"]; ok {
		t.Errorf("ready meta should omit empty reason: %s", rec.Body.String())
	}
	var got appdms.PreviewInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode typed preview metadata: %v", err)
	}
	if !reflect.DeepEqual(got, *info) {
		t.Fatalf("meta mismatch:\n got=%+v\nwant=%+v", got, *info)
	}
	previews, opens := svc.calls()
	if len(previews) != 1 || len(opens) != 0 {
		t.Fatalf("unexpected stub calls: previews=%d opens=%d", len(previews), len(opens))
	}
}

func TestDMSPreviewMetaUnsupportedIsSuccessfulJSON(t *testing.T) {
	info := &appdms.PreviewInfo{
		DocumentID: "doc-text", VersionNo: 1, SHA256: strings.Repeat("0", 64),
		Status: appdms.PreviewStatusUnsupported, Format: appdms.PreviewFormatPDF,
		Reason: "该格式不支持在线预览",
	}
	svc := &previewStubService{previewFn: func(context.Context, string, string) (*appdms.PreviewInfo, error) {
		return info, appdms.ErrPreviewUnsupported
	}}
	handler, _ := newPreviewHTTPTestHandler(t, svc)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, previewHTTPRequest(http.MethodGet, "/dms/documents/doc-text/preview/meta", previewHTTPToken(t, previewHTTPActor, time.Hour)))

	if rec.Code != http.StatusOK {
		t.Fatalf("unsupported meta status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got appdms.PreviewInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode unsupported meta: %v", err)
	}
	if got.Status != appdms.PreviewStatusUnsupported || got.Reason == "" || got.Size != 0 || got.Cached {
		t.Fatalf("unexpected unsupported meta: %+v", got)
	}
	if previews, opens := svc.calls(); len(previews) != 1 || len(opens) != 0 {
		t.Fatalf("unexpected stub calls: previews=%d opens=%d", len(previews), len(opens))
	}
}

func TestDMSPreviewPDFStreamHeadersAndEscaping(t *testing.T) {
	pdf := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	sha := strings.Repeat("cd", 32)
	filename := "方案 \"Q4\"\r\nX-Injected: yes.pdf"
	info := &appdms.PreviewInfo{
		DocumentID: "doc-pdf-1", VersionNo: 2, SHA256: sha,
		Status: appdms.PreviewStatusReady, Format: appdms.PreviewFormatPDF,
		Filename: filename, Size: int64(len(pdf)), Cached: true,
	}
	reader := &previewTrackingReadCloser{reader: bytes.NewReader(pdf)}
	svc := &previewStubService{
		openFn: func(ctx context.Context, docID, principalID string) (io.ReadCloser, *appdms.PreviewInfo, error) {
			if marker, _ := ctx.Value(previewHTTPContextKey{}).(string); marker != "pdf-context" {
				t.Errorf("handler did not pass request context to OpenPreview: %v", ctx.Value(previewHTTPContextKey{}))
			}
			if docID != "doc-pdf-1" {
				t.Errorf("OpenPreview docID = %q, want doc-pdf-1", docID)
			}
			if principalID != previewHTTPActor {
				t.Errorf("OpenPreview principalID = %q, want authenticated token subject", principalID)
			}
			return reader, info, nil
		},
	}
	handler, _ := newPreviewHTTPTestHandler(t, svc)
	req := previewHTTPRequest(http.MethodGet, "/dms/documents/doc-pdf-1/preview", previewHTTPToken(t, previewHTTPActor, time.Hour))
	req.Header.Set("X-Actor-ID", previewHTTPOtherActor)
	req = req.WithContext(context.WithValue(req.Context(), previewHTTPContextKey{}, "pdf-context"))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("pdf status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), pdf) {
		t.Fatalf("pdf body mismatch: got %q want %q", rec.Body.Bytes(), pdf)
	}
	wantHeaders := map[string]string{
		"Content-Type":            "application/pdf",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Cache-Control":           "private, no-store",
		"Content-Length":          strconv.Itoa(len(pdf)),
		"X-Preview-Source-SHA256": sha,
	}
	for name, want := range wantHeaders {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("header %s = %q, want %q", name, got, want)
		}
	}
	disposition := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(disposition, "inline; filename*=UTF-8''") {
		t.Fatalf("unexpected Content-Disposition %q", disposition)
	}
	if !strings.Contains(disposition, "%E6%96%B9%E6%A1%88") || !strings.Contains(disposition, "%22Q4%22") {
		t.Fatalf("filename should be RFC 5987/percent encoded, got %q", disposition)
	}
	if strings.ContainsAny(disposition, "\r\n\"") {
		t.Fatalf("Content-Disposition contains unsafe raw characters: %q", disposition)
	}
	if rec.Header().Get("X-Injected") != "" {
		t.Fatalf("header injection via filename succeeded: %v", rec.Header())
	}
	if !reader.closed {
		t.Fatal("preview stream was not closed after response")
	}
	previews, opens := svc.calls()
	if len(previews) != 0 || len(opens) != 1 {
		t.Fatalf("unexpected stub calls: previews=%d opens=%d", len(previews), len(opens))
	}
}

func TestDMSPreviewPDFNilInfoUsesSafeDefaults(t *testing.T) {
	pdf := []byte("%PDF-1.4\n%%EOF\n")
	reader := &previewTrackingReadCloser{reader: bytes.NewReader(pdf)}
	svc := &previewStubService{openFn: func(context.Context, string, string) (io.ReadCloser, *appdms.PreviewInfo, error) {
		return reader, nil, nil
	}}
	handler, _ := newPreviewHTTPTestHandler(t, svc)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, previewHTTPRequest(http.MethodGet, "/dms/documents/doc-nil-info/preview", previewHTTPToken(t, previewHTTPActor, time.Hour)))

	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pdf) {
		t.Fatalf("nil-info pdf response status=%d body=%q", rec.Code, rec.Body.Bytes())
	}
	if got := rec.Header().Get("Content-Disposition"); got != "inline; filename*=UTF-8''preview.pdf" {
		t.Fatalf("default Content-Disposition = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/pdf" {
		t.Fatalf("default content type = %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != "" {
		t.Fatalf("nil info should not set Content-Length, got %q", got)
	}
	if got := rec.Header().Get("X-Preview-Source-SHA256"); got != "" {
		t.Fatalf("nil info should not set source sha, got %q", got)
	}
	if !reader.closed {
		t.Fatal("nil-info preview stream was not closed")
	}
}

func TestDMSPreviewEndpointsRequireBearerAuthentication(t *testing.T) {
	targets := []string{
		"/dms/documents/doc-auth/preview/meta",
		"/dms/documents/doc-auth/preview",
	}
	expired := previewHTTPToken(t, previewHTTPActor, -time.Minute)
	valid := previewHTTPToken(t, previewHTTPActor, time.Hour)
	credentials := []struct {
		name          string
		authorization string
	}{
		{"missing bearer", ""},
		{"malformed bearer", "Bearer not-a-jwt"},
		{"expired bearer", "Bearer " + expired},
		{"wrong scheme", "Basic " + valid},
	}
	for _, target := range targets {
		for _, tc := range credentials {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				svc := &previewStubService{}
				handler, _ := newPreviewHTTPTestHandler(t, svc)
				req := httptest.NewRequest(http.MethodGet, target, nil)
				if tc.authorization != "" {
					req.Header.Set("Authorization", tc.authorization)
				}
				// 启用认证后，仅凭合法的 X-Actor-ID 不能取得访问权。
				req.Header.Set("X-Actor-ID", previewHTTPActor)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("status = %d, want 401: %s", rec.Code, rec.Body.String())
				}
				payload := decodePreviewHTTPError(t, rec)
				if payload.Code != "unauthorized" {
					t.Fatalf("error code = %q, want unauthorized", payload.Code)
				}
				if svc.totalCalls() != 0 {
					t.Fatalf("unauthenticated request reached preview service: %d calls", svc.totalCalls())
				}
				if rec.Body.Len() == 0 {
					t.Fatal("401 response body is empty")
				}
			})
		}
	}
}

func TestDMSPreviewHandlerUsesTokenSubjectOverActorHeader(t *testing.T) {
	info := &appdms.PreviewInfo{DocumentID: "doc-subject", VersionNo: 1, Status: appdms.PreviewStatusReady, Format: appdms.PreviewFormatPDF}
	svc := &previewStubService{previewFn: func(_ context.Context, _, principalID string) (*appdms.PreviewInfo, error) {
		if principalID != previewHTTPActor {
			t.Errorf("principalID = %q, want token subject %q", principalID, previewHTTPActor)
		}
		return info, nil
	}}
	handler, _ := newPreviewHTTPTestHandler(t, svc)
	req := previewHTTPRequest(http.MethodGet, "/dms/documents/doc-subject/preview/meta", previewHTTPToken(t, previewHTTPActor, time.Hour))
	req.Header.Set("X-Actor-ID", "not-even-a-uuid")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("meta status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestDMSPreviewHandlerRequiresActorWhenRouterServedDirectly(t *testing.T) {
	svc := &previewStubService{previewFn: func(_ context.Context, docID, principalID string) (*appdms.PreviewInfo, error) {
		if docID != "doc-direct" || principalID != previewHTTPOtherActor {
			t.Errorf("unexpected direct Preview call: docID=%q principalID=%q", docID, principalID)
		}
		return &appdms.PreviewInfo{DocumentID: docID, VersionNo: 1, Status: appdms.PreviewStatusReady, Format: appdms.PreviewFormatPDF}, nil
	}}
	h := &Handler{router: http.NewServeMux()}
	h.registerDMSPreviewRoutes(svc)

	for _, actor := range []string{"", "not-a-uuid", "123"} {
		req := httptest.NewRequest(http.MethodGet, "/dms/documents/doc-direct/preview/meta", nil)
		if actor != "" {
			req.Header.Set("X-Actor-ID", actor)
		}
		rec := httptest.NewRecorder()
		h.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("actor %q: status = %d, want 400: %s", actor, rec.Code, rec.Body.String())
		}
		payload := decodePreviewHTTPError(t, rec)
		if payload.Code != "invalid_actor" {
			t.Fatalf("actor %q: error code = %q, want invalid_actor", actor, payload.Code)
		}
	}
	if svc.totalCalls() != 0 {
		t.Fatalf("invalid actor reached preview service: %d calls", svc.totalCalls())
	}

	req := httptest.NewRequest(http.MethodGet, "/dms/documents/doc-direct/preview/meta", nil)
	req.Header.Set("X-Actor-ID", previewHTTPOtherActor)
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("direct router with valid actor status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestDMSPreviewErrorMappingAndStreamCleanup(t *testing.T) {
	mapping := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"not found", errors.Join(domaindms.ErrNotFound, errors.New("sensitive-preview-detail")), http.StatusNotFound, "not_found"},
		{"forbidden", errors.Join(domaindms.ErrForbidden, errors.New("sensitive-preview-detail")), http.StatusForbidden, "forbidden"},
		{"invalid input", errors.Join(domaindms.ErrInvalidInput, errors.New("sensitive-preview-detail")), http.StatusBadRequest, "invalid_input"},
		{"unsupported format", appdms.ErrPreviewUnsupported, http.StatusUnsupportedMediaType, "preview_unsupported"},
		{"too large", appdms.ErrPreviewTooLarge, http.StatusRequestEntityTooLarge, "preview_too_large"},
		{"converter unavailable", errors.Join(appdms.ErrPreviewUnavailable, errors.New("sensitive-preview-detail")), http.StatusServiceUnavailable, "preview_unavailable"},
		{"deadline exceeded", context.DeadlineExceeded, http.StatusServiceUnavailable, "preview_unavailable"},
		{"context cancelled", context.Canceled, http.StatusServiceUnavailable, "preview_unavailable"},
		{"unexpected error", errors.New("sensitive-preview-detail"), http.StatusInternalServerError, "preview_failed"},
	}
	targets := []struct {
		name string
		path string
	}{
		{"pdf", "/dms/documents/doc-error/preview"},
		{"meta", "/dms/documents/doc-error/preview/meta"},
	}
	for _, target := range targets {
		for _, tc := range mapping {
			t.Run(target.name+"/"+tc.name, func(t *testing.T) {
				var reader *previewTrackingReadCloser
				svc := &previewStubService{}
				if target.name == "meta" {
					svc.previewFn = func(context.Context, string, string) (*appdms.PreviewInfo, error) {
						return nil, tc.err
					}
				} else {
					reader = &previewTrackingReadCloser{reader: bytes.NewReader([]byte("%PDF-must-not-stream"))}
					svc.openFn = func(context.Context, string, string) (io.ReadCloser, *appdms.PreviewInfo, error) {
						return reader, &appdms.PreviewInfo{Status: appdms.PreviewStatusFailed}, tc.err
					}
				}
				handler, _ := newPreviewHTTPTestHandler(t, svc)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, previewHTTPRequest(http.MethodGet, target.path, previewHTTPToken(t, previewHTTPActor, time.Hour)))
				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body.String())
				}
				payload := decodePreviewHTTPError(t, rec)
				if payload.Code != tc.wantCode {
					t.Fatalf("error code = %q, want %q", payload.Code, tc.wantCode)
				}
				if payload.Message == "" {
					t.Fatal("error message is empty")
				}
				if strings.Contains(rec.Body.String(), "sensitive-preview-detail") {
					t.Fatalf("internal error detail leaked in response: %s", rec.Body.String())
				}
				if rec.Header().Get("Content-Type") == "application/pdf" {
					t.Fatalf("error response must not use PDF content type: %v", rec.Header())
				}
				if target.name == "pdf" {
					if !reader.closed {
						t.Fatal("preview reader was not closed on error")
					}
					if strings.Contains(rec.Body.String(), "%PDF-must-not-stream") {
						t.Fatalf("failed preview streamed to client: %q", rec.Body.String())
					}
				}
			})
		}
	}
}

func TestDMSPreviewHandlerRejectsNilInfoAndNilReader(t *testing.T) {
	t.Run("meta nil info nil error", func(t *testing.T) {
		svc := &previewStubService{previewFn: func(context.Context, string, string) (*appdms.PreviewInfo, error) {
			return nil, nil
		}}
		handler, _ := newPreviewHTTPTestHandler(t, svc)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, previewHTTPRequest(http.MethodGet, "/dms/documents/doc-nil/preview/meta", previewHTTPToken(t, previewHTTPActor, time.Hour)))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
		}
		if payload := decodePreviewHTTPError(t, rec); payload.Code != "preview_failed" {
			t.Fatalf("error code = %q, want preview_failed", payload.Code)
		}
	})
	t.Run("meta unsupported nil info", func(t *testing.T) {
		svc := &previewStubService{previewFn: func(context.Context, string, string) (*appdms.PreviewInfo, error) {
			return nil, appdms.ErrPreviewUnsupported
		}}
		handler, _ := newPreviewHTTPTestHandler(t, svc)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, previewHTTPRequest(http.MethodGet, "/dms/documents/doc-nil/preview/meta", previewHTTPToken(t, previewHTTPActor, time.Hour)))
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("status = %d, want 415: %s", rec.Code, rec.Body.String())
		}
		if payload := decodePreviewHTTPError(t, rec); payload.Code != "preview_unsupported" {
			t.Fatalf("error code = %q, want preview_unsupported", payload.Code)
		}
	})
	t.Run("pdf nil reader nil error", func(t *testing.T) {
		svc := &previewStubService{openFn: func(context.Context, string, string) (io.ReadCloser, *appdms.PreviewInfo, error) {
			return nil, &appdms.PreviewInfo{Status: appdms.PreviewStatusReady, Format: appdms.PreviewFormatPDF}, nil
		}}
		handler, _ := newPreviewHTTPTestHandler(t, svc)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, previewHTTPRequest(http.MethodGet, "/dms/documents/doc-nil/preview", previewHTTPToken(t, previewHTTPActor, time.Hour)))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
		}
		if payload := decodePreviewHTTPError(t, rec); payload.Code != "preview_failed" {
			t.Fatalf("error code = %q, want preview_failed", payload.Code)
		}
	})
}

func TestDMSPreviewRoutesAreReadOnlyGetOnly(t *testing.T) {
	targets := []string{
		"/dms/documents/doc-ro/preview/meta",
		"/dms/documents/doc-ro/preview",
		"/dms/documents/doc-ro",
		"/dms/documents/doc-ro/edit",
		"/dms/documents/doc-ro/preview/extra",
	}
	methods := []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	for _, target := range targets {
		for _, method := range methods {
			svc := &previewStubService{}
			handler, _ := newPreviewHTTPTestHandler(t, svc)
			req := previewHTTPRequest(method, target, previewHTTPToken(t, previewHTTPActor, time.Hour))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if svc.totalCalls() != 0 {
				t.Fatalf("%s %s reached preview service", method, target)
			}
			isPreview := strings.HasSuffix(target, "/preview") || strings.HasSuffix(target, "/preview/meta")
			want := http.StatusNotFound
			if isPreview {
				want = http.StatusMethodNotAllowed
			}
			if rec.Code != want {
				t.Fatalf("%s %s status = %d, want %d: %s", method, target, rec.Code, want, rec.Body.String())
			}
		}
	}
}

func TestDMSPreviewRouteRegistrationNilIsSafe(t *testing.T) {
	var nilHandler *Handler
	nilHandler.registerDMSPreviewRoutes(nil)
	(&Handler{}).registerDMSPreviewRoutes(nil)
	h := &Handler{router: http.NewServeMux()}
	h.registerDMSPreviewRoutes(nil)
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dms/documents/doc/preview", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unexpected route when service is nil: status=%d", rec.Code)
	}
}
