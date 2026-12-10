package document

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"metaweave/internal/domain/audit"
	domain "metaweave/internal/domain/document"
	"metaweave/internal/domain/formula"
	"metaweave/internal/domain/metadata"
	"metaweave/internal/platform/decimal"
)

type fakeSchemaRepository struct {
	tables []*domain.ResourceTable
}

func (r *fakeSchemaRepository) GetTable(ctx context.Context, resourceID, revisionID string) (*domain.ResourceTable, error) {
	for _, t := range r.tables {
		if t.ResourceID == resourceID && (revisionID == "" || t.RevisionID == revisionID) {
			return t, nil
		}
	}
	return nil, nil
}

func (r *fakeSchemaRepository) CreateTable(ctx context.Context, table *domain.ResourceTable) error {
	r.tables = append(r.tables, table)
	return nil
}

func (r *fakeSchemaRepository) CreateColumn(ctx context.Context, column *domain.TableColumn) error {
	return nil
}

func (r *fakeSchemaRepository) ListColumns(ctx context.Context, resourceTableID string) ([]domain.TableColumn, error) {
	return nil, nil
}

type fakeRecordRepository struct {
	records map[string]*domain.Record
}

func newFakeRecordRepository() *fakeRecordRepository {
	return &fakeRecordRepository{records: make(map[string]*domain.Record)}
}

// RunInTx gives the fake transactional semantics: on error the in-memory
// records are restored so service-level rollback behaviour can be tested.
func (r *fakeRecordRepository) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	backup := make(map[string]*domain.Record, len(r.records))
	for id, rec := range r.records {
		cp := *rec
		backup[id] = &cp
	}
	if err := fn(ctx); err != nil {
		r.records = backup
		return err
	}
	return nil
}

func (r *fakeRecordRepository) Create(ctx context.Context, tableName string, record *domain.Record) error {
	r.records[record.ID] = record
	return nil
}

func (r *fakeRecordRepository) GetByID(ctx context.Context, tableName, id string) (*domain.Record, error) {
	rec := r.records[id]
	if rec == nil || rec.IsDeleted() {
		return nil, nil
	}
	return rec, nil
}

func (r *fakeRecordRepository) Update(ctx context.Context, tableName string, record *domain.Record) error {
	r.records[record.ID] = record
	return nil
}

func (r *fakeRecordRepository) SoftDelete(ctx context.Context, tableName, id, actor string, at time.Time) error {
	rec := r.records[id]
	if rec == nil || rec.IsDeleted() {
		return domain.ErrRecordNotFound
	}
	now := at
	rec.DeletedAt = &now
	rec.UpdatedAt = at
	rec.UpdatedBy = actor
	return nil
}

func (r *fakeRecordRepository) SetDocStatus(ctx context.Context, tableName, id string, from, to int, version int64, actor string, at time.Time) error {
	rec := r.records[id]
	if rec == nil || rec.IsDeleted() {
		return domain.ErrRecordNotFound
	}
	if rec.IsArchived() {
		return domain.ErrArchived
	}
	if rec.DocStatus != from || rec.Version != version {
		return domain.ErrVersionConflict
	}
	rec.DocStatus = to
	rec.UpdatedAt = at
	rec.UpdatedBy = actor
	return nil
}

func (r *fakeRecordRepository) SetArchived(ctx context.Context, tableName, id string, archived bool, version int64, actor string, at time.Time) error {
	rec := r.records[id]
	if rec == nil || rec.IsDeleted() {
		return domain.ErrRecordNotFound
	}
	if archived == rec.IsArchived() || rec.Version != version {
		return domain.ErrVersionConflict
	}
	if archived {
		now := at
		rec.ArchivedAt = &now
	} else {
		rec.ArchivedAt = nil
	}
	rec.UpdatedAt = at
	rec.UpdatedBy = actor
	return nil
}

func TestCreateRejectsUnknownFields(t *testing.T) {
	schemaRepo := &fakeSchemaRepository{}
	recordRepo := newFakeRecordRepository()
	svc := NewService(schemaRepo, recordRepo)

	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "title", ColumnName: "title", FieldType: "string"},
		},
	}

	_, err := svc.Create(context.Background(), table, domain.CreateInput{
		Data:  map[string]any{"title": "Hello", "unknown": "x"},
		Actor: "admin",
	})
	if err == nil {
		t.Fatal("expected error for unknown field")
	}
}

