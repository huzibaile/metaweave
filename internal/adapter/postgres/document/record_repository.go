// Package document implements the PostgreSQL document record and schema repositories.
package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "metaweave/internal/domain/document"
	"metaweave/internal/platform/dbtx"
)

const recordColumns = `id, resource_id, data, version, docstatus, archived_at, deleted_at, created_at, updated_at, created_by, updated_by`

// RecordRepository implements domain.RecordRepository with PostgreSQL.
type RecordRepository struct {
	pool *pgxpool.Pool
}

// NewRecordRepository returns a new record repository.
func NewRecordRepository(pool *pgxpool.Pool) *RecordRepository {
	return &RecordRepository{pool: pool}
}

// RunInTx runs fn inside a database transaction.
func (r *RecordRepository) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTx(ctx, r.pool, fn)
}

// Create inserts a new business record in draft status.
func (r *RecordRepository) Create(ctx context.Context, tableName string, record *domain.Record) error {
	dataJSON, err := json.Marshal(record.Data)
	if err != nil {
		return fmt.Errorf("marshal data: %w", err)
	}
	_, err = dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`INSERT INTO %s (id, resource_id, data, version, docstatus, created_at, updated_at, created_by, updated_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, pgx.Identifier{tableName}.Sanitize()),
		record.ID, record.ResourceID, dataJSON, record.Version, domain.DocStatusDraft, record.CreatedAt, record.UpdatedAt, record.CreatedBy, record.UpdatedBy,
	)
	if err != nil {
		return fmt.Errorf("create record: %w", err)
	}
	return nil
}

// GetByID retrieves a live record by ID. Soft-deleted records are hidden.
func (r *RecordRepository) GetByID(ctx context.Context, tableName, id string) (*domain.Record, error) {
	rec, err := r.getRecord(ctx, tableName, id, false)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, domain.ErrRecordNotFound
	}
	return rec, nil
}

func (r *RecordRepository) getRecord(ctx context.Context, tableName, id string, includeDeleted bool) (*domain.Record, error) {
	query := fmt.Sprintf(`SELECT %s FROM %s WHERE id=$1`, recordColumns, pgx.Identifier{tableName}.Sanitize())
	if !includeDeleted {
		query += ` AND deleted_at IS NULL`
	}
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, id)
	var rec domain.Record
	var dataJSON []byte
	if err := row.Scan(&rec.ID, &rec.ResourceID, &dataJSON, &rec.Version, &rec.DocStatus, &rec.ArchivedAt, &rec.DeletedAt,
		&rec.CreatedAt, &rec.UpdatedAt, &rec.CreatedBy, &rec.UpdatedBy); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get record: %w", err)
	}
	data, err := unmarshalData(dataJSON)
	if err != nil {
		return nil, fmt.Errorf("unmarshal data: %w", err)
	}
	rec.Data = data
	return &rec, nil
}

func unmarshalData(dataJSON []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(dataJSON))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = normalizeJSONValue(v)
	}
	return out, nil
}

func normalizeJSONValue(v any) any {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	default:
		return v
	}
}

// Update updates a draft record with optimistic locking.
func (r *RecordRepository) Update(ctx context.Context, tableName string, record *domain.Record) error {
	dataJSON, err := json.Marshal(record.Data)
	if err != nil {
		return fmt.Errorf("marshal data: %w", err)
	}
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`UPDATE %s SET data=$1, version=$2, updated_at=$3, updated_by=$4 WHERE id=$5 AND version=$6 AND docstatus=$7 AND deleted_at IS NULL AND archived_at IS NULL`, pgx.Identifier{tableName}.Sanitize()),
		dataJSON, record.Version, record.UpdatedAt, record.UpdatedBy, record.ID, record.Version-1, domain.DocStatusDraft,
	)
	if err != nil {
		return fmt.Errorf("update record: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return r.classifyConflict(ctx, tableName, record.ID, record.Version-1)
	}
	return nil
}

// SoftDelete marks a record deleted. Only drafts and cancelled documents that
// are not archived can be deleted.
func (r *RecordRepository) SoftDelete(ctx context.Context, tableName, id, actor string, at time.Time) error {
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`UPDATE %s SET deleted_at=$1, version=version+1, updated_at=$1, updated_by=$2 WHERE id=$3 AND deleted_at IS NULL AND archived_at IS NULL AND docstatus IN ($4,$5)`, pgx.Identifier{tableName}.Sanitize()),
		at, actor, id, domain.DocStatusDraft, domain.DocStatusCancelled,
	)
	if err != nil {
		return fmt.Errorf("delete record: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return r.classifyConflict(ctx, tableName, id, -1)
	}
	return nil
}

// SetDocStatus applies a lifecycle transition guarded by status and version.
func (r *RecordRepository) SetDocStatus(ctx context.Context, tableName, id string, from, to int, version int64, actor string, at time.Time) error {
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`UPDATE %s SET docstatus=$1, version=version+1, updated_at=$2, updated_by=$3 WHERE id=$4 AND docstatus=$5 AND version=$6 AND deleted_at IS NULL AND archived_at IS NULL`, pgx.Identifier{tableName}.Sanitize()),
		to, at, actor, id, from, version,
	)
	if err != nil {
		return fmt.Errorf("set docstatus: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return r.classifyConflict(ctx, tableName, id, version)
	}
	return nil
}

// SetArchived archives or unarchives a record guarded by version.
func (r *RecordRepository) SetArchived(ctx context.Context, tableName, id string, archived bool, version int64, actor string, at time.Time) error {
	var archivedAt any
	if archived {
		archivedAt = at
	}
	guard := "archived_at IS NULL"
	if !archived {
		guard = "archived_at IS NOT NULL"
	}
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`UPDATE %s SET archived_at=$1, version=version+1, updated_at=$2, updated_by=$3 WHERE id=$4 AND version=$5 AND deleted_at IS NULL AND %s`, pgx.Identifier{tableName}.Sanitize(), guard),
		archivedAt, at, actor, id, version,
	)
	if err != nil {
		return fmt.Errorf("set archived: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return r.classifyArchiveConflict(ctx, tableName, id, version, archived)
	}
	return nil
}

// classifyConflict maps a failed guarded write to the most precise domain error.
func (r *RecordRepository) classifyConflict(ctx context.Context, tableName, id string, expectedVersion int64) error {
	rec, err := r.getRecord(ctx, tableName, id, true)
	if err != nil {
		return err
	}
	if rec == nil || rec.IsDeleted() {
		return domain.ErrRecordNotFound
	}
	if expectedVersion >= 0 && rec.Version != expectedVersion {
		return domain.ErrVersionConflict
	}
	if rec.IsArchived() {
		return domain.ErrArchived
	}
	return domain.ErrInvalidState
}

func (r *RecordRepository) classifyArchiveConflict(ctx context.Context, tableName, id string, expectedVersion int64, archived bool) error {
	rec, err := r.getRecord(ctx, tableName, id, true)
	if err != nil {
		return err
	}
	if rec == nil || rec.IsDeleted() {
		return domain.ErrRecordNotFound
	}
	if rec.Version != expectedVersion {
		return domain.ErrVersionConflict
	}
	if archived && rec.IsArchived() {
		return domain.ErrArchived
	}
	return domain.ErrInvalidState
}

// ListByOwner returns live records whose owner reference column matches
// ownerID, oldest first.
func (r *RecordRepository) ListByOwner(ctx context.Context, tableName, ownerField, ownerID string) ([]domain.Record, error) {
	query := fmt.Sprintf(`SELECT %s FROM %s WHERE data->>$1 = $2 AND deleted_at IS NULL ORDER BY created_at, id`,
		recordColumns, pgx.Identifier{tableName}.Sanitize())
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, ownerField, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list by owner: %w", err)
	}
	defer rows.Close()
	var records []domain.Record
	for rows.Next() {
		var rec domain.Record
		var dataJSON []byte
		if err := rows.Scan(&rec.ID, &rec.ResourceID, &dataJSON, &rec.Version, &rec.DocStatus, &rec.ArchivedAt, &rec.DeletedAt,
			&rec.CreatedAt, &rec.UpdatedAt, &rec.CreatedBy, &rec.UpdatedBy); err != nil {
			return nil, fmt.Errorf("scan owner record: %w", err)
		}
		data, err := unmarshalData(dataJSON)
		if err != nil {
			return nil, fmt.Errorf("unmarshal owner data: %w", err)
		}
		rec.Data = data
		records = append(records, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate owner records: %w", err)
	}
	return records, nil
}

// ExistsReference reports whether any live record has value in the given
// JSONB field.
func (r *RecordRepository) ExistsReference(ctx context.Context, tableName, field, value string) (bool, error) {
	query := fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s WHERE data->>$1 = $2 AND deleted_at IS NULL)`,
		pgx.Identifier{tableName}.Sanitize())
	var exists bool
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx, query, field, value).Scan(&exists); err != nil {
		return false, fmt.Errorf("exists reference: %w", err)
	}
	return exists, nil
}
