package document

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/document"
	"github.com/huzibaile/metaweave/internal/domain/formula"
	"github.com/huzibaile/metaweave/internal/domain/metadata"
	"github.com/huzibaile/metaweave/internal/platform/decimal"
)

type fakeSchemaRepository struct {
	tables []*domain.ResourceTable
}

func (r *fakeSchemaRepository) ListParentTables(ctx context.Context, childTableName string) ([]domain.ResourceTable, error) {
	var parents []domain.ResourceTable
	for _, t := range r.tables {
		for _, rel := range t.Relations {
			if rel.ChildTableName == childTableName {
				parents = append(parents, *t)
				break
			}
		}
	}
	return parents, nil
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

func (r *fakeSchemaRepository) CreateTableRelation(ctx context.Context, relation *domain.TableRelation) error {
	return nil
}

func (r *fakeSchemaRepository) ListReferencesTo(ctx context.Context, targetResourceID string) ([]domain.ReferenceColumn, error) {
	return nil, nil
}

type fakeRecordRepository struct {
	records              map[string]*domain.Record
	lastListOptions      *domain.ListOptions
	lastAggregateOptions *domain.AggregateOptions
	aggregateRows        []domain.AggregateRow
}

func newFakeRecordRepository() *fakeRecordRepository {
	return &fakeRecordRepository{records: make(map[string]*domain.Record)}
}

// RunInTx 为假实现赋予事务语义：出错时会恢复内存中的
// 记录，以便测试服务层的回滚行为。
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

func (r *fakeRecordRepository) GetIncludingDeleted(ctx context.Context, tableName, id string) (*domain.Record, error) {
	rec := r.records[id]
	if rec == nil {
		return nil, domain.ErrRecordNotFound
	}
	return rec, nil
}

func (r *fakeRecordRepository) Restore(ctx context.Context, tableName, id string, version int64, actor string, at time.Time) error {
	rec := r.records[id]
	if rec == nil || !rec.IsDeleted() || rec.Version != version {
		return domain.ErrVersionConflict
	}
	rec.DeletedAt = nil
	rec.Version++
	rec.UpdatedAt = at
	rec.UpdatedBy = actor
	return nil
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
	rec.Version++
	return nil
}

func (r *fakeRecordRepository) Directory() map[string]*domain.Record {
	return r.records
}

func (r *fakeRecordRepository) Count() int {
	return len(r.records)
}

func (r *fakeRecordRepository) Get(id string) *domain.Record {
	return r.records[id]
}

func (r *fakeRecordRepository) ListByOwner(ctx context.Context, tableName, ownerField, ownerID string) ([]domain.Record, error) {
	var rows []domain.Record
	for _, rec := range r.records {
		if rec.IsDeleted() {
			continue
		}
		if owner, ok := rec.Data[ownerField].(string); ok && owner == ownerID {
			rows = append(rows, *rec)
		}
	}
	return rows, nil
}

func (r *fakeRecordRepository) ExistsReference(ctx context.Context, tableName, field, value string) (bool, error) {
	for _, rec := range r.records {
		if rec.IsDeleted() {
			continue
		}
		if v, ok := rec.Data[field].(string); ok && v == value {
			return true, nil
		}
	}
	return false, nil
}

// List 记录调用参数并在内存中应用过滤与分页；排序由 PostgreSQL
// 集成测试覆盖，这里只验证服务层的参数校验。
func (r *fakeRecordRepository) Aggregate(ctx context.Context, tableName string, opts domain.AggregateOptions) ([]domain.AggregateRow, error) {
	r.lastAggregateOptions = &opts
	return r.aggregateRows, nil
}

func (r *fakeRecordRepository) List(ctx context.Context, tableName string, opts domain.ListOptions) ([]domain.Record, int64, error) {
	r.lastListOptions = &opts
	rows := make([]domain.Record, 0, len(r.records))
	for _, rec := range r.records {
		if opts.Deleted == "" && rec.IsDeleted() {
			continue
		}
		if opts.Deleted == "only" && !rec.IsDeleted() {
			continue
		}
		if opts.Status != nil && rec.DocStatus != *opts.Status {
			continue
		}
		match := true
		for _, filter := range opts.Filters {
			if fmt.Sprint(rec.Data[filter.Column]) != filter.Value {
				match = false
				break
			}
		}
		if match {
			rows = append(rows, *rec)
		}
	}
	total := int64(len(rows))
	if opts.Offset >= len(rows) {
		rows = nil
	} else {
		rows = rows[opts.Offset:]
	}
	if len(rows) > opts.Limit {
		rows = rows[:opts.Limit]
	}
	return rows, total, nil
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
	// 模拟元数据服务构建、并经过 PostgreSQL JSONB 往返
	// 的快照结构（JSONB 会将数组解码为 []any）。
	snapshot := map[string]any{
		"resources": []map[string]any{
			{"id": "res-uuid", "logicalId": "article", "name": "article"},
		},
		"fields": []map[string]any{
			{"id": "f1", "resourceId": "res-uuid", "logicalId": "title", "name": "title", "fieldType": "string", "required": true},
			{"id": "f2", "resourceId": "res-uuid", "logicalId": "views", "name": "views", "fieldType": "integer"},
		},
	}

	// 通过 JSON 往返以模拟 pgx 的 JSONB 解码。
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
		after  map[string]any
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
		after  map[string]any
	}{action: rec.Action, target: rec.ResourceID, after: rec.After})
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

