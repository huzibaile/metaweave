package document

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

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

func (r *fakeRecordRepository) Create(ctx context.Context, tableName string, record *domain.Record) error {
	r.records[record.ID] = record
	return nil
}

func (r *fakeRecordRepository) GetByID(ctx context.Context, tableName, id string) (*domain.Record, error) {
	return r.records[id], nil
}

func (r *fakeRecordRepository) Update(ctx context.Context, tableName string, record *domain.Record) error {
	r.records[record.ID] = record
	return nil
}

func (r *fakeRecordRepository) Delete(ctx context.Context, tableName, id string) error {
	delete(r.records, id)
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
