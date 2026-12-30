package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	"github.com/huzibaile/metaweave/internal/platform/auth"
)

const t001Actor = "22222222-2222-2222-2222-222222222222"
const t001Other = "33333333-3333-3333-3333-333333333333"

type t001PermMock struct {
	*mockPermissionService
	allow map[string]bool
	calls []string
}

func newT001PermMock() *t001PermMock {
	return &t001PermMock{mockPermissionService: &mockPermissionService{}, allow: map[string]bool{}}
}

func (m *t001PermMock) Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error) {
	m.calls = append(m.calls, principalID+"|"+resourceID+"|"+action)
	if m.allow[resourceID+"|"+action] {
		return testAllowDecision, nil
	}
	return domainperm.Decision{Allowed: false, Effect: domainperm.EffectDeny}, nil
}

type t001FailingAudit struct{ calls int }

func (a *t001FailingAudit) Write(ctx context.Context, r domainaudit.Record) error {
	a.calls++
	return errors.New("audit backend unavailable")
}

func t001DecodeErrorCode(t *testing.T, body []byte) (string, string) {
	t.Helper()
	var payload struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("错误响应不是合法 JSON: %s (%v)", body, err)
	}
	return payload.Code, payload.Message
}

func t001Do(h http.Handler, method, path, actor, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if actor != "" {
		req.Header.Set("X-Actor-ID", actor)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestT001PermissionWriteEndpointsGuard(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		wantOK int
	}{
		{"创建主体", http.MethodPost, "/principals", `{"kind":"user","name":"普通成员"}`, http.StatusCreated},
		{"创建角色", http.MethodPost, "/roles", `{"name":"reader"}`, http.StatusCreated},
		{"分配角色", http.MethodPost, "/role-assignments", `{"principalId":"` + t001Other + `","roleId":"role-1"}`, http.StatusNoContent},
		{"新增授权", http.MethodPost, "/grants", `{"roleId":"role-1","resourceId":"res-1","action":"read","effect":"allow"}`, http.StatusCreated},
		{"创建组织", http.MethodPost, "/org-units", `{"name":"总部","parentId":""}`, http.StatusCreated},
		{"分配组织归属", http.MethodPost, "/principals/" + t001Other + "/org-units", `{"orgUnitId":"org-1","primary":true}`, http.StatusCreated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			perm := newT001PermMock()
			h := NewHandler(Services{Permission: perm})

			rr := t001Do(h, tc.method, tc.path, "", tc.body)
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("未认证应返回 401，实际 %d: %s", rr.Code, rr.Body.String())
			}
			if code, _ := t001DecodeErrorCode(t, rr.Body.Bytes()); code != "unauthorized" {
				t.Fatalf("未认证 code 应为 unauthorized，实际 %s", code)
			}

			rr = t001Do(h, tc.method, tc.path, t001Actor, tc.body)
			if rr.Code != http.StatusForbidden {
				t.Fatalf("普通用户应返回 403，实际 %d: %s", rr.Code, rr.Body.String())
			}
			if code, msg := t001DecodeErrorCode(t, rr.Body.Bytes()); code != "forbidden" || strings.TrimSpace(msg) == "" {
				t.Fatalf("越权响应应为 code=forbidden 且 message 非空，实际 code=%q message=%q", code, msg)
			}
			if len(perm.calls) == 0 || perm.calls[len(perm.calls)-1] != t001Actor+"|platform|permission.manage" {
				t.Fatalf("应按主体在 platform 上判定 permission.manage，实际调用 %v", perm.calls)
			}

			perm.allow["platform|permission.manage"] = true
			rr = t001Do(h, tc.method, tc.path, t001Actor, tc.body)
			if rr.Code != tc.wantOK {
				t.Fatalf("具备 permission.manage 许可后应返回 %d，实际 %d: %s", tc.wantOK, rr.Code, rr.Body.String())
			}
		})
	}
}

func TestT001PermissionWriteBestEffortAuditOnDeny(t *testing.T) {
	audit := &t001FailingAudit{}
	perm := newT001PermMock()
	h := NewHandler(Services{Permission: perm, OpsAudit: audit})
	rr := t001Do(h, http.MethodPost, "/roles", t001Actor, `{"name":"self_promote"}`)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("审计写入失败时仍应返回 403，实际 %d: %s", rr.Code, rr.Body.String())
	}
	if code, _ := t001DecodeErrorCode(t, rr.Body.Bytes()); code != "forbidden" {
		t.Fatalf("审计失败不得改写 forbidden code，实际 %s", code)
	}
	if audit.calls != 1 {
		t.Fatalf("拒绝时应尝试写入一次审计，实际 %d 次", audit.calls)
	}
}

func TestT001PermissionReadEndpointsRequireAuthenticatedActor(t *testing.T) {
	h := NewHandler(Services{Permission: newT001PermMock()})
	for _, path := range []string{"/roles/reader", "/decisions?principalId=p1&resourceId=r1&action=read", "/org-units", "/principals/" + t001Other + "/org-units"} {
		if rr := t001Do(h, http.MethodGet, path, "", ""); rr.Code != http.StatusUnauthorized {
			t.Fatalf("匿名读取 %s 应返回 401，实际 %d", path, rr.Code)
		}
		if rr := t001Do(h, http.MethodGet, path, t001Actor, ""); rr.Code != http.StatusOK {
			t.Fatalf("已认证主体读取 %s 应返回 200，实际 %d: %s", path, rr.Code, rr.Body.String())
		}
	}
}

