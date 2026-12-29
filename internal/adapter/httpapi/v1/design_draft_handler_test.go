package v1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appdesign "github.com/huzibaile/metaweave/internal/app/design"
	domaindesign "github.com/huzibaile/metaweave/internal/domain/design"
	"github.com/huzibaile/metaweave/internal/platform/auth"
)

type fakeDesignDraftService struct {
	err        error
	drafts     []domaindesign.Draft
	draft      domaindesign.Draft
	calls      []string
	lastActor  string
	lastID     string
	lastKind   domaindesign.Kind
	lastCreate appdesign.CreateInput
	lastSave   appdesign.SaveInput
	lastImport appdesign.ImportInput
	exportEnv  appdesign.ExportEnvelope
}

func (f *fakeDesignDraftService) record(call, actor string) error {
	f.calls = append(f.calls, call)
	f.lastActor = actor
	return f.err
}

func (f *fakeDesignDraftService) List(_ context.Context, actor string, kind domaindesign.Kind) ([]domaindesign.Draft, error) {
	f.lastKind = kind
	if err := f.record("list", actor); err != nil {
		return nil, err
	}
	return f.drafts, nil
}

func (f *fakeDesignDraftService) Get(_ context.Context, actor, id string) (domaindesign.Draft, error) {
	f.lastID = id
	if err := f.record("get", actor); err != nil {
		return domaindesign.Draft{}, err
	}
	return f.draft, nil
}

func (f *fakeDesignDraftService) Create(_ context.Context, actor string, input appdesign.CreateInput) (domaindesign.Draft, error) {
	f.lastCreate = input
	if err := f.record("create", actor); err != nil {
		return domaindesign.Draft{}, err
	}
	return f.draft, nil
}

func (f *fakeDesignDraftService) Save(_ context.Context, actor, id string, input appdesign.SaveInput) (domaindesign.Draft, error) {
	f.lastID = id
	f.lastSave = input
	if err := f.record("save", actor); err != nil {
		return domaindesign.Draft{}, err
	}
	return f.draft, nil
}

func (f *fakeDesignDraftService) Delete(_ context.Context, actor, id string) error {
	f.lastID = id
	return f.record("delete", actor)
}

func (f *fakeDesignDraftService) TouchPresence(_ context.Context, actor, id string) (domaindesign.Draft, error) {
	f.lastID = id
	if err := f.record("presence", actor); err != nil {
		return domaindesign.Draft{}, err
	}
	return f.draft, nil
}

func (f *fakeDesignDraftService) ReleasePresence(_ context.Context, actor, id string) error {
	f.lastID = id
	return f.record("release", actor)
}

func (f *fakeDesignDraftService) Export(_ context.Context, actor, id string) (appdesign.ExportEnvelope, error) {
	f.lastID = id
	if err := f.record("export", actor); err != nil {
		return appdesign.ExportEnvelope{}, err
	}
	return f.exportEnv, nil
}

func (f *fakeDesignDraftService) Import(_ context.Context, actor string, input appdesign.ImportInput) (domaindesign.Draft, error) {
	f.lastImport = input
	if err := f.record("import", actor); err != nil {
		return domaindesign.Draft{}, err
	}
	return f.draft, nil
}

const (
	designActorA = "11111111-1111-4111-8111-111111111111"
	designActorB = "22222222-2222-4222-8222-222222222222"
)

func designRequest(method, path, body string) *http.Request {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestDesignDraftRoutesAbsentWithoutService(t *testing.T) {
	handler := NewHandler(Services{})
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, designRequest(method, "/design/drafts", ""))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s /design/drafts without service: want 404, got %d", method, rec.Code)
		}
	}
}

