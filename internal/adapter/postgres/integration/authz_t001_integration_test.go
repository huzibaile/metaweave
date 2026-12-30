//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/huzibaile/metaweave/internal/adapter/httpapi/v1"
	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresdms "github.com/huzibaile/metaweave/internal/adapter/postgres/dms"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	postgresperm "github.com/huzibaile/metaweave/internal/adapter/postgres/permission"
	postgresworkflow "github.com/huzibaile/metaweave/internal/adapter/postgres/workflow"
	"github.com/huzibaile/metaweave/internal/adapter/seeding"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	"github.com/huzibaile/metaweave/internal/platform/auth"
	"github.com/huzibaile/metaweave/internal/platform/blob"
)

type t001DMSAuthz struct{ perms *permsvc.Service }

func (a t001DMSAuthz) Authorize(ctx context.Context, principalID, action string) error {
	d, err := a.perms.Decide(ctx, principalID, "dms", action)
	if err != nil {
		return err
	}
	if !d.Allowed {
		return errors.New("dms permission denied")
	}
	return nil
}

type t001Env struct {
	handler    http.Handler
	pool       *pgxpool.Pool
	perm       *permsvc.Service
	meta       *appsvc.Service
	docs       *docsvc.Service
	dms        *appdms.Service
	secret     []byte
	admin      string
	ordinary   string
	resID      string
	resLogical string
}

func newT001Env(t *testing.T) *t001Env {
	t.Helper()
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	ctx := context.Background()

	auditSvc := auditsvc.NewService(postgresaudit.NewRepository(pool))
	permRepo := postgresperm.NewRepository(pool)
	permSvc := permsvc.NewService(permRepo, permsvc.WithAudit(auditSvc))
	metaRepo := postgresmeta.NewRepository(pool)
	schemaApplier := docsvc.NewSchemaApplier(pool, postgresdoc.NewSchemaRepository(pool))
	seedSink := seeding.New(permRepo, postgresworkflow.NewRepository(pool))
	metaSvc := appsvc.NewService(metaRepo, auditSvc, schemaApplier, appsvc.WithSeedSink(seedSink))
	docSchemaRepo := postgresdoc.NewSchemaRepository(pool)
	docSvc := docsvc.NewService(docSchemaRepo, postgresdoc.NewRecordRepository(pool), auditSvc)
	docSvc.SetAccessResolver(permSvc)
	docSvc.SetFieldAuthorizer(permSvc)

	blobStore, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("创建 DMS blob 存储失败: %v", err)
	}
	// 不调用 SetEnforcePermissions，验证默认即为强制权限。
	dmsSvc := appdms.NewService(postgresdms.NewRepository(pool), blobStore)
	dmsSvc.SetAuthorizer(t001DMSAuthz{perms: permSvc})

	secret := []byte(strings.Repeat("t001-secret-", 4))[:32]
	authenticator, err := auth.NewJWTAuthenticator(auth.JWTConfig{Secret: secret, Issuer: "metaweave"})
	if err != nil {
		t.Fatalf("创建 JWT 认证器失败: %v", err)
	}
	rawHandler := v1.NewHandler(v1.Services{
		Metadata:   metaSvc,
		Permission: permSvc,
		Documents:  v1.DocumentServices{Schema: docSchemaRepo, Service: docSvc},
		DMS:        dmsSvc,
		OpsAudit:   auditSvc,
	}, v1.WithAuthenticator(authenticator))
	h := http.StripPrefix("/api/v1", rawHandler)

	// 业务资源：secbiz.ticket，带 title 字段并发布。
	pkg, err := metaSvc.RegisterPackage(ctx, domainmeta.Package{Namespace: "secbiz", Name: "Security Biz", Kind: domainmeta.PackageKindApplication, Version: "1.0.0"}, "setup")
	if err != nil {
		t.Fatalf("注册测试包失败: %v", err)
	}
	res, err := metaSvc.RegisterResource(ctx, domainmeta.Resource{
		PackageID: pkg.ID, LogicalID: "ticket", Name: "ticket", Kind: domainmeta.ResourceKindEntity, Label: "Ticket", PluralLabel: "Tickets",
	}, "setup")
	if err != nil {
		t.Fatalf("注册测试资源失败: %v", err)
	}
	if _, err := metaSvc.RegisterField(ctx, domainmeta.Field{ResourceID: res.ID, LogicalID: "title", Name: "title", Label: "Title", FieldType: domainmeta.FieldTypeString}, "setup"); err != nil {
		t.Fatalf("注册测试字段失败: %v", err)
	}
	if _, err := metaSvc.PublishPackage(ctx, pkg.ID, "1.0.0", "setup"); err != nil {
		t.Fatalf("发布测试包失败: %v", err)
	}

	adminP := t001NewPrincipal(t, ctx, permSvc, "perm-admin")
	adminRole, err := permSvc.GetRoleByName(ctx, permsvc.PlatformAdminRoleName)
	if err != nil || adminRole == nil {
		t.Fatalf("迁移未创建 platform_admin 角色: %v", err)
	}
	if err := permSvc.AssignRole(ctx, adminP, adminRole.ID, "test"); err != nil {
		t.Fatalf("分配 platform_admin 失败: %v", err)
	}
	ordinaryP := t001NewPrincipal(t, ctx, permSvc, "ordinary-user")

	return &t001Env{
		handler: h, pool: pool, perm: permSvc, meta: metaSvc, docs: docSvc, dms: dmsSvc,
		secret: secret, admin: adminP, ordinary: ordinaryP, resID: res.ID, resLogical: "ticket",
	}
}

