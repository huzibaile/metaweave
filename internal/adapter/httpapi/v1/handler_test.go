package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appsaction "github.com/huzibaile/metaweave/internal/app/action"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	domainaction "github.com/huzibaile/metaweave/internal/domain/action"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

var testAllowDecision = domainperm.Decision{Allowed: true, Effect: domainperm.EffectAllow, DataScope: domainperm.DataScopeAll}

type mockMetadataService struct {
	packages       []*domainmeta.Package
	resources      []*domainmeta.Resource
	fields         []*domainmeta.Field
	published      []*domainmeta.PublishRecord
	schema         *appsvc.UISchema
	schemaErr      error
	installRecord  *domainmeta.InstallRecord
	installRecords []domainmeta.InstallRecord
	installErr     error
	assets         map[string]*domainmeta.PackageAsset
	lastAssets     []domainmeta.PackageAsset
	lastActor      string
}

func (m *mockMetadataService) RegisterPackage(ctx context.Context, p domainmeta.Package, actor string) (*domainmeta.Package, error) {
	m.lastActor = actor
	p.ID = "pkg-1"
	m.packages = append(m.packages, &p)
	return &p, nil
}

func (m *mockMetadataService) RegisterResource(ctx context.Context, r domainmeta.Resource, actor string) (*domainmeta.Resource, error) {
	r.ID = "res-1"
	m.resources = append(m.resources, &r)
	return &r, nil
}

func (m *mockMetadataService) RegisterField(ctx context.Context, f domainmeta.Field, actor string) (*domainmeta.Field, error) {
	f.ID = "field-1"
	m.fields = append(m.fields, &f)
	return &f, nil
}

func (m *mockMetadataService) PublishPackage(ctx context.Context, packageID, version, actor string) (*domainmeta.PublishRecord, error) {
	pr := &domainmeta.PublishRecord{ID: "pub-1", PackageID: packageID, Version: version}
	m.published = append(m.published, pr)
	return pr, nil
}

func (m *mockMetadataService) GetPublishedResourceSchema(ctx context.Context, packageNamespace, resourceLogicalID string) (*appsvc.UISchema, error) {
	return m.schema, m.schemaErr
}

// ListPublishedSchemas 返回当前 mock 的单个 schema，未配置时返回空列表。
func (m *mockMetadataService) ListPublishedSchemas(ctx context.Context) ([]appsvc.UISchema, error) {
	if m.schemaErr != nil {
		return nil, m.schemaErr
	}
	if m.schema == nil {
		return nil, nil
	}
	return []appsvc.UISchema{*m.schema}, nil
}

func (m *mockMetadataService) InstallPackage(ctx context.Context, manifest []byte, actor string) (*domainmeta.InstallRecord, error) {
	return m.installRecord, m.installErr
}

func (m *mockMetadataService) InstallPackageWithAssets(ctx context.Context, manifest []byte, assets []domainmeta.PackageAsset, actor string) (*domainmeta.InstallRecord, error) {
	m.lastAssets = assets
	return m.installRecord, m.installErr
}

func (m *mockMetadataService) GetPackageAsset(ctx context.Context, namespace, path string) (*domainmeta.PackageAsset, error) {
	if m.installErr != nil {
		return nil, m.installErr
	}
	if asset, ok := m.assets[namespace+"/"+path]; ok {
		return asset, nil
	}
	return nil, domainmeta.ErrNotFound
}

func (m *mockMetadataService) DeactivatePackage(ctx context.Context, namespace, actor string) (*domainmeta.InstallRecord, error) {
	return m.installRecord, m.installErr
}

func (m *mockMetadataService) ReactivatePackage(ctx context.Context, namespace, actor string) (*domainmeta.InstallRecord, error) {
	return m.installRecord, m.installErr
}

func (m *mockMetadataService) RollbackPackage(ctx context.Context, namespace, revisionID, actor string) (*domainmeta.InstallRecord, error) {
	return m.installRecord, m.installErr
}

func (m *mockMetadataService) ListInstallRecords(ctx context.Context, namespace string) ([]domainmeta.InstallRecord, error) {
	return m.installRecords, m.installErr
}

type mockPermissionService struct {
	principals   []*domainperm.Principal
	roles        []*domainperm.Role
	grants       []*domainperm.Grant
	decision     domainperm.Decision
	decideActors []string
}

