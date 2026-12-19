package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appsdoc "github.com/huzibaile/metaweave/internal/app/document"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
)

type mockDocumentSchemaRepository struct{}

func (mockDocumentSchemaRepository) GetTable(ctx context.Context, resourceID, revisionID string) (*domaindoc.ResourceTable, error) {
	return &domaindoc.ResourceTable{ResourceID: "res-1", TableName: "mw_doc_test_article"}, nil
}

func (mockDocumentSchemaRepository) CreateTable(ctx context.Context, table *domaindoc.ResourceTable) error {
	return nil
}

func (mockDocumentSchemaRepository) CreateColumn(ctx context.Context, column *domaindoc.TableColumn) error {
	return nil
}

func (mockDocumentSchemaRepository) ListColumns(ctx context.Context, resourceTableID string) ([]domaindoc.TableColumn, error) {
	return nil, nil
}

func (mockDocumentSchemaRepository) CreateTableRelation(ctx context.Context, relation *domaindoc.TableRelation) error {
	return nil
}

func (mockDocumentSchemaRepository) ListParentTables(ctx context.Context, childTableName string) ([]domaindoc.ResourceTable, error) {
	return nil, nil
}

func (mockDocumentSchemaRepository) ListReferencesTo(ctx context.Context, targetResourceID string) ([]domaindoc.ReferenceColumn, error) {
	return nil, nil
}

type mockDocumentService struct {
	rec       *domaindoc.Record
	results   []domaindoc.BatchResult
	err       error
	action    string
	actors    []string
	items     []domaindoc.BatchItem
	list      *domaindoc.ListResult
	query     *domaindoc.ListQuery
	aggregate *domaindoc.AggregateQuery
	aggResult *domaindoc.AggregateResult
}

func (m *mockDocumentService) Create(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.CreateInput) (*domaindoc.Record, error) {
	return m.rec, m.err
}
func (m *mockDocumentService) Get(ctx context.Context, table *domaindoc.ResourceTable, id string) (*domaindoc.Record, error) {
	return m.rec, m.err
}
func (m *mockDocumentService) Update(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.UpdateInput) (*domaindoc.Record, error) {
	return m.rec, m.err
}
func (m *mockDocumentService) Delete(ctx context.Context, table *domaindoc.ResourceTable, id, actor string) error {
	m.actors = append(m.actors, actor)
	return m.err
}
func (m *mockDocumentService) Submit(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error) {
	m.action = "submit"
	m.actors = append(m.actors, actor)
	return m.rec, m.err
}
func (m *mockDocumentService) Cancel(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error) {
	m.action = "cancel"
	return m.rec, m.err
}
func (m *mockDocumentService) Archive(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error) {
	return m.rec, m.err
}
func (m *mockDocumentService) Unarchive(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error) {
	return m.rec, m.err
}
func (m *mockDocumentService) Restore(ctx context.Context, table *domaindoc.ResourceTable, id string, version int64, actor string) (*domaindoc.Record, error) {
	m.action = "restore"
	m.actors = append(m.actors, actor)
	return m.rec, m.err
}
func (m *mockDocumentService) Batch(ctx context.Context, table *domaindoc.ResourceTable, action string, items []domaindoc.BatchItem, actor string) ([]domaindoc.BatchResult, error) {
	m.action = action
	m.items = items
	return m.results, m.err
}
func (m *mockDocumentService) List(ctx context.Context, table *domaindoc.ResourceTable, query domaindoc.ListQuery) (*domaindoc.ListResult, error) {
	m.query = &query
	return m.list, m.err
}

func (m *mockDocumentService) Aggregate(ctx context.Context, table *domaindoc.ResourceTable, query domaindoc.AggregateQuery) (*domaindoc.AggregateResult, error) {
	m.aggregate = &query
	return m.aggResult, m.err
}

func newDocumentTestHandler(svc *mockDocumentService) http.Handler {
	schema := &appsvc.UISchema{ResourceID: "res-1"}
	meta := &mockMetadataService{schema: schema}
	return NewHandler(Services{
		Metadata:   meta,
		Permission: &mockPermissionService{},
		Documents:  DocumentServices{Schema: mockDocumentSchemaRepository{}, Service: svc},
		Actions:    &mockActionService{},
		Workflows:  &mockWorkflowService{},
	})
}

func TestSubmitDocumentEndpoint(t *testing.T) {
	svc := &mockDocumentService{rec: &domaindoc.Record{ID: "doc-1", DocStatus: domaindoc.DocStatusSubmitted}}
	handler := newDocumentTestHandler(svc)

	req := httptest.NewRequest(http.MethodPost, "/data/ns/article/doc-1/submit", strings.NewReader(`{"version":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", "alice")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if svc.action != "submit" || len(svc.actors) == 0 || svc.actors[0] != "alice" {
		t.Fatalf("unexpected service call: action=%s actors=%v", svc.action, svc.actors)
	}
	var body domaindoc.Record
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.ID != "doc-1" {
		t.Fatalf("unexpected record: %+v", body)
	}
}

func TestSubmitDocumentConflictMapping(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{appsdoc.ErrInvalidState, "invalid_state"},
		{appsdoc.ErrArchived, "archived"},
		{appsdoc.ErrVersionConflict, "version_conflict"},
	}
	for _, tc := range cases {
		svc := &mockDocumentService{err: tc.err}
		handler := newDocumentTestHandler(svc)
		req := httptest.NewRequest(http.MethodPost, "/data/ns/article/doc-1/submit", strings.NewReader(`{"version":1}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("%v: expected 409, got %d", tc.err, rec.Code)
		}
		var body errorResponse
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if body.Code != tc.code {
			t.Fatalf("%v: expected code %s, got %s", tc.err, tc.code, body.Code)
		}
	}
}