func TestT001PackageAndMetadataWriteEndpointsGuard(t *testing.T) {
	cases := []struct {
		path   string
		body   string
		wantOK int
	}{
		{"/packages/install", `{"apiVersion":"github.com/huzibaile/metaweave/v1alpha1","kind":"PackageManifest","namespace":"crm"}`, http.StatusOK},
		{"/packages/crm/deactivate", `{}`, http.StatusOK},
		{"/packages/crm/reactivate", `{}`, http.StatusOK},
		{"/packages/crm/rollback", `{"revisionId":"rev-1"}`, http.StatusOK},
		{"/packages/pkg-1/publish", `{"version":"1.0.0"}`, http.StatusOK},
		{"/packages", `{"namespace":"crm","name":"CRM","kind":"application"}`, http.StatusCreated},
		{"/resources", `{"packageId":"pkg-1","logicalId":"item","name":"item","kind":"entity"}`, http.StatusCreated},
		{"/fields", `{"resourceId":"res-1","logicalId":"title","name":"title","type":"string"}`, http.StatusCreated},
	}
	for _, tc := range cases {
		perm := newT001PermMock()
		// 仅授予 permission.manage，不得串权通过 package.manage。
		perm.allow["platform|permission.manage"] = true
		meta := &mockMetadataService{installRecord: &domainmeta.InstallRecord{ID: "rec-1"}}
		h := NewHandler(Services{Metadata: meta, Permission: perm})

		rr := t001Do(h, http.MethodPost, tc.path, "", tc.body)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("未认证调用 %s 应返回 401，实际 %d", tc.path, rr.Code)
		}
		rr = t001Do(h, http.MethodPost, tc.path, t001Actor, tc.body)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("仅有 permission.manage 的主体调用 %s 应返回 403（禁止落入 500），实际 %d: %s", tc.path, rr.Code, rr.Body.String())
		}
		if code, _ := t001DecodeErrorCode(t, rr.Body.Bytes()); code != "forbidden" {
			t.Fatalf("%s 越权 code 应为 forbidden，实际 %s", tc.path, code)
		}

		perm.allow["platform|package.manage"] = true
		rr = t001Do(h, http.MethodPost, tc.path, t001Actor, tc.body)
		if rr.Code != tc.wantOK {
			t.Fatalf("具备 package.manage 许可后调用 %s 应返回 %d，实际 %d: %s", tc.path, tc.wantOK, rr.Code, rr.Body.String())
		}
		if len(perm.calls) == 0 || perm.calls[len(perm.calls)-1] != t001Actor+"|platform|package.manage" {
			t.Fatalf("应按 platform/package.manage 判定，实际 %v", perm.calls)
		}
	}
}

func TestT001PlatformGuardUsesTokenPrincipalAndRejectsForgedHeader(t *testing.T) {
	secret := []byte(strings.Repeat("s", 32))
	authenticator, err := auth.NewJWTAuthenticator(auth.JWTConfig{Secret: secret, Issuer: "metaweave"})
	if err != nil {
		t.Fatalf("创建 JWT 认证器失败: %v", err)
	}
	perm := newT001PermMock()
	perm.allow["platform|permission.manage"] = true
	h := NewHandler(Services{Permission: perm}, WithAuthenticator(authenticator))

	rr := t001Do(h, http.MethodPost, "/roles", t001Other, `{"name":"forged"}`)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("JWT 模式下伪造 X-Actor-ID 且无 token 应返回 401，实际 %d", rr.Code)
	}

	token, err := auth.NewToken(secret, "metaweave", t001Actor, auth.KindUser, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("签发 JWT 失败: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/roles", strings.NewReader(`{"name":"ok"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Actor-ID", t001Other)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("持有效 token 且已授权主体应返回 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if len(perm.calls) == 0 || !strings.HasPrefix(perm.calls[0], t001Actor+"|") {
		t.Fatalf("授权判定必须使用 token 主体而非 X-Actor-ID，实际 %v", perm.calls)
	}

	// 零角色主体持有效 token 访问 /me 应返回 200，访问业务管理接口才判 403。
	perm.allow["platform|permission.manage"] = false
	meReq := httptest.NewRequest(http.MethodGet, "/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+token)
	meReq.Header.Set("X-Actor-ID", t001Other)
	meRec := httptest.NewRecorder()
	h.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("持有效 token 的零权限主体访问 /me 应返回 200，实际 %d", meRec.Code)
	}
}

func TestT001AppLayerForbiddenErrorMapping(t *testing.T) {
	pairs := []struct {
		fn  func(http.ResponseWriter, error)
		err error
	}{
		{mapPermissionError, fmt.Errorf("wrap: %w", permsvc.ErrForbidden)},
		{mapMetadataError, fmt.Errorf("wrap: %w", appsvc.ErrForbidden)},
	}
	for _, pair := range pairs {
		mapFn, err := pair.fn, pair.err
		rr := httptest.NewRecorder()
		mapFn(rr, err)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("应用层越权错误应映射为 403，实际 %d", rr.Code)
		}
		if code, _ := t001DecodeErrorCode(t, rr.Body.Bytes()); code != "forbidden" {
			t.Fatalf("应用层越权错误 code 应为 forbidden，实际 %s", code)
		}
	}
}