func (m *mockPermissionService) CreatePrincipal(ctx context.Context, p domainperm.Principal) (*domainperm.Principal, error) {
	p.ID = "principal-1"
	m.principals = append(m.principals, &p)
	return &p, nil
}

func (m *mockPermissionService) CreateRole(ctx context.Context, r domainperm.Role) (*domainperm.Role, error) {
	r.ID = "role-1"
	m.roles = append(m.roles, &r)
	return &r, nil
}

func (m *mockPermissionService) GetRoleByName(ctx context.Context, name string) (*domainperm.Role, error) {
	for _, r := range m.roles {
		if r.Name == name {
			return r, nil
		}
	}
	return &domainperm.Role{ID: "role-1", Name: name}, nil
}

func (m *mockPermissionService) AssignRole(ctx context.Context, principalID, roleID, actor string) error {
	return nil
}

func (m *mockPermissionService) CreateGrant(ctx context.Context, g domainperm.Grant, actor string) (*domainperm.Grant, error) {
	g.ID = "grant-1"
	m.grants = append(m.grants, &g)
	return &g, nil
}

func (m *mockPermissionService) Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error) {
	m.decideActors = append(m.decideActors, principalID+":"+resourceID+":"+action)
	return m.decision, nil
}

func (m *mockPermissionService) CreateOrgUnit(ctx context.Context, name, parentID, actor string) (*domainperm.OrgUnit, error) {
	return &domainperm.OrgUnit{ID: "org-1", Name: name, ParentID: parentID}, nil
}

func (m *mockPermissionService) ListOrgUnits(ctx context.Context) ([]domainperm.OrgUnit, error) {
	return []domainperm.OrgUnit{{ID: "org-1"}}, nil
}

func (m *mockPermissionService) AssignPrincipalOrg(ctx context.Context, principalID, orgUnitID string, primary bool, actor string) (*domainperm.PrincipalOrg, error) {
	return &domainperm.PrincipalOrg{PrincipalID: principalID, OrgUnitID: orgUnitID, Primary: primary}, nil
}

func (m *mockPermissionService) ListPrincipalOrgs(ctx context.Context, principalID string) ([]domainperm.PrincipalOrg, error) {
	return []domainperm.PrincipalOrg{{PrincipalID: principalID, OrgUnitID: "org-1"}}, nil
}

type mockActionService struct {
	executions    []*domainaction.Execution
	events        []domainaction.Event
	listedActions []domainaction.Action
	err           error
}

func (m *mockActionService) RegisterAction(ctx context.Context, a domainaction.Action, actor string) (*domainaction.Action, error) {
	a.ID = "action-1"
	return &a, nil
}

// ListActions 返回 mock 配置的动作列表。
func (m *mockActionService) ListActions(ctx context.Context, resourceID string) ([]domainaction.Action, error) {
	return m.listedActions, m.err
}

func (m *mockActionService) Execute(ctx context.Context, name, idempotencyKey, principalID string, input map[string]any) (*domainaction.Execution, error) {
	if m.err != nil {
		return nil, m.err
	}
	e := &domainaction.Execution{ID: "exec-1", Status: domainaction.StatusSucceeded}
	m.executions = append(m.executions, e)
	return e, nil
}

func (m *mockActionService) ListUnpublished(ctx context.Context, limit int) ([]domainaction.Event, error) {
	return m.events, nil
}

func (m *mockActionService) ListDeadLettered(ctx context.Context, limit int) ([]domainaction.Event, error) {
	return m.events, nil
}

func (m *mockActionService) ReplayDeadLetter(ctx context.Context, id string) error {
	return m.err
}

func TestRegisterPackageEndpoint(t *testing.T) {
	meta := &mockMetadataService{}
	perm := &mockPermissionService{decision: testAllowDecision}
	handler := NewHandler(Services{
		Metadata:   meta,
		Permission: perm,
		Actions:    &mockActionService{},
		Workflows:  &mockWorkflowService{},
	})

	body := `{"namespace":"core","name":"Core","kind":"kernel"}`
	req := httptest.NewRequest(http.MethodPost, "/packages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", testActorID)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	if len(meta.packages) != 1 {
		t.Fatalf("expected 1 package, got %d", len(meta.packages))
	}
}