func TestBatchDocumentEndpoint(t *testing.T) {
	svc := &mockDocumentService{results: []domaindoc.BatchResult{
		{ID: "a", OK: true},
		{ID: "b", Error: "version conflict"},
	}}
	handler := newDocumentTestHandler(svc)

	req := httptest.NewRequest(http.MethodPost, "/data/ns/article/batch", strings.NewReader(`{"action":"submit","items":[{"id":"a","version":1},{"id":"b","version":1}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if svc.action != "submit" || len(svc.items) != 2 {
		t.Fatalf("unexpected batch call: action=%s items=%v", svc.action, svc.items)
	}
	var body batchDocumentResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(body.Results) != 2 || !body.Results[0].OK || body.Results[1].OK {
		t.Fatalf("unexpected batch response: %+v", body)
	}
}

func TestBatchDocumentTooLarge(t *testing.T) {
	svc := &mockDocumentService{err: appsdoc.ErrBatchTooLarge}
	handler := newDocumentTestHandler(svc)
	req := httptest.NewRequest(http.MethodPost, "/data/ns/article/batch", strings.NewReader(`{"action":"submit","items":[]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestListDocumentsEndpoint(t *testing.T) {
	svc := &mockDocumentService{list: &domaindoc.ListResult{
		Items: []domaindoc.Record{{ID: "doc-1"}},
		Total: 42,
	}}
	handler := newDocumentTestHandler(svc)

	req := httptest.NewRequest(http.MethodGet, "/data/ns/article?limit=5&offset=2&status=1&sort=-created_at&deleted=include&filter.title=news", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if svc.query == nil {
		t.Fatal("service List not called")
	}
	got := svc.query
	if got.Limit != 5 || got.Offset != 2 || got.Sort != "-created_at" || got.Deleted != "include" {
		t.Fatalf("query = %+v", got)
	}
	if got.Status == nil || *got.Status != 1 {
		t.Fatalf("status = %v, want 1", got.Status)
	}
	if got.Filters["title"] != "news" {
		t.Fatalf("filters = %+v", got.Filters)
	}
	var body domaindoc.ListResult
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Total != 42 || len(body.Items) != 1 {
		t.Fatalf("body = %+v", body)
	}
}

func TestListDocumentsRejectsBadInteger(t *testing.T) {
	handler := newDocumentTestHandler(&mockDocumentService{})
	req := httptest.NewRequest(http.MethodGet, "/data/ns/article?limit=abc", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestListDocumentsMapsInvalidQuery(t *testing.T) {
	handler := newDocumentTestHandler(&mockDocumentService{err: appsdoc.ErrInvalidQuery})
	req := httptest.NewRequest(http.MethodGet, "/data/ns/article?sort=secret", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestRestoreDocumentEndpoint(t *testing.T) {
	svc := &mockDocumentService{rec: &domaindoc.Record{ID: "doc-1", Version: 3}}
	handler := newDocumentTestHandler(svc)

	req := httptest.NewRequest(http.MethodPost, "/data/ns/article/doc-1/restore", strings.NewReader(`{"version":2}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", "alice")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if svc.action != "restore" || len(svc.actors) == 0 || svc.actors[0] != "alice" {
		t.Fatalf("unexpected service call: action=%s actors=%v", svc.action, svc.actors)
	}
}

func TestRestoreDocumentRequiresActor(t *testing.T) {
	svc := &mockDocumentService{err: appsdoc.ErrActorRequired}
	handler := newDocumentTestHandler(svc)

	req := httptest.NewRequest(http.MethodPost, "/data/ns/article/doc-1/restore", strings.NewReader(`{"version":0}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAggregateDocumentsEndpoint(t *testing.T) {
	svc := &mockDocumentService{aggResult: &domaindoc.AggregateResult{
		Agg:   "sum",
		Field: "amount",
		Rows:  []domaindoc.AggregateRow{{Group: "a", Value: "30"}},
	}}
	handler := newDocumentTestHandler(svc)

	req := httptest.NewRequest(http.MethodGet, "/data/ns/article/aggregate?agg=sum&field=amount&groupBy=category&status=1&deleted=include&filter.title=news", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := svc.aggregate
	if got == nil || got.Agg != "sum" || got.Field != "amount" || got.GroupBy != "category" || got.Deleted != "include" {
		t.Fatalf("query = %+v", got)
	}
	if got.Status == nil || *got.Status != 1 || got.Filters["title"] != "news" {
		t.Fatalf("status/filters = %+v", got)
	}

	bad := httptest.NewRequest(http.MethodGet, "/data/ns/article/aggregate?agg=sum&status=x", nil)
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", badRec.Code, badRec.Body.String())
	}
}

func TestDocumentFieldForbiddenMapping(t *testing.T) {
	svc := &mockDocumentService{err: appsdoc.ErrFieldForbidden}
	handler := newDocumentTestHandler(svc)

	req := httptest.NewRequest(http.MethodPost, "/data/ns/article", strings.NewReader(`{"data":{"title":"x"}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor-ID", "alice")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d body=%s", rec.Code, rec.Body.String())
	}
	var body errorResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Code != "field_forbidden" {
		t.Fatalf("expected field_forbidden, got %s", body.Code)
	}
}