func TestDesignDraftHandlersPassActorAndPayload(t *testing.T) {
	svc := &fakeDesignDraftService{
		draft: domaindesign.Draft{
			ID: "d1", Kind: domaindesign.KindMetadata, Name: "示例", Revision: 2,
			Definition: map[string]any{"namespace": "demo"},
		},
		drafts: []domaindesign.Draft{{ID: "d1", Kind: domaindesign.KindMetadata, Name: "示例", Revision: 2}},
	}
	handler := NewHandler(Services{DesignDrafts: svc})

	// 开发模式回退 X-Actor-ID；请求体映射到 CreateInput。
	rec := httptest.NewRecorder()
	req := designRequest(http.MethodPost, "/design/drafts", `{"kind":"metadata","name":"示例","definition":{"namespace":"demo","resources":[]}}`)
	req.Header.Set("X-Actor-ID", designActorA)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: want 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if svc.lastActor != designActorA || svc.lastCreate.Kind != domaindesign.KindMetadata || svc.lastCreate.Name != "示例" {
		t.Fatalf("create input not mapped: actor=%q input=%+v", svc.lastActor, svc.lastCreate)
	}
	if _, ok := svc.lastCreate.Definition["resources"]; !ok {
		t.Fatalf("definition not decoded as JSON object: %+v", svc.lastCreate.Definition)
	}
	var created domaindesign.Draft
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID != "d1" || created.Revision != 2 {
		t.Fatalf("create response: %+v %v", created, err)
	}

	// 列表：kind 过滤透传，响应包在 drafts 下（空列表也必须是 [] 而非 null）。
	svc.lastKind = "unset"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, designRequest(http.MethodGet, "/design/drafts?kind=workflow", ""))
	if rec.Code != http.StatusOK || svc.lastKind != domaindesign.KindWorkflow {
		t.Fatalf("list: code=%d kind=%q body=%s", rec.Code, svc.lastKind, rec.Body.String())
	}
	var listBody struct {
		Drafts []domaindesign.Draft `json:"drafts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listBody); err != nil || len(listBody.Drafts) != 1 || listBody.Drafts[0].ID != "d1" {
		t.Fatalf("list response: %+v %v", listBody, err)
	}

	// 单条读取。
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, designRequest(http.MethodGet, "/design/drafts/d1", ""))
	if rec.Code != http.StatusOK || svc.lastID != "d1" {
		t.Fatalf("get: code=%d id=%q body=%s", rec.Code, svc.lastID, rec.Body.String())
	}

	// 保存：baseRevision 透传。
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, designRequest(http.MethodPut, "/design/drafts/d1", `{"name":"新名","definition":{"a":1},"baseRevision":2}`))
	if rec.Code != http.StatusOK || svc.lastID != "d1" || svc.lastSave.BaseRevision != 2 || svc.lastSave.Name != "新名" {
		t.Fatalf("save: code=%d id=%q input=%+v body=%s", rec.Code, svc.lastID, svc.lastSave, rec.Body.String())
	}
	if svc.lastSave.Definition["a"] != float64(1) {
		t.Fatalf("save definition: %+v", svc.lastSave.Definition)
	}

	// 在线心跳（加入编辑）返回带在线协作者的草稿。
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, designRequest(http.MethodPost, "/design/drafts/d1/presence", ""))
	if rec.Code != http.StatusOK || svc.lastID != "d1" {
		t.Fatalf("touch presence: code=%d body=%s", rec.Code, rec.Body.String())
	}
	// 离开（移除在线状态）204 无响应体。
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, designRequest(http.MethodDelete, "/design/drafts/d1/presence", ""))
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("release presence: code=%d body=%q", rec.Code, rec.Body.String())
	}
	// 删除 204。
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, designRequest(http.MethodDelete, "/design/drafts/d1", ""))
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete: code=%d body=%q", rec.Code, rec.Body.String())
	}
	wantCalls := []string{"create", "list", "get", "save", "presence", "release", "delete"}
	if strings.Join(svc.calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("calls = %v, want %v", svc.calls, wantCalls)
	}
}

func TestDesignDraftHandlersUseAuthenticatedPrincipal(t *testing.T) {
	svc := &fakeDesignDraftService{draft: domaindesign.Draft{ID: "d1", Revision: 1}}
	authenticator, err := auth.NewJWTAuthenticator(auth.JWTConfig{Secret: []byte(handlerTestSecret), Issuer: "metaweave-test"})
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(Services{DesignDrafts: svc}, WithAuthenticator(authenticator))
	token, err := auth.NewToken([]byte(handlerTestSecret), "metaweave-test", designActorA, auth.KindUser, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	// 无令牌 401。
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, designRequest(http.MethodGet, "/design/drafts", ""))
	if rec.Code != http.StatusUnauthorized || len(svc.calls) != 0 {
		t.Fatalf("unauthenticated list: code=%d calls=%v", rec.Code, svc.calls)
	}

	// 带令牌读：即使伪造 X-Actor-ID，主体仍取自令牌。
	req := designRequest(http.MethodGet, "/design/drafts", "")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Actor-ID", designActorB)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || svc.lastActor != designActorA {
		t.Fatalf("authenticated list: code=%d actor=%q body=%s", rec.Code, svc.lastActor, rec.Body.String())
	}
}

func TestDesignDraftHandlerErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"invalid", errors.Join(domaindesign.ErrInvalid, errors.New("bad")), http.StatusBadRequest, "invalid_input"},
		{"forbidden", errors.Join(domaindesign.ErrForbidden, errors.New("denied")), http.StatusForbidden, "forbidden"},
		{"not found", domaindesign.ErrNotFound, http.StatusNotFound, "design_draft_not_found"},
		{"revision conflict", domaindesign.ErrRevisionConflict, http.StatusConflict, "revision_conflict"},
		{"internal", errors.New("database down"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeDesignDraftService{err: tc.err}
			handler := NewHandler(Services{DesignDrafts: svc})
			requests := []*http.Request{
				designRequest(http.MethodGet, "/design/drafts/d1", ""),
				designRequest(http.MethodPost, "/design/drafts", `{"kind":"metadata","name":"x","definition":{}}`),
				designRequest(http.MethodPut, "/design/drafts/d1", `{"name":"x","definition":{},"baseRevision":1}`),
				designRequest(http.MethodDelete, "/design/drafts/d1", ""),
				designRequest(http.MethodPost, "/design/drafts/d1/presence", ""),
				designRequest(http.MethodDelete, "/design/drafts/d1/presence", ""),
				designRequest(http.MethodGet, "/design/drafts", ""),
			}
			for _, req := range requests {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != tc.status {
					t.Fatalf("%s %s: want status %d, got %d: %s", req.Method, req.URL.Path, tc.status, rec.Code, rec.Body.String())
				}
				var body errorResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("%s %s: decode error body: %v", req.Method, req.URL.Path, err)
				}
				if body.Code != tc.code {
					t.Fatalf("%s %s: want code %q, got %q", req.Method, req.URL.Path, tc.code, body.Code)
				}
				if body.Message == "" {
					t.Fatalf("%s %s: empty error message", req.Method, req.URL.Path)
				}
			}
		})
	}
}

func TestDesignDraftHandlerRejectsMalformedInput(t *testing.T) {
	svc := &fakeDesignDraftService{}
	handler := NewHandler(Services{DesignDrafts: svc})

	// 非 JSON Content-Type。
	req := httptest.NewRequest(http.MethodPost, "/design/drafts", strings.NewReader(`{"kind":"metadata","name":"x","definition":{}}`))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || len(svc.calls) != 0 {
		t.Fatalf("bad content type: code=%d calls=%v", rec.Code, svc.calls)
	}

	// 非法 JSON。
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, designRequest(http.MethodPut, "/design/drafts/d1", `{"name":`))
	if rec.Code != http.StatusBadRequest || len(svc.calls) != 0 {
		t.Fatalf("malformed save: code=%d calls=%v", rec.Code, svc.calls)
	}

	// definition 不是对象：json 解码应失败并返回 400。
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, designRequest(http.MethodPost, "/design/drafts", `{"kind":"metadata","name":"x","definition":[1,2]}`))
	if rec.Code != http.StatusBadRequest || len(svc.calls) != 0 {
		t.Fatalf("non-object definition: code=%d calls=%v", rec.Code, svc.calls)
	}
}

func TestDesignDraftHandlersExportAndImport(t *testing.T) {
	svc := &fakeDesignDraftService{
		draft: domaindesign.Draft{ID: "d2", Kind: domaindesign.KindWorkflow, Name: "导入流程", Revision: 1},
		exportEnv: appdesign.ExportEnvelope{
			Format: appdesign.ExportFormat, Kind: domaindesign.KindMetadata, Name: "导出源",
			Definition: map[string]any{"namespace": "demo"},
		},
	}
	handler := NewHandler(Services{DesignDrafts: svc})

	exportReq := designRequest(http.MethodGet, "/design/drafts/d1/export", "")
	exportReq.Header.Set("X-Actor-ID", designActorA)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, exportReq)
	if rec.Code != http.StatusOK || svc.lastID != "d1" || svc.lastActor != designActorA {
		t.Fatalf("export: code=%d id=%q actor=%q body=%s", rec.Code, svc.lastID, svc.lastActor, rec.Body.String())
	}
	var env appdesign.ExportEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Format != appdesign.ExportFormat || env.Definition["namespace"] != "demo" {
		t.Fatalf("export envelope: %+v err=%v", env, err)
	}

	importReq := designRequest(http.MethodPost, "/design/drafts/import", `{"format":"metaweave.design-draft.v1","kind":"workflow","name":"导入流程","definition":{"states":[]}}`)
	importReq.Header.Set("X-Actor-ID", designActorB)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, importReq)
	if rec.Code != http.StatusCreated || svc.lastImport.Format != appdesign.ExportFormat || svc.lastImport.Kind != domaindesign.KindWorkflow || svc.lastImport.Name != "导入流程" || svc.lastActor != designActorB {
		t.Fatalf("import: code=%d input=%+v actor=%q body=%s", rec.Code, svc.lastImport, svc.lastActor, rec.Body.String())
	}
	if _, ok := svc.lastImport.Definition["states"]; !ok {
		t.Fatalf("import definition not decoded: %+v", svc.lastImport.Definition)
	}

	malformed := designRequest(http.MethodPost, "/design/drafts/import", `{"format":`)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, malformed)
	if rec.Code != http.StatusBadRequest || len(svc.calls) != 2 {
		t.Fatalf("malformed import: code=%d calls=%v", rec.Code, svc.calls)
	}
}