func t001NewPrincipal(t *testing.T, ctx context.Context, svc *permsvc.Service, name string) string {
	t.Helper()
	p, err := svc.CreatePrincipal(ctx, domainperm.Principal{Kind: domainperm.PrincipalKindUser, Name: name, Active: true})
	if err != nil || p == nil {
		t.Fatalf("创建主体 %s 失败: %v", name, err)
	}
	return p.ID
}

func (e *t001Env) token(t *testing.T, principalID string) string {
	t.Helper()
	tok, err := auth.NewToken(e.secret, "metaweave", principalID, auth.KindUser, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("签发 token 失败: %v", err)
	}
	return tok
}

func (e *t001Env) do(t *testing.T, method, path, token string, body []byte, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	e.handler.ServeHTTP(rr, req)
	return rr
}

func t001AssertCode(t *testing.T, rr *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	if rr.Code != wantStatus {
		t.Fatalf("期望 HTTP %d，实际 %d: %s", wantStatus, rr.Code, rr.Body.String())
	}
	if wantCode != "" {
		var body struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应不是 JSON: %s", rr.Body.String())
		}
		if body.Code != wantCode || strings.TrimSpace(body.Message) == "" {
			t.Fatalf("错误体不符: code=%q message=%q，期望 code=%q 且 message 非空", body.Code, body.Message, wantCode)
		}
	}
}

func (e *t001Env) grant(t *testing.T, roleID, resource, action, effect string, scope domainperm.DataScope) {
	t.Helper()
	if _, err := e.perm.CreateGrant(context.Background(), domainperm.Grant{
		RoleID: roleID, ResourceID: resource, Action: action, Effect: domainperm.Effect(effect), DataScope: scope,
	}, "test"); err != nil {
		t.Fatalf("创建授权 %s/%s/%s 失败: %v", resource, action, effect, err)
	}
}