func TestBatchActionRegistryCoversLifecycle(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	actions := svc.batchActions()
	for _, name := range []string{"submit", "cancel", "archive", "unarchive", "delete"} {
		if actions[name] == nil {
			t.Fatalf("batch action %q not registered", name)
		}
	}
	if len(actions) != 5 {
		t.Fatalf("unexpected action count %d", len(actions))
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

func TestAuditFailureAbortsLifecycle(t *testing.T) {
	auditWriter := &fakeAuditWriter{}
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository(), auditWriter)
	table := lifecycleTable()
	ctx := context.Background()
	rec := createLifecycleDoc(t, svc, table)

	auditWriter.failWith = errors.New("audit down")
	if _, err := svc.Submit(ctx, table, rec.ID, rec.Version, "admin"); err == nil {
		t.Fatal("expected submit to fail when audit is unavailable")
	}
}

// relationFixture 构建一个带 items 关系的 master 表，以及
// 该关系所指向的子表。
func relationFixture() (*domain.ResourceTable, *domain.ResourceTable) {
	child := &domain.ResourceTable{
		ResourceID: "child-res",
		TableName:  "child_t",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "vendor", ColumnName: "vendor", FieldType: "string"},
			{FieldLogicalID: "amount", ColumnName: "amount", FieldType: "decimal"},
			{FieldLogicalID: "qty", ColumnName: "qty", FieldType: "integer"},
			{FieldLogicalID: "line_total", ColumnName: "line_total", FieldType: "formula", Formula: "amount * qty"},
			{FieldLogicalID: "parent_id", ColumnName: "parent_id", FieldType: "reference", Required: true, ReferenceResourceID: "master-res"},
		},
	}
	master := &domain.ResourceTable{
		ResourceID: "master-res",
		TableName:  "master_t",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "title", ColumnName: "title", FieldType: "string"},
			{FieldLogicalID: "total", ColumnName: "total", FieldType: "formula", Formula: `sum(items, "line_total")`},
			{FieldLogicalID: "lines", ColumnName: "lines", FieldType: "formula", Formula: `count(items)`},
		},
		Relations: []domain.TableRelation{
			{ID: "rel-1", Name: "items", TargetResourceID: "child-res", ChildTableName: "child_t", OwnerField: "parent_id"},
		},
	}
	return master, child
}

func relationService(t *testing.T) (*Service, *fakeSchemaRepository, *fakeRecordRepository) {
	t.Helper()
	master, child := relationFixture()
	schemaRepo := &fakeSchemaRepository{tables: []*domain.ResourceTable{master, child}}
	recordRepo := newFakeRecordRepository()
	return NewService(schemaRepo, recordRepo), schemaRepo, recordRepo
}