func TestGetSchemaEndpoint(t *testing.T) {
	meta := &mockMetadataService{schema: &appsvc.UISchema{
		ResourceID: "res-1",
		Name:       "item",
		Label:      "Item",
		Fields:     []appsvc.UIField{{ID: "f1", Name: "title", Label: "Title", Type: "string"}},
	}}
	perm := &mockPermissionService{}
	handler := NewHandler(Services{
		Metadata:   meta,
		Permission: perm,
		Actions:    &mockActionService{},
		Workflows:  &mockWorkflowService{},
	})

	req := httptest.NewRequest(http.MethodGet, "/schema/hr/employee", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var schema appsvc.UISchema
	if err := json.Unmarshal(rr.Body.Bytes(), &schema); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	if schema.Name != "item" {
		t.Fatalf("unexpected schema name: %q", schema.Name)
	}
}

func TestDecisionEndpoint(t *testing.T) {
	meta := &mockMetadataService{}
	perm := &mockPermissionService{decision: domainperm.Decision{Allowed: true, Effect: domainperm.EffectAllow}}
	handler := NewHandler(Services{
		Metadata:   meta,
		Permission: perm,
		Actions:    &mockActionService{},
		Workflows:  &mockWorkflowService{},
	})

	req := httptest.NewRequest(http.MethodGet, "/decisions?principalId=p1&resourceId=r1&action=read", nil)
	req.Header.Set("X-Actor-ID", testActorID)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var decision domainperm.Decision
	if err := json.Unmarshal(rr.Body.Bytes(), &decision); err != nil {
		t.Fatalf("decode decision: %v", err)
	}
	if !decision.Allowed {
		t.Fatal("expected allowed decision")
	}
}

func TestCreatePrincipalUsesCamelCaseJSON(t *testing.T) {
	m := &mockPermissionService{decision: testAllowDecision}
	handler := NewHandler(Services{Permission: m})
	req := httptest.NewRequest(http.MethodPost, "/principals", strings.NewReader(`{"kind":"user","name":"验收用户"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", testActorID)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if !strings.Contains(body, `"id"`) || strings.Contains(body, `"ID"`) {
		t.Fatalf("expected lowercase json keys, got %s", body)
	}
}

func TestOutboxDeadLetterEndpoints(t *testing.T) {
	actions := &mockActionService{events: []domainaction.Event{{ID: "e1", Attempts: 10}}}
	handler := NewHandler(Services{Actions: actions}, WithOperationsToken(testOperationsToken))

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/outbox/dead-letter", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "e1") {
		t.Fatalf("unexpected dead letter list: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/outbox/dead-letter/e1/replay", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rr.Code, rr.Body.String())
	}

	actions.err = appsaction.ErrDeadLetterNotFound
	rr = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/outbox/dead-letter/missing/replay", nil)
	req.Header.Set("X-Operations-Token", testOperationsToken)
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rr.Code, rr.Body.String())
	}
}

func TestCreateOrgUnitEndpoint(t *testing.T) {
	mock := &mockPermissionService{decision: testAllowDecision}
	handler := NewHandler(Services{Permission: mock})
	req := httptest.NewRequest(http.MethodPost, "/org-units", strings.NewReader(`{"name":"总部","parentId":""}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", testActorID)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "org-1") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestCreateGrantAcceptsDataScope(t *testing.T) {
	mock := &mockPermissionService{decision: testAllowDecision}
	handler := NewHandler(Services{Permission: mock})
	req := httptest.NewRequest(http.MethodPost, "/grants", strings.NewReader(`{"roleId":"r1","resourceId":"res1","action":"read","effect":"allow","dataScope":"org_subtree"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", testActorID)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body)
	}
	if len(mock.grants) != 1 || mock.grants[0].DataScope != domainperm.DataScopeOrgSubtree {
		t.Fatalf("grant = %+v", mock.grants)
	}
}

func TestGetRoleByNameEndpoint(t *testing.T) {
	perm := &mockPermissionService{}
	handler := NewHandler(Services{
		Metadata:   &mockMetadataService{},
		Permission: perm,
		Actions:    &mockActionService{},
		Workflows:  &mockWorkflowService{},
	})

	req := httptest.NewRequest(http.MethodGet, "/roles/inspection_inspector", nil)
	req.Header.Set("X-Actor-ID", testActorID)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var role domainperm.Role
	if err := json.Unmarshal(rr.Body.Bytes(), &role); err != nil {
		t.Fatalf("decode role: %v", err)
	}
	if role.Name != "inspection_inspector" {
		t.Fatalf("unexpected role: %+v", role)
	}
}