func TestT001AC01AC02PermissionEndpointsWithRealDB(t *testing.T) {
	env := newT001Env(t)
	ctx := context.Background()
	ordinaryToken := env.token(t, env.ordinary)
	adminToken := env.token(t, env.admin)

	counts := func() []int {
		out := make([]int, 0, 4)
		for _, q := range []string{
			`SELECT COUNT(*) FROM mw_principal`,
			`SELECT COUNT(*) FROM mw_role`,
			`SELECT COUNT(*) FROM mw_grant`,
			`SELECT COUNT(*) FROM mw_role_assignment`,
		} {
			var n int
			if err := env.pool.QueryRow(ctx, q).Scan(&n); err != nil {
				t.Fatalf("计数失败: %v", err)
			}
			out = append(out, n)
		}
		return out
	}

	before := counts()
	permCalls := []struct {
		path string
		body string
	}{
		{"/api/v1/principals", `{"kind":"user","name":"越权自建主体"}`},
		{"/api/v1/roles", `{"name":"越权角色"}`},
		{"/api/v1/role-assignments", `{"principalId":"` + env.ordinary + `","roleId":"nonexistent"}`},
		{"/api/v1/grants", `{"roleId":"r","resourceId":"platform","action":"permission.manage","effect":"allow"}`},
		{"/api/v1/org-units", `{"name":"越权组织"}`},
		{"/api/v1/principals/" + env.ordinary + "/org-units", `{"orgUnitId":"org-x","primary":true}`},
	}
	for _, c := range permCalls {
		t001AssertCode(t, env.do(t, http.MethodPost, c.path, ordinaryToken, []byte(c.body), "application/json"), http.StatusForbidden, "forbidden")
		t001AssertCode(t, env.do(t, http.MethodPost, c.path, "", []byte(c.body), "application/json"), http.StatusUnauthorized, "unauthorized")
		// 越权请求即便 body 非法也必须在参数解析前拒绝。
		t001AssertCode(t, env.do(t, http.MethodPost, c.path, ordinaryToken, []byte("{bad"), "application/json"), http.StatusForbidden, "forbidden")
	}
	var denyAudits int
	if err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM mw_audit WHERE action='permission.access_denied'`).Scan(&denyAudits); err != nil || denyAudits == 0 {
		t.Fatalf("越权拒绝应在数据库写入 permission.access_denied 审计，实际 count=%d err=%v", denyAudits, err)
	}
	after := counts()
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("越权调用后第 %d 项表记录数发生变化: before=%v after=%v", i, before, after)
		}
	}

	// 显式 deny 优先于 allow。
	denyRole, err := env.perm.CreateRole(ctx, domainperm.Role{Name: "mixed_deny_role"})
	if err != nil {
		t.Fatalf("创建角色失败: %v", err)
	}
	denyUser := t001NewPrincipal(t, ctx, env.perm, "deny-user")
	if err := env.perm.AssignRole(ctx, denyUser, denyRole.ID, "test"); err != nil {
		t.Fatalf("分配角色失败: %v", err)
	}
	env.grant(t, denyRole.ID, "platform", "permission.manage", "allow", domainperm.DataScopeAll)
	env.grant(t, denyRole.ID, "platform", "*", "deny", domainperm.DataScopeAll)
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/roles", env.token(t, denyUser), []byte(`{"name":"should_fail"}`), "application/json"), http.StatusForbidden, "forbidden")

	// 权限管理员按契约成功码完成全部写操作。
	rrP := env.do(t, http.MethodPost, "/api/v1/principals", adminToken, []byte(`{"kind":"user","name":"管理员创建用户"}`), "application/json")
	t001AssertCode(t, rrP, http.StatusCreated, "")
	var createdP struct{ ID string }
	_ = json.Unmarshal(rrP.Body.Bytes(), &createdP)

	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/roles", adminToken, []byte(`{"name":"biz_reader"}`), "application/json"), http.StatusCreated, "")
	roleRow, err := env.perm.GetRoleByName(ctx, "biz_reader")
	if err != nil {
		t.Fatalf("查询新角色失败: %v", err)
	}
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/grants", adminToken, []byte(`{"roleId":"`+roleRow.ID+`","resourceId":"`+env.resID+`","action":"document.read","effect":"allow","dataScope":"all"}`), "application/json"), http.StatusCreated, "")
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/role-assignments", adminToken, []byte(`{"principalId":"`+createdP.ID+`","roleId":"`+roleRow.ID+`"}`), "application/json"), http.StatusNoContent, "")
	rrOrg := env.do(t, http.MethodPost, "/api/v1/org-units", adminToken, []byte(`{"name":"测试总部","parentId":""}`), "application/json")
	t001AssertCode(t, rrOrg, http.StatusCreated, "")
	var orgRow struct{ ID string }
	_ = json.Unmarshal(rrOrg.Body.Bytes(), &orgRow)
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/principals/"+createdP.ID+"/org-units", adminToken, []byte(`{"orgUnitId":"`+orgRow.ID+`","primary":true}`), "application/json"), http.StatusCreated, "")

	// 权限读取类接口：已认证普通主体可读，匿名不可读。
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/roles/biz_reader", ordinaryToken, nil, ""), http.StatusOK, "")
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/roles/biz_reader", "", nil, ""), http.StatusUnauthorized, "unauthorized")
}

func TestT001AC03PackageManagementEndToEnd(t *testing.T) {
	env := newT001Env(t)
	ordinaryToken := env.token(t, env.ordinary)
	adminToken := env.token(t, env.admin)

	writeCalls := []struct {
		path string
		body string
	}{
		{"/api/v1/packages", `{"namespace":"evil","name":"Evil","kind":"application"}`},
		{"/api/v1/resources", `{"packageId":"p","logicalId":"r","name":"r","kind":"entity"}`},
		{"/api/v1/fields", `{"resourceId":"r","logicalId":"f","name":"f","type":"string"}`},
		{"/api/v1/packages/pkg-any/publish", `{"version":"1.0.0"}`},
		{"/api/v1/packages/install", `{"namespace":"evil"}`},
		{"/api/v1/packages/crm/deactivate", `{}`},
		{"/api/v1/packages/crm/reactivate", `{}`},
		{"/api/v1/packages/crm/rollback", `{"revisionId":"rev-x"}`},
	}
	for _, c := range writeCalls {
		t001AssertCode(t, env.do(t, http.MethodPost, c.path, ordinaryToken, []byte(c.body), "application/json"), http.StatusForbidden, "forbidden")
	}

	// 包管理员（package.manage，但无 permission.manage）正常完成注册、发布、安装、停用、启用。
	pkgMgr := t001NewPrincipal(t, ctxBG(), env.perm, "package-manager")
	pkgRole, err := env.perm.CreateRole(ctxBG(), domainperm.Role{Name: "pkg_mgr_role"})
	if err != nil {
		t.Fatalf("创建包管理角色失败: %v", err)
	}
	env.grant(t, pkgRole.ID, "platform", "package.manage", "allow", domainperm.DataScopeAll)
	if err := env.perm.AssignRole(ctxBG(), pkgMgr, pkgRole.ID, "test"); err != nil {
		t.Fatalf("分配包管理角色失败: %v", err)
	}
	mgrToken := env.token(t, pkgMgr)
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/roles", mgrToken, []byte(`{"name":"pkg_mgr_no_perm"}`), "application/json"), http.StatusForbidden, "forbidden")

	rrPkg := env.do(t, http.MethodPost, "/api/v1/packages", mgrToken, []byte(`{"namespace":"mgrapp","name":"Mgr App","kind":"application"}`), "application/json")
	t001AssertCode(t, rrPkg, http.StatusCreated, "")
	var pkgOut struct{ ID string }
	_ = json.Unmarshal(rrPkg.Body.Bytes(), &pkgOut)
	rrRes := env.do(t, http.MethodPost, "/api/v1/resources", mgrToken, []byte(`{"packageId":"`+pkgOut.ID+`","logicalId":"item","name":"item","kind":"entity","label":"Item"}`), "application/json")
	t001AssertCode(t, rrRes, http.StatusCreated, "")
	var resOut struct{ ID string }
	_ = json.Unmarshal(rrRes.Body.Bytes(), &resOut)
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/fields", mgrToken, []byte(`{"resourceId":"`+resOut.ID+`","logicalId":"title","name":"title","type":"string","label":"Title"}`), "application/json"), http.StatusCreated, "")
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/packages/"+pkgOut.ID+"/publish", mgrToken, []byte(`{"version":"1.0.0"}`), "application/json"), http.StatusOK, "")

	manifest, err := os.ReadFile("../../../../samples/inspection/package.json")
	if err != nil {
		t.Fatalf("读取巡检样板包失败: %v", err)
	}
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/packages/install", mgrToken, manifest, "application/json"), http.StatusOK, "")
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/packages/inspection/deactivate", mgrToken, []byte(`{}`), "application/json"), http.StatusOK, "")
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/packages/inspection/reactivate", mgrToken, []byte(`{}`), "application/json"), http.StatusOK, "")

	// 内置 platform_admin 同时具备 package.manage。
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/packages/inspection/deactivate", adminToken, []byte(`{}`), "application/json"), http.StatusOK, "")
}

func ctxBG() context.Context { return context.Background() }

func TestT001AC04AC05BusinessDataDefaultDenyAndScope(t *testing.T) {
	env := newT001Env(t)
	ctx := context.Background()

	// 用未挂 AccessResolver 的独立种子服务准备分属不同主体的记录。
	docSchemaRepo := postgresdoc.NewSchemaRepository(env.pool)
	table, err := docSchemaRepo.GetTable(ctx, env.resID, "")
	if err != nil || table == nil {
		t.Fatalf("获取物理表失败: %v", err)
	}
	seedSvc := docsvc.NewService(docSchemaRepo, postgresdoc.NewRecordRepository(env.pool), auditsvc.NewService(postgresaudit.NewRepository(env.pool)))
	mkRec := func(actor, title string) string {
		rec, err := seedSvc.Create(ctx, table, domaindoc.CreateInput{Data: map[string]any{"title": title}, Actor: actor})
		if err != nil {
			t.Fatalf("写入种子记录失败: %v", err)
		}
		return rec.ID
	}
	alice := t001NewPrincipal(t, ctx, env.perm, "alice")
	bob := t001NewPrincipal(t, ctx, env.perm, "bob")
	zeroP := t001NewPrincipal(t, ctx, env.perm, "zero-user")
	aliceDoc := mkRec(alice, "alice的单据")
	bobDoc := mkRec(bob, "bob的单据")

	zeroTok := env.token(t, zeroP)
	zeroChecks := []struct {
		method, path string
		body         string
	}{
		{http.MethodGet, "/api/v1/data/secbiz/ticket/" + aliceDoc, ""},
		{http.MethodGet, "/api/v1/data/secbiz/ticket", ""},
		{http.MethodGet, "/api/v1/data/secbiz/ticket/aggregate?agg=count", ""},
		{http.MethodPost, "/api/v1/data/secbiz/ticket", `{"data":{"title":"zero"}}`},
		{http.MethodPut, "/api/v1/data/secbiz/ticket/" + aliceDoc, `{"data":{"title":"hack"},"version":1}`},
		{http.MethodDelete, "/api/v1/data/secbiz/ticket/" + aliceDoc, ""},
		{http.MethodPost, "/api/v1/data/secbiz/ticket/batch", `{"action":"delete","items":[{"id":"` + aliceDoc + `","version":1}]}`},
	}
	for _, c := range zeroChecks {
		t001AssertCode(t, env.do(t, c.method, c.path, zeroTok, []byte(c.body), "application/json"), http.StatusForbidden, "forbidden")
	}

	// 仅 read(self) 主体：列表只见自己记录，读他人/写/删/批量删全部 403。
	readerRole, _ := env.perm.CreateRole(ctx, domainperm.Role{Name: "reader_self"})
	if err := env.perm.AssignRole(ctx, alice, readerRole.ID, "test"); err != nil {
		t.Fatalf("分配 read 角色失败: %v", err)
	}
	env.grant(t, readerRole.ID, env.resID, "document.read", "allow", domainperm.DataScopeSelf)
	aliceTok := env.token(t, alice)

	rrList := env.do(t, http.MethodGet, "/api/v1/data/secbiz/ticket", aliceTok, nil, "")
	t001AssertCode(t, rrList, http.StatusOK, "")
	var listBody struct {
		Items []domaindoc.Record `json:"items"`
		Total int64              `json:"total"`
	}
	if err := json.Unmarshal(rrList.Body.Bytes(), &listBody); err != nil || listBody.Total != 1 || len(listBody.Items) != 1 || listBody.Items[0].ID != aliceDoc {
		t.Fatalf("read(self) 列表应仅含本人 1 条记录，实际 %+v body=%s err=%v", listBody, rrList.Body.String(), err)
	}
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/data/secbiz/ticket/"+aliceDoc, aliceTok, nil, ""), http.StatusOK, "")
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/data/secbiz/ticket/"+bobDoc, aliceTok, nil, ""), http.StatusForbidden, "forbidden")
	t001AssertCode(t, env.do(t, http.MethodPut, "/api/v1/data/secbiz/ticket/"+aliceDoc, aliceTok, []byte(`{"data":{"title":"self-update"},"version":1}`), "application/json"), http.StatusForbidden, "forbidden")
	t001AssertCode(t, env.do(t, http.MethodDelete, "/api/v1/data/secbiz/ticket/"+aliceDoc, aliceTok, nil, ""), http.StatusForbidden, "forbidden")
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/data/secbiz/ticket/batch", aliceTok, []byte(`{"action":"delete","items":[{"id":"`+aliceDoc+`","version":1}]}`), "application/json"), http.StatusForbidden, "forbidden")

	// 批量越范围整批拒绝、零部分写入：bob 仅有 read(self) + document.delete(self)。
	delRole, _ := env.perm.CreateRole(ctx, domainperm.Role{Name: "deleter_self"})
	if err := env.perm.AssignRole(ctx, bob, delRole.ID, "test"); err != nil {
		t.Fatalf("分配 delete 角色失败: %v", err)
	}
	env.grant(t, delRole.ID, env.resID, "document.read", "allow", domainperm.DataScopeSelf)
	env.grant(t, delRole.ID, env.resID, "document.delete", "allow", domainperm.DataScopeSelf)
	// 再为 bob 写一条本人记录，批量提交 [bob自己的记录, alice的记录]。
	bobOwnDoc := mkRec(bob, "bob待删单据")
	bobTok := env.token(t, bob)
	batchBody := `{"action":"delete","items":[{"id":"` + bobOwnDoc + `","version":1},{"id":"` + aliceDoc + `","version":1}]}`
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/data/secbiz/ticket/batch", bobTok, []byte(batchBody), "application/json"), http.StatusForbidden, "forbidden")

	var deletedCount int
	if err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM `+pgx.Identifier{table.TableName}.Sanitize()+` WHERE deleted_at IS NOT NULL`).Scan(&deletedCount); err != nil {
		t.Fatalf("查询软删除记录数失败: %v", err)
	}
	if deletedCount != 0 {
		t.Fatalf("批量越范围被拒绝后不得有任何记录被删除，实际删除 %d 条", deletedCount)
	}
	// 纯本人范围批量删除应成功，证明上述 403 来自越范围预检而非功能本身不可用。
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/data/secbiz/ticket/batch", bobTok, []byte(`{"action":"delete","items":[{"id":"`+bobOwnDoc+`","version":1}]}`), "application/json"), http.StatusOK, "")
}