func TestCreateWithChildrenAggregatesFinalRows(t *testing.T) {
	svc, _, records := relationService(t)
	master, _ := relationFixture()

	rec, err := svc.Create(context.Background(), master, domain.CreateInput{
		Actor: "alice",
		Data: map[string]any{
			"title": "PO-1",
			"items": []any{
				map[string]any{"vendor": "acme", "amount": int64(10), "qty": int64(2)},
				map[string]any{"vendor": "globex", "amount": int64(5), "qty": int64(3)},
			},
		},
	})
	if err != nil {
		t.Fatalf("create master-with-children: %v", err)
	}
	if total, ok := rec.Data["total"].(formula.DecimalValue); !ok || total.Cmp(decimal.New(35, 0)) != 0 {
		t.Fatalf("expected total 35 (line totals 20+15), got %#v", rec.Data["total"])
	}
	if count, ok := rec.Data["lines"].(formula.IntValue); !ok || int64(count) != 2 {
		t.Fatalf("expected 2 lines, got %#v", rec.Data["lines"])
	}
	children, err := records.ListByOwner(context.Background(), "child_t", "parent_id", rec.ID)
	if err != nil {
		t.Fatalf("list children: %v", err)
	}
	if len(children) != 2 {
		t.Fatalf("expected 2 child rows, got %d", len(children))
	}
	for _, child := range children {
		if got := child.Data["parent_id"]; got != rec.ID {
			t.Fatalf("expected child owner %q, got %v", rec.ID, got)
		}
	}
}

func TestCreateWithChildrenRollsBackOnInvalidRow(t *testing.T) {
	svc, _, records := relationService(t)
	master, _ := relationFixture()

	_, err := svc.Create(context.Background(), master, domain.CreateInput{
		Actor: "alice",
		Data: map[string]any{
			"title": "PO-2",
			"items": []any{
				map[string]any{"vendor": "acme", "amount": int64(10), "qty": int64(2)},
				map[string]any{"vendor": "broken", "amount": "not-a-number", "qty": int64(1)},
			},
		},
	})
	if err == nil {
		t.Fatal("expected invalid child row to fail the create")
	}
	if n := records.Count(); n != 0 {
		t.Fatalf("expected rollback to leave no records, got %d", n)
	}
}