func TestCreateRecalculatesFormula(t *testing.T) {
	schemaRepo := &fakeSchemaRepository{}
	recordRepo := newFakeRecordRepository()
	svc := NewService(schemaRepo, recordRepo)

	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "a", ColumnName: "a", FieldType: "integer"},
			{FieldLogicalID: "b", ColumnName: "b", FieldType: "integer"},
			{FieldLogicalID: "sum", ColumnName: "sum", FieldType: "integer", Formula: "a + b"},
		},
	}

	rec, err := svc.Create(context.Background(), table, domain.CreateInput{
		Data:  map[string]any{"a": int64(2), "b": int64(3)},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	gotSum, ok := rec.Data["sum"].(formula.DecimalValue)
	if !ok {
		t.Fatalf("expected decimal sum, got %T", rec.Data["sum"])
	}
	if gotSum.Cmp(decimal.New(5, 0)) != 0 {
		t.Fatalf("expected sum=5, got %v", gotSum)
	}
}

func TestExtractFieldsAfterJSONRoundTrip(t *testing.T) {
	// Simulate the snapshot structure built by the metadata service and
	// round-tripped through PostgreSQL JSONB (which decodes arrays as []any).
	snapshot := map[string]any{
		"resources": []map[string]any{
			{"id": "res-uuid", "logicalId": "article", "name": "article"},
		},
		"fields": []map[string]any{
			{"id": "f1", "resourceId": "res-uuid", "logicalId": "title", "name": "title", "fieldType": "string", "required": true},
			{"id": "f2", "resourceId": "res-uuid", "logicalId": "views", "name": "views", "fieldType": "integer"},
		},
	}

	// Round-trip through JSON to mimic pgx JSONB decode.
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	fields, err := extractFields(decoded, "article")
	if err != nil {
		t.Fatalf("extractFields: %v", err)
	}
	if len(fields) != 2 {
		t.Fatalf("expected 2 fields, got %d: %+v", len(fields), fields)
	}
	if fields[0].LogicalID != "title" || fields[0].FieldType != metadata.FieldTypeString {
		t.Fatalf("unexpected field[0]: %+v", fields[0])
	}
	if fields[1].LogicalID != "views" || fields[1].FieldType != metadata.FieldTypeInteger {
		t.Fatalf("unexpected field[1]: %+v", fields[1])
	}
}

func TestEvaluateFormula(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())

	val, err := svc.EvaluateFormula(context.Background(), &domain.ResourceTable{}, []metadata.Field{}, "1 + 2 * 3", &domain.Record{Data: map[string]any{}})
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got, ok := val.(formula.DecimalValue)
	if !ok {
		t.Fatalf("expected decimal result, got %T", val)
	}
	if got.Cmp(decimal.New(7, 0)) != 0 {
		t.Fatalf("expected 7, got %v", got)
	}
}

func TestUpdatePreservesFieldsNotSent(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "a", ColumnName: "a", FieldType: "integer"},
			{FieldLogicalID: "b", ColumnName: "b", FieldType: "integer"},
			{FieldLogicalID: "sum", ColumnName: "sum", FieldType: "integer", Formula: "a + b"},
		},
	}
	created, err := svc.Create(context.Background(), table, domain.CreateInput{
		Data:  map[string]any{"a": int64(2), "b": int64(3)},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	updated, err := svc.Update(context.Background(), table, domain.UpdateInput{
		ID:      created.ID,
		Data:    map[string]any{"b": int64(5)},
		Version: created.Version,
		Actor:   "admin",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Data["a"] != int64(2) {
		t.Fatalf("expected untouched field a=2, got %v", updated.Data["a"])
	}
	if sum, ok := updated.Data["sum"].(formula.DecimalValue); !ok || sum.Cmp(decimal.New(7, 0)) != 0 {
		t.Fatalf("expected recomputed sum=7, got %v", updated.Data["sum"])
	}
}

func TestFormulaDependencyOrder(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "a", ColumnName: "a", FieldType: "integer"},
			{FieldLogicalID: "double", ColumnName: "", FieldType: "formula", Formula: "a * 2"},
			{FieldLogicalID: "quad", ColumnName: "", FieldType: "formula", Formula: "double * 2"},
		},
	}
	rec, err := svc.Create(context.Background(), table, domain.CreateInput{
		Data:  map[string]any{"a": int64(3)},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for field, want := range map[string]int64{"double": 6, "quad": 12} {
		got, ok := rec.Data[field].(formula.DecimalValue)
		if !ok || got.Cmp(decimal.New(want, 0)) != 0 {
			t.Fatalf("expected %s=%d, got %v", field, want, rec.Data[field])
		}
	}
}

func TestFormulaCycleRejected(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "x", ColumnName: "", FieldType: "formula", Formula: "y + 1"},
			{FieldLogicalID: "y", ColumnName: "", FieldType: "formula", Formula: "x + 1"},
		},
	}
	_, err := svc.Create(context.Background(), table, domain.CreateInput{Data: map[string]any{}, Actor: "admin"})
	if !errors.Is(err, ErrInvalidFormula) {
		t.Fatalf("expected ErrInvalidFormula, got %v", err)
	}
}