func TestT001AC06AC07DMSDefaultEnforceAndJWTMe(t *testing.T) {
	env := newT001Env(t)
	ctx := context.Background()

	noDMS := t001NewPrincipal(t, ctx, env.perm, "dms-none")
	noDMSTok := env.token(t, noDMS)
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/dms/tree", noDMSTok, nil, ""), http.StatusForbidden, "forbidden")
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/dms/documents?nodeId=any", noDMSTok, nil, ""), http.StatusForbidden, "forbidden")
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/dms/documents/any-doc/download", noDMSTok, nil, ""), http.StatusForbidden, "forbidden")
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/dms/search?q=test", noDMSTok, nil, ""), http.StatusForbidden, "forbidden")
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/dms/nodes", noDMSTok, []byte(`{"type":"module","name":"越权目录"}`), "application/json"), http.StatusForbidden, "forbidden")
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/dms/documents", noDMSTok, []byte(`{"nodeId":"n","docType":"spec","title":"越权文档"}`), "application/json"), http.StatusForbidden, "forbidden")

	// 只授 dms.read 的用户可以读，但仍不能写。
	readOnly := t001NewPrincipal(t, ctx, env.perm, "dms-reader-only")
	roRole, _ := env.perm.CreateRole(ctx, domainperm.Role{Name: "dms_ro"})
	env.grant(t, roRole.ID, "dms", "dms.read", "allow", domainperm.DataScopeAll)
	_ = env.perm.AssignRole(ctx, readOnly, roRole.ID, "test")
	roTok := env.token(t, readOnly)
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/dms/tree", roTok, nil, ""), http.StatusOK, "")
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/dms/documents?nodeId=x", roTok, nil, ""), http.StatusOK, "")
	t001AssertCode(t, env.do(t, http.MethodPost, "/api/v1/dms/nodes", roTok, []byte(`{"type":"module","name":"只读用户建目录"}`), "application/json"), http.StatusForbidden, "forbidden")

	// 授予 dms.read + dms.write 的角色可正常读写与下载。
	writer := t001NewPrincipal(t, ctx, env.perm, "dms-writer")
	wRole, _ := env.perm.CreateRole(ctx, domainperm.Role{Name: "dms_rw"})
	env.grant(t, wRole.ID, "dms", "dms.read", "allow", domainperm.DataScopeAll)
	env.grant(t, wRole.ID, "dms", "dms.write", "allow", domainperm.DataScopeAll)
	_ = env.perm.AssignRole(ctx, writer, wRole.ID, "test")
	wTok := env.token(t, writer)
	rrNode := env.do(t, http.MethodPost, "/api/v1/dms/nodes", wTok, []byte(`{"type":"module","name":"授权模块"}`), "application/json")
	t001AssertCode(t, rrNode, http.StatusCreated, "")
	var nodeOut struct{ ID string }
	_ = json.Unmarshal(rrNode.Body.Bytes(), &nodeOut)
	rrDoc := env.do(t, http.MethodPost, "/api/v1/dms/documents", wTok, []byte(`{"nodeId":"`+nodeOut.ID+`","docType":"spec","title":"授权文档"}`), "application/json")
	t001AssertCode(t, rrDoc, http.StatusCreated, "")
	var docOut struct{ ID string }
	_ = json.Unmarshal(rrDoc.Body.Bytes(), &docOut)

	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/dms/documents?nodeId="+nodeOut.ID, roTok, nil, ""), http.StatusOK, "")
	if _, err := env.dms.UploadVersion(ctx, docOut.ID, appdms.UploadVersionInput{Actor: writer, Filename: "a.txt", ContentType: "text/plain", Reader: strings.NewReader("hello")}); err != nil {
		t.Fatalf("写入 DMS 初始版本失败: %v", err)
	}
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/dms/documents/"+docOut.ID+"/download", wTok, nil, ""), http.StatusOK, "")
	t001AssertCode(t, env.do(t, http.MethodGet, "/api/v1/dms/documents/"+docOut.ID+"/download", noDMSTok, nil, ""), http.StatusForbidden, "forbidden")

	// AC-07：生产 JWT 模式下零角色主体持有效 token 访问 /me 返回 200；伪造 X-Actor-ID 无 token 返回 401。
	meOK := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	meOK.Header.Set("Authorization", "Bearer "+env.token(t, noDMS))
	meOK.Header.Set("X-Actor-ID", env.admin)
	meRec := httptest.NewRecorder()
	env.handler.ServeHTTP(meRec, meOK)
	t001AssertCode(t, meRec, http.StatusOK, "")

	meForged := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	meForged.Header.Set("X-Actor-ID", env.admin)
	meForgedRec := httptest.NewRecorder()
	env.handler.ServeHTTP(meForgedRec, meForged)
	t001AssertCode(t, meForgedRec, http.StatusUnauthorized, "unauthorized")

	// 持有效 token 但伪造 X-Actor-ID 提权：主体仍取 token 本人，业务仍 403。
	bizSpoof := httptest.NewRequest(http.MethodGet, "/api/v1/data/secbiz/ticket", nil)
	bizSpoof.Header.Set("Authorization", "Bearer "+env.token(t, noDMS))
	bizSpoof.Header.Set("X-Actor-ID", env.admin)
	bizSpoofRec := httptest.NewRecorder()
	env.handler.ServeHTTP(bizSpoofRec, bizSpoof)
	t001AssertCode(t, bizSpoofRec, http.StatusForbidden, "forbidden")
}
