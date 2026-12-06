package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appsvc "metaweave/internal/app/metadata"
	domainmeta "metaweave/internal/domain/metadata"
	domainperm "metaweave/internal/domain/permission"
)

type mockMetadataService struct {
	packages  []*domainmeta.Package
	resources []*domainmeta.Resource
	fields    []*domainmeta.Field
	published []*domainmeta.PublishRecord
	schema    *appsvc.UISchema
	schemaErr error
}

func (m *mockMetadataService) RegisterPackage(ctx context.Context, p domainmeta.Package, actor string) (*domainmeta.Package, error) {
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

type mockPermissionService struct {
	principals []*domainperm.Principal
	roles      []*domainperm.Role
	grants     []*domainperm.Grant
	decision   domainperm.Decision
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

func (m *mockPermissionService) AssignRole(ctx context.Context, principalID, roleID, actor string) error {
	return nil
}

func (m *mockPermissionService) CreateGrant(ctx context.Context, g domainperm.Grant, actor string) (*domainperm.Grant, error) {
	g.ID = "grant-1"
	m.grants = append(m.grants, &g)
	return &g, nil
}

func (m *mockPermissionService) Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error) {
	return m.decision, nil
}

func TestRegisterPackageEndpoint(t *testing.T) {
	meta := &mockMetadataService{}
	perm := &mockPermissionService{}
	handler := NewHandler(meta, perm, DocumentServices{})

	body := `{"namespace":"core","name":"Core","kind":"kernel"}`
	req := httptest.NewRequest(http.MethodPost, "/packages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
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
	handler := NewHandler(meta, perm, DocumentServices{})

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
	handler := NewHandler(meta, perm, DocumentServices{})

	req := httptest.NewRequest(http.MethodGet, "/decisions?principalId=p1&resourceId=r1&action=read", nil)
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