func TestClientCannotForgeFormulaValue(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "a", ColumnName: "a", FieldType: "integer"},
			{FieldLogicalID: "sum", ColumnName: "", FieldType: "formula", Formula: "a + 1"},
		},
	}
	rec, err := svc.Create(context.Background(), table, domain.CreateInput{
		Data:  map[string]any{"a": int64(1), "sum": int64(999)},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if sum, ok := rec.Data["sum"].(formula.DecimalValue); !ok || sum.Cmp(decimal.New(2, 0)) != 0 {
		t.Fatalf("expected recomputed sum=2, got %v", rec.Data["sum"])
	}
}

func TestExtractFieldsKeepsFormula(t *testing.T) {
	snapshot := map[string]any{
		"resources": []any{map[string]any{"id": "res-uuid", "logicalId": "article"}},
		"fields": []any{
			map[string]any{"id": "f3", "resourceId": "res-uuid", "logicalId": "total", "name": "total", "fieldType": "formula", "formula": "price * qty", "sortOrder": float64(3)},
		},
	}
	fields, err := extractFields(snapshot, "article")
	if err != nil {
		t.Fatalf("extractFields: %v", err)
	}
	if len(fields) != 1 || fields[0].Formula != "price * qty" || fields[0].SortOrder != 3 {
		t.Fatalf("formula not preserved: %+v", fields)
	}
}

type fakeAuditWriter struct {
	records []struct {
		action string
		target string
	}
	failWith error
}

func (w *fakeAuditWriter) Write(ctx context.Context, rec audit.Record) error {
	if w.failWith != nil {
		return w.failWith
	}
	w.records = append(w.records, struct {
		action string
		target string
	}{action: rec.Action, target: rec.ResourceID})
	return nil
}

func lifecycleTable() *domain.ResourceTable {
	return &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "title", ColumnName: "title", FieldType: "string"},
		},
	}
}

func createLifecycleDoc(t *testing.T, svc *Service, table *domain.ResourceTable) *domain.Record {
	t.Helper()
	rec, err := svc.Create(context.Background(), table, domain.CreateInput{
		Data:  map[string]any{"title": "Doc"},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return rec
}

func TestSubmitMakesDocumentImmutable(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := lifecycleTable()
	rec := createLifecycleDoc(t, svc, table)
	ctx := context.Background()

	draftVersion := rec.Version
	submitted, err := svc.Submit(ctx, table, rec.ID, draftVersion, "admin")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if submitted.DocStatus != domain.DocStatusSubmitted || submitted.Version != draftVersion+1 {
		t.Fatalf("unexpected submitted record: status=%d version=%d", submitted.DocStatus, submitted.Version)
	}
	if _, err := svc.Update(ctx, table, domain.UpdateInput{ID: rec.ID, Data: map[string]any{"title": "X"}, Version: submitted.Version, Actor: "admin"}); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState updating submitted document, got %v", err)
	}
	if _, err := svc.Submit(ctx, table, rec.ID, submitted.Version, "admin"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState resubmitting, got %v", err)
	}
	cancelled, err := svc.Cancel(ctx, table, rec.ID, submitted.Version, "admin")
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if cancelled.DocStatus != domain.DocStatusCancelled {
		t.Fatalf("expected cancelled status, got %d", cancelled.DocStatus)
	}
	if _, err := svc.Update(ctx, table, domain.UpdateInput{ID: rec.ID, Data: map[string]any{"title": "X"}, Version: cancelled.Version, Actor: "admin"}); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState updating cancelled document, got %v", err)
	}
	if err := svc.Delete(ctx, table, rec.ID, "admin"); err != nil {
		t.Fatalf("delete cancelled: %v", err)
	}
	if _, err := svc.Get(ctx, table, rec.ID); !errors.Is(err, ErrRecordNotFound) {
		t.Fatalf("expected ErrRecordNotFound after soft delete, got %v", err)
	}
}

