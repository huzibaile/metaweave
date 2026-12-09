package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "metaweave/internal/domain/document"
	"metaweave/internal/platform/dbtx"
)

// RecordRepository implements domain.RecordRepository with PostgreSQL.
type RecordRepository struct {
	pool *pgxpool.Pool
}

// NewRecordRepository returns a new record repository.
func NewRecordRepository(pool *pgxpool.Pool) *RecordRepository {
	return &RecordRepository{pool: pool}
}

// Create inserts a new business record.
func (r *RecordRepository) Create(ctx context.Context, tableName string, record *domain.Record) error {
	dataJSON, err := json.Marshal(record.Data)
	if err != nil {
		return fmt.Errorf("marshal data: %w", err)
	}
	_, err = dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`INSERT INTO "%s" (id, resource_id, data, version, created_at, updated_at, created_by, updated_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, tableName),
		record.ID, record.ResourceID, dataJSON, record.Version, record.CreatedAt, record.UpdatedAt, record.CreatedBy, record.UpdatedBy,
	)
	if err != nil {
		return fmt.Errorf("create record: %w", err)
	}
	return nil
}

// GetByID retrieves a record by ID.
func (r *RecordRepository) GetByID(ctx context.Context, tableName, id string) (*domain.Record, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx,
		fmt.Sprintf(`SELECT id, resource_id, data, version, created_at, updated_at, created_by, updated_by FROM "%s" WHERE id=$1`, tableName),
		id,
	)
	var rec domain.Record
	var dataJSON []byte
	if err := row.Scan(&rec.ID, &rec.ResourceID, &dataJSON, &rec.Version, &rec.CreatedAt, &rec.UpdatedAt, &rec.CreatedBy, &rec.UpdatedBy); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrRecordNotFound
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

// Update updates an existing record with optimistic locking.
func (r *RecordRepository) Update(ctx context.Context, tableName string, record *domain.Record) error {
	dataJSON, err := json.Marshal(record.Data)
	if err != nil {
		return fmt.Errorf("marshal data: %w", err)
	}
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`UPDATE "%s" SET data=$1, version=$2, updated_at=$3, updated_by=$4 WHERE id=$5 AND version=$6`, tableName),
		dataJSON, record.Version, record.UpdatedAt, record.UpdatedBy, record.ID, record.Version-1,
	)
	if err != nil {
		return fmt.Errorf("update record: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return domain.ErrVersionConflict
	}
	return nil
}

// Delete removes a record.
func (r *RecordRepository) Delete(ctx context.Context, tableName, id string) error {
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`DELETE FROM "%s" WHERE id=$1`, tableName),
		id,
	)
	if err != nil {
		return fmt.Errorf("delete record: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return domain.ErrRecordNotFound
	}
	return nil
}