func TestUpdateReplacesChildren(t *testing.T) {
	svc, _, records := relationService(t)
	master, _ := relationFixture()

	created, err := svc.Create(context.Background(), master, domain.CreateInput{
		Actor: "alice",
		Data: map[string]any{
			"title": "PO-3",
			"items": []any{
				map[string]any{"vendor": "acme", "amount": int64(10), "qty": int64(1)},
				map[string]any{"vendor": "globex", "amount": int64(20), "qty": int64(1)},
			},
		},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	rows, _ := records.ListByOwner(context.Background(), "child_t", "parent_id", created.ID)
	if len(rows) != 2 {
		t.Fatalf("expected 2 child rows, got %d", len(rows))
	}
	kept := rows[0].ID

	updated, err := svc.Update(context.Background(), master, domain.UpdateInput{
		ID: created.ID, Version: created.Version, Actor: "alice",
		Data: map[string]any{
			"items": []any{
				map[string]any{"id": kept, "vendor": "acme", "amount": int64(7), "qty": int64(1)},
				map[string]any{"vendor": "initech", "amount": int64(3), "qty": int64(1)},
			},
		},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	live, _ := records.ListByOwner(context.Background(), "child_t", "parent_id", created.ID)
	if len(live) != 2 {
		t.Fatalf("expected 2 live child rows after replace, got %d", len(live))
	}
	if total, ok := updated.Data["total"].(formula.DecimalValue); !ok || total.Cmp(decimal.New(10, 0)) != 0 {
		t.Fatalf("expected total 10 after replace, got %#v", updated.Data["total"])
	}
	// 原来的第二行已被替换，必须被软删除。
	deleted := records.Get(rows[1].ID)
	if deleted != nil && deleted.DeletedAt == nil {
		t.Fatal("expected the replaced child to be soft-deleted")
	}
}

func TestChildWriteRefreshesParentAggregates(t *testing.T) {
	svc, _, _ := relationService(t)
	master, child := relationFixture()
	ctx := context.Background()

	created, err := svc.Create(ctx, master, domain.CreateInput{
		Actor: "alice",
		Data: map[string]any{
			"title": "PO-AGG",
			"items": []any{map[string]any{"vendor": "acme", "amount": int64(10), "qty": int64(1)}},
		},
	})
	if err != nil {
		t.Fatalf("create master: %v", err)
	}
	assertTotal := func(want int64) {
		t.Helper()
		got, err := svc.Get(ctx, master, created.ID)
		if err != nil {
			t.Fatalf("get master: %v", err)
		}
		total, ok := got.Data["total"].(formula.DecimalValue)
		if !ok || total.Cmp(decimal.New(want, 0)) != 0 {
			t.Fatalf("expected total %d, got %v (ok=%v)", want, got.Data["total"], ok)
		}
	}
	assertTotal(10)

	row, err := svc.Create(ctx, child, domain.CreateInput{
		Actor: "alice",
		Data: map[string]any{
			"vendor": "globex", "amount": int64(5), "qty": int64(1), "parent_id": created.ID,
		},
	})
	if err != nil {
		t.Fatalf("create child row: %v", err)
	}
	assertTotal(15)

	updated, err := svc.Update(ctx, child, domain.UpdateInput{
		ID: row.ID, Version: row.Version, Actor: "alice",
		Data: map[string]any{"amount": int64(7), "qty": int64(2)},
	})
	if err != nil {
		t.Fatalf("update child row: %v", err)
	}
	assertTotal(24)

	if err := svc.Delete(ctx, child, updated.ID, "alice"); err != nil {
		t.Fatalf("delete child row: %v", err)
	}
	assertTotal(10)
}

func TestDeleteMasterWithChildrenRejected(t *testing.T) {
	svc, _, records := relationService(t)
	master, _ := relationFixture()

	created, err := svc.Create(context.Background(), master, domain.CreateInput{
		Actor: "alice",
		Data: map[string]any{
			"title": "PO-4",
			"items": []any{map[string]any{"vendor": "acme", "amount": int64(1), "qty": int64(1)}},
		},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.Delete(context.Background(), master, created.ID, "alice"); !errors.Is(err, ErrHasChildren) {
		t.Fatalf("expected ErrHasChildren, got %v", err)
	}

	if _, err := svc.Update(context.Background(), master, domain.UpdateInput{
		ID: created.ID, Version: created.Version, Actor: "alice",
		Data: map[string]any{"items": []any{}},
	}); err != nil {
		t.Fatalf("clear children: %v", err)
	}
	if err := svc.Delete(context.Background(), master, created.ID, "alice"); err != nil {
		t.Fatalf("delete after clearing children: %v", err)
	}
	_ = records
}

func TestReferenceFieldRejectsMissingTarget(t *testing.T) {
	master, _ := relationFixture()
	customer := &domain.ResourceTable{
		ResourceID: "customer-res", TableName: "customer_t",
		Columns: []domain.ColumnMapping{{FieldLogicalID: "name", ColumnName: "name", FieldType: "string"}},
	}
	master.Columns = append(master.Columns,
		domain.ColumnMapping{FieldLogicalID: "customer", ColumnName: "customer", FieldType: "reference", ReferenceResourceID: "customer-res"})
	schemaRepo := &fakeSchemaRepository{tables: []*domain.ResourceTable{master, customer}}
	records := newFakeRecordRepository()
	svc := NewService(schemaRepo, records)

	_, err := svc.Create(context.Background(), master, domain.CreateInput{
		Actor: "alice",
		Data:  map[string]any{"title": "PO-5", "customer": "missing-id"},
	})
	if !errors.Is(err, ErrReferenceMissing) {
		t.Fatalf("expected ErrReferenceMissing, got %v", err)
	}

	cust := &domain.Record{ID: "cust-1", ResourceID: "customer-res", Version: 1,
		Data: map[string]any{"name": "Acme"}, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := records.Create(context.Background(), "customer_t", cust); err != nil {
		t.Fatalf("seed customer: %v", err)
	}
	if _, err := svc.Create(context.Background(), master, domain.CreateInput{
		Actor: "alice",
		Data:  map[string]any{"title": "PO-6", "customer": "cust-1"},
	}); err != nil {
		t.Fatalf("create with live reference: %v", err)
	}
}

func TestCreateAppliesFieldDefaults(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "title", ColumnName: "title", FieldType: "string", Required: true},
			{FieldLogicalID: "qty", ColumnName: "qty", FieldType: "integer", Required: true, DefaultValue: "5"},
			{FieldLogicalID: "tax_rate", ColumnName: "tax_rate", FieldType: "decimal", Required: true, DefaultValue: "0.13"},
			{FieldLogicalID: "active", ColumnName: "active", FieldType: "boolean", DefaultValue: "true"},
		},
	}
	rec, err := svc.Create(context.Background(), table, domain.CreateInput{
		Actor: "alice",
		Data:  map[string]any{"title": "PO-1"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if rec.Data["qty"] != int64(5) {
		t.Fatalf("qty default = %#v", rec.Data["qty"])
	}
	if rec.Data["tax_rate"] != "0.13" {
		t.Fatalf("tax_rate default = %#v", rec.Data["tax_rate"])
	}
	if rec.Data["active"] != true {
		t.Fatalf("active default = %#v", rec.Data["active"])
	}

	bad := &domain.ResourceTable{
		ResourceID: "res-2",
		TableName:  "t2",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "rate", ColumnName: "rate", FieldType: "decimal", DefaultValue: "not-a-number"},
		},
	}
	if _, err := svc.Create(context.Background(), bad, domain.CreateInput{Actor: "alice", Data: map[string]any{}}); !errors.Is(err, ErrInvalidFieldValue) {
		t.Fatalf("expected ErrInvalidFieldValue, got %v", err)
	}
}

func listSchema() *fakeSchemaRepository {
	return &fakeSchemaRepository{tables: []*domain.ResourceTable{{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "title", ColumnName: "title", FieldType: "string"},
		},
	}}}
}

func TestListAppliesDefaultsAndClampsLimit(t *testing.T) {
	recordRepo := newFakeRecordRepository()
	svc := NewService(listSchema(), recordRepo)
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns:    []domain.ColumnMapping{{FieldLogicalID: "title", ColumnName: "title"}},
	}

	result, err := svc.List(context.Background(), table, domain.ListQuery{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if result.Items == nil {
		t.Fatal("expected empty slice, not nil")
	}
	if recordRepo.lastListOptions == nil {
		t.Fatal("repository not called")
	}
	if got := recordRepo.lastListOptions.Limit; got != DefaultListLimit {
		t.Fatalf("limit = %d, want %d", got, DefaultListLimit)
	}
	if got := recordRepo.lastListOptions.Sort; got != "created_at" || !recordRepo.lastListOptions.Desc {
		t.Fatalf("sort = %q desc=%v, want -created_at", got, recordRepo.lastListOptions.Desc)
	}

	if _, err := svc.List(context.Background(), table, domain.ListQuery{Limit: 500, Offset: 10}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if got := recordRepo.lastListOptions.Limit; got != MaxListLimit {
		t.Fatalf("limit = %d, want %d", got, MaxListLimit)
	}
	if got := recordRepo.lastListOptions.Offset; got != 10 {
		t.Fatalf("offset = %d, want 10", got)
	}
}

func TestListRejectsBadParameters(t *testing.T) {
	svc := NewService(listSchema(), newFakeRecordRepository())
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns:    []domain.ColumnMapping{{FieldLogicalID: "title", ColumnName: "title"}},
	}
	status := 9
	cases := []struct {
		name  string
		query domain.ListQuery
		want  error
	}{
		{"negative offset", domain.ListQuery{Offset: -1}, ErrInvalidQuery},
		{"unknown sort", domain.ListQuery{Sort: "password"}, ErrInvalidQuery},
		{"bad deleted", domain.ListQuery{Deleted: "yes"}, ErrInvalidQuery},
		{"bad status", domain.ListQuery{Status: &status}, ErrInvalidQuery},
		{"unknown filter", domain.ListQuery{Filters: map[string]string{"nope": "x"}}, ErrUnknownField},
	}
	for _, tc := range cases {
		if _, err := svc.List(context.Background(), table, tc.query); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestListMapsFiltersAndDeletedScope(t *testing.T) {
	recordRepo := newFakeRecordRepository()
	svc := NewService(listSchema(), recordRepo)
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns:    []domain.ColumnMapping{{FieldLogicalID: "title", ColumnName: "title"}},
	}

	live, _ := svc.Create(context.Background(), table, domain.CreateInput{Actor: "alice", Data: map[string]any{"title": "live"}})
	deleted, _ := svc.Create(context.Background(), table, domain.CreateInput{Actor: "alice", Data: map[string]any{"title": "archived-me"}})
	if err := svc.Delete(context.Background(), table, deleted.ID, "alice"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	got, err := svc.List(context.Background(), table, domain.ListQuery{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got.Items) != 1 || got.Items[0].ID != live.ID {
		t.Fatalf("default list = %+v, want only live record", got.Items)
	}

	only, err := svc.List(context.Background(), table, domain.ListQuery{Deleted: "only"})
	if err != nil {
		t.Fatalf("list deleted: %v", err)
	}
	if len(only.Items) != 1 || only.Items[0].ID != deleted.ID {
		t.Fatalf("deleted list = %+v, want only deleted record", only.Items)
	}

	filtered, err := svc.List(context.Background(), table, domain.ListQuery{Filters: map[string]string{"title": "live"}})
	if err != nil {
		t.Fatalf("list filtered: %v", err)
	}
	if len(filtered.Items) != 1 || filtered.Items[0].ID != live.ID {
		t.Fatalf("filtered list = %+v, want live record", filtered.Items)
	}
	if len(recordRepo.lastListOptions.Filters) != 1 || recordRepo.lastListOptions.Filters[0].Column != "title" {
		t.Fatalf("filters = %+v, want mapped physical column", recordRepo.lastListOptions.Filters)
	}
}

func TestRestoreSoftDeletedDocument(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := lifecycleTable()
	rec := createLifecycleDoc(t, svc, table)
	ctx := context.Background()
	originalVersion := rec.Version

	if err := svc.Delete(ctx, table, rec.ID, "admin"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.Get(ctx, table, rec.ID); !errors.Is(err, ErrRecordNotFound) {
		t.Fatalf("expected deleted record to be hidden, got %v", err)
	}

	restored, err := svc.Restore(ctx, table, rec.ID, originalVersion+1, "admin")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.Version != originalVersion+2 {
		t.Fatalf("expected restored version %d, got %d", originalVersion+2, restored.Version)
	}
	if restored.DeletedAt != nil {
		t.Fatalf("expected deleted_at cleared, got %v", restored.DeletedAt)
	}
	if got, err := svc.Get(ctx, table, rec.ID); err != nil || got.ID != rec.ID {
		t.Fatalf("expected restored record visible, id=%v err=%v", got, err)
	}
}

func TestRestoreRejectsLiveDocument(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := lifecycleTable()
	rec := createLifecycleDoc(t, svc, table)

	if _, err := svc.Restore(context.Background(), table, rec.ID, rec.Version, "admin"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState, got %v", err)
	}
}

func TestRestoreRejectsVersionConflict(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := lifecycleTable()
	rec := createLifecycleDoc(t, svc, table)
	ctx := context.Background()
	originalVersion := rec.Version
	if err := svc.Delete(ctx, table, rec.ID, "admin"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if _, err := svc.Restore(ctx, table, rec.ID, originalVersion, "admin"); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict, got %v", err)
	}
}

func TestRestoreRequiresActor(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := lifecycleTable()
	rec := createLifecycleDoc(t, svc, table)
	ctx := context.Background()
	if err := svc.Delete(ctx, table, rec.ID, "admin"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if _, err := svc.Restore(ctx, table, rec.ID, rec.Version, "  "); !errors.Is(err, ErrActorRequired) {
		t.Fatalf("expected ErrActorRequired, got %v", err)
	}
}

func TestAggregateValidatesAndMapsFields(t *testing.T) {
	recordRepo := newFakeRecordRepository()
	recordRepo.aggregateRows = []domain.AggregateRow{{Value: "42"}}
	svc := NewService(listSchema(), recordRepo)
	table := &domain.ResourceTable{
		TableName: "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "amount", ColumnName: "amount", FieldType: "decimal"},
			{FieldLogicalID: "title", ColumnName: "title", FieldType: "string"},
		},
	}

	result, err := svc.Aggregate(context.Background(), table, domain.AggregateQuery{
		Agg: "sum", Field: "amount", Filters: map[string]string{"title": "x"},
	})
	if err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	if len(result.Rows) != 1 || result.Rows[0].Value != "42" || result.Agg != "sum" || result.Field != "amount" {
		t.Fatalf("unexpected result: %+v", result)
	}
	opts := recordRepo.lastAggregateOptions
	if opts == nil || opts.Column != "amount" || len(opts.Filters) != 1 || opts.Filters[0].Column != "title" {
		t.Fatalf("unexpected options: %+v", opts)
	}

	if _, err := svc.Aggregate(context.Background(), table, domain.AggregateQuery{Agg: "count"}); err != nil {
		t.Fatalf("count should not require a field: %v", err)
	}
	if opts := recordRepo.lastAggregateOptions; opts.Column != "" {
		t.Fatalf("count column = %q, want empty", opts.Column)
	}

	rejected := []domain.AggregateQuery{
		{Agg: "median", Field: "amount"},
		{Agg: "sum"},
		{Agg: "sum", Field: "missing"},
		{Agg: "sum", Field: "title"},
		{Agg: "sum", Field: "amount", Deleted: "bogus"},
		{Agg: "sum", Field: "amount", GroupBy: "missing"},
		{Agg: "sum", Field: "amount", Status: intPtr(9)},
	}
	for _, query := range rejected {
		if _, err := svc.Aggregate(context.Background(), table, query); err == nil {
			t.Fatalf("expected rejection for %+v", query)
		}
	}
}

func intPtr(v int) *int { return &v }

func TestFieldDefaultSemantics(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "title", ColumnName: "title", FieldType: "string", Required: true, DefaultValue: "untitled"},
			{FieldLogicalID: "qty", ColumnName: "qty", FieldType: "integer", DefaultValue: "5"},
			{FieldLogicalID: "rate", ColumnName: "rate", FieldType: "decimal", DefaultValue: "0.13"},
			{FieldLogicalID: "active", ColumnName: "active", FieldType: "boolean", DefaultValue: "true"},
			{FieldLogicalID: "total", ColumnName: "total", FieldType: "integer", Formula: "qty * 2", DefaultValue: "999"},
		},
	}
	ctx := context.Background()

	explicit, err := svc.Create(ctx, table, domain.CreateInput{Data: map[string]any{"qty": int64(9)}, Actor: "admin"})
	if err != nil {
		t.Fatalf("create explicit: %v", err)
	}
	if explicit.Data["qty"] != int64(9) {
		t.Fatalf("explicit qty = %#v", explicit.Data["qty"])
	}
	if explicit.Data["title"] != "untitled" || explicit.Data["active"] != true || explicit.Data["rate"] != "0.13" {
		t.Fatalf("defaults not applied: %+v", explicit.Data)
	}
	if total, ok := explicit.Data["total"].(formula.DecimalValue); !ok || total.Cmp(decimal.New(18, 0)) != 0 {
		t.Fatalf("formula must win over default: %#v", explicit.Data["total"])
	}

	nullValue, err := svc.Create(ctx, table, domain.CreateInput{Data: map[string]any{"qty": nil}, Actor: "admin"})
	if err != nil {
		t.Fatalf("create null: %v", err)
	}
	if nullValue.Data["qty"] != int64(5) {
		t.Fatalf("null qty should fall back to default: %#v", nullValue.Data["qty"])
	}

	requiredDefault, err := svc.Create(ctx, table, domain.CreateInput{Data: map[string]any{}, Actor: "admin"})
	if err != nil || requiredDefault.Data["title"] != "untitled" {
		t.Fatalf("required default create: rec=%+v err=%v", requiredDefault, err)
	}

	updated, err := svc.Update(ctx, table, domain.UpdateInput{
		ID:      explicit.ID,
		Data:    map[string]any{"qty": nil},
		Version: explicit.Version,
		Actor:   "admin",
	})
	if err != nil {
		t.Fatalf("update null: %v", err)
	}
	if updated.Data["qty"] != int64(5) {
		t.Fatalf("update null qty should reset to default: %#v", updated.Data["qty"])
	}

	kept, err := svc.Update(ctx, table, domain.UpdateInput{
		ID:      explicit.ID,
		Data:    map[string]any{"qty": int64(7)},
		Version: updated.Version,
		Actor:   "admin",
	})
	if err != nil {
		t.Fatalf("update explicit: %v", err)
	}
	if kept.Data["qty"] != int64(7) {
		t.Fatalf("explicit update qty = %#v", kept.Data["qty"])
	}
	omitted, err := svc.Update(ctx, table, domain.UpdateInput{ID: explicit.ID, Data: map[string]any{}, Version: kept.Version, Actor: "admin"})
	if err != nil {
		t.Fatalf("update omit: %v", err)
	}
	if omitted.Data["qty"] != int64(7) {
		t.Fatalf("omitted update must preserve qty: %#v", omitted.Data["qty"])
	}
}

func TestCreateEvaluatesDateTimeFormula(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "start", ColumnName: "start", FieldType: "datetime"},
			{FieldLogicalID: "due", ColumnName: "due", FieldType: "datetime", Formula: `date_add(start, 2, "day")`},
		},
	}
	rec, err := svc.Create(context.Background(), table, domain.CreateInput{
		Data:  map[string]any{"start": "2026-01-30T10:00:00Z"},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	due, ok := rec.Data["due"].(formula.DateTimeValue)
	if !ok {
		t.Fatalf("due type = %T", rec.Data["due"])
	}
	want := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	if !due.Equal(want) {
		t.Fatalf("due = %v, want %v", due, want)
	}
}

type fakeIndexer struct {
	indexed []string
	removed []string
}

func (f *fakeIndexer) IndexDocument(_ context.Context, _ *domain.ResourceTable, rec *domain.Record) error {
	f.indexed = append(f.indexed, rec.ID)
	return nil
}

func (f *fakeIndexer) RemoveDocument(_ context.Context, _, documentID string) error {
	f.removed = append(f.removed, documentID)
	return nil
}

func TestCreateIndexesRecordForKnowledge(t *testing.T) {
	svc := NewService(&fakeSchemaRepository{}, newFakeRecordRepository())
	indexer := &fakeIndexer{}
	svc.SetKnowledgeIndexer(indexer)
	table := &domain.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t1",
		Columns: []domain.ColumnMapping{
			{FieldLogicalID: "title", ColumnName: "title", FieldType: "string"},
		},
	}
	rec, err := svc.Create(context.Background(), table, domain.CreateInput{
		Data:  map[string]any{"title": "打印机"},
		Actor: "admin",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(indexer.indexed) != 1 || indexer.indexed[0] != rec.ID {
		t.Fatalf("expected record indexed, got %+v", indexer.indexed)
	}
}