func TestArchiveFreezesDocumentUntilUnarchived(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := lifecycleTable()
	rec := createLifecycleDoc(t, svc, table)
	ctx := context.Background()

	if _, err := svc.Archive(ctx, table, rec.ID, rec.Version, "admin"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState archiving draft, got %v", err)
	}
	submitted, err := svc.Submit(ctx, table, rec.ID, rec.Version, "admin")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	archived, err := svc.Archive(ctx, table, rec.ID, submitted.Version, "admin")
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	if !archived.IsArchived() {
		t.Fatal("expected archived record")
	}
	if _, err := svc.Update(ctx, table, domain.UpdateInput{ID: rec.ID, Data: map[string]any{"title": "X"}, Version: archived.Version, Actor: "admin"}); !errors.Is(err, ErrArchived) {
		t.Fatalf("expected ErrArchived updating archived document, got %v", err)
	}
	if _, err := svc.Archive(ctx, table, rec.ID, archived.Version, "admin"); !errors.Is(err, ErrArchived) {
		t.Fatalf("expected ErrArchived archiving twice, got %v", err)
	}
	if err := svc.Delete(ctx, table, rec.ID, "admin"); !errors.Is(err, ErrArchived) {
		t.Fatalf("expected ErrArchived deleting archived document, got %v", err)
	}
	restored, err := svc.Unarchive(ctx, table, rec.ID, archived.Version, "admin")
	if err != nil {
		t.Fatalf("unarchive: %v", err)
	}
	if restored.IsArchived() {
		t.Fatal("expected unarchived record")
	}
	if err := svc.Delete(ctx, table, rec.ID, "admin"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState deleting submitted document, got %v", err)
	}
}

func TestBatchReportsPerItemResults(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := lifecycleTable()
	ctx := context.Background()
	a := createLifecycleDoc(t, svc, table)
	b := createLifecycleDoc(t, svc, table)

	results, err := svc.Batch(ctx, table, "submit", []domain.BatchItem{
		{ID: a.ID, Version: a.Version},
		{ID: b.ID, Version: b.Version + 99},
	}, "admin")
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if len(results) != 2 || !results[0].OK || results[1].OK {
		t.Fatalf("unexpected batch results: %+v", results)
	}
	if results[1].Error == "" {
		t.Fatal("expected per-item error message")
	}
	if _, err := svc.Batch(ctx, table, "submit", nil, "admin"); !errors.Is(err, ErrBatchTooLarge) {
		t.Fatalf("expected ErrBatchTooLarge for empty batch, got %v", err)
	}
	if _, err := svc.Batch(ctx, table, "explode", []domain.BatchItem{{ID: a.ID}}, "admin"); !errors.Is(err, ErrInvalidBatchAction) {
		t.Fatalf("expected ErrInvalidBatchAction, got %v", err)
	}
}

func TestLifecycleWritesAuditEvents(t *testing.T) {
	auditWriter := &fakeAuditWriter{}
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository(), auditWriter)
	table := lifecycleTable()
	ctx := context.Background()
	rec := createLifecycleDoc(t, svc, table)

	submitted, err := svc.Submit(ctx, table, rec.ID, rec.Version, "admin")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	cancelled, err := svc.Cancel(ctx, table, rec.ID, submitted.Version, "admin")
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	archived, err := svc.Archive(ctx, table, rec.ID, cancelled.Version, "admin")
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	if _, err := svc.Unarchive(ctx, table, rec.ID, archived.Version, "admin"); err != nil {
		t.Fatalf("unarchive: %v", err)
	}
	if err := svc.Delete(ctx, table, rec.ID, "admin"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	want := []string{"document.create", "document.submit", "document.cancel", "document.archive", "document.unarchive", "document.delete"}
	if len(auditWriter.records) != len(want) {
		t.Fatalf("expected %d audit events, got %d", len(want), len(auditWriter.records))
	}
	for i, action := range want {
		if auditWriter.records[i].action != action {
			t.Fatalf("event %d: expected %s, got %s", i, action, auditWriter.records[i].action)
		}
	}
}

func TestAuditFailureDoesNotAbortLifecycle(t *testing.T) {
	auditWriter := &fakeAuditWriter{failWith: errors.New("audit down")}
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository(), auditWriter)
	table := lifecycleTable()
	ctx := context.Background()
	rec := createLifecycleDoc(t, svc, table)

	if _, err := svc.Submit(ctx, table, rec.ID, rec.Version, "admin"); err != nil {
		t.Fatalf("expected submit to succeed despite audit failure, got %v", err)
	}
	if got, err := svc.Get(ctx, table, rec.ID); err != nil || got.DocStatus != domain.DocStatusSubmitted {
		t.Fatalf("expected document submitted, got %+v err=%v", got, err)
	}
}
