package document

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "metaweave/internal/domain/document"
	"metaweave/internal/platform/dbtx"
)

// SchemaRepository implements domain.SchemaRepository with PostgreSQL.
type SchemaRepository struct {
	pool *pgxpool.Pool
}

// NewSchemaRepository returns a new schema repository.
func NewSchemaRepository(pool *pgxpool.Pool) *SchemaRepository {
	return &SchemaRepository{pool: pool}
}

// GetTable returns the resource table for a given resource and revision.
func (r *SchemaRepository) GetTable(ctx context.Context, resourceID, revisionID string) (*domain.ResourceTable, error) {
	var (
		row domainTableRow
		err error
	)
	if revisionID == "" {
		err = dbtx.From(ctx, r.pool).QueryRow(ctx,
			`SELECT id, resource_id, table_name, revision_id, created_at FROM mw_resource_table WHERE resource_id=$1::uuid ORDER BY created_at DESC, id DESC LIMIT 1`,
			resourceID,
		).Scan(&row.ID, &row.ResourceID, &row.TableName, &row.RevisionID, &row.CreatedAt)
	} else {
		err = dbtx.From(ctx, r.pool).QueryRow(ctx,
			`SELECT id, resource_id, table_name, revision_id, created_at FROM mw_resource_table WHERE resource_id=$1::uuid AND revision_id=$2::uuid`,
			resourceID, revisionID,
		).Scan(&row.ID, &row.ResourceID, &row.TableName, &row.RevisionID, &row.CreatedAt)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get resource table: %w", err)
	}
	t := domain.ResourceTable{
		ID:         row.ID,
		ResourceID: row.ResourceID,
		TableName:  row.TableName,
		RevisionID: row.RevisionID,
		CreatedAt:  row.CreatedAt,
	}
	cols, err := r.ListColumns(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("list columns: %w", err)
	}
	for _, c := range cols {
		t.Columns = append(t.Columns, domain.ColumnMapping{
			FieldLogicalID: c.FieldLogicalID,
			ColumnName:     c.ColumnName,
			FieldType:      c.ColumnType,
			Formula:        c.Formula,
			Required:       c.Required,
		})
	}
	return &t, nil
}

// CreateTable persists a resource table mapping.
func (r *SchemaRepository) CreateTable(ctx context.Context, table *domain.ResourceTable) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_resource_table (id, resource_id, table_name, revision_id, created_at) VALUES ($1::uuid,$2::uuid,$3,$4::uuid,$5)`,
		table.ID, table.ResourceID, table.TableName, table.RevisionID, table.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("create resource table: %w", err)
	}
	return nil
}

// CreateColumn persists a table column mapping.
func (r *SchemaRepository) CreateColumn(ctx context.Context, column *domain.TableColumn) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_table_column (id, resource_table_id, field_id, field_logical_id, column_name, column_type, formula, required, created_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9)`,
		column.ID, column.ResourceTableID, column.FieldID, column.FieldLogicalID, column.ColumnName, column.ColumnType, column.Formula, column.Required, column.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("create table column: %w", err)
	}
	return nil
}

// ListColumns returns columns for a resource table.
func (r *SchemaRepository) ListColumns(ctx context.Context, resourceTableID string) ([]domain.TableColumn, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, resource_table_id, field_id, field_logical_id, column_name, column_type, formula, required, created_at FROM mw_table_column WHERE resource_table_id=$1::uuid ORDER BY created_at`,
		resourceTableID,
	)
	if err != nil {
		return nil, fmt.Errorf("list columns: %w", err)
	}
	defer rows.Close()

	var cols []domain.TableColumn
	for rows.Next() {
		var c domain.TableColumn
		if err := rows.Scan(&c.ID, &c.ResourceTableID, &c.FieldID, &c.FieldLogicalID, &c.ColumnName, &c.ColumnType, &c.Formula, &c.Required, &c.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan column: %w", err)
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate columns: %w", err)
	}
	return cols, nil
}

// domainTableRow is a helper for scanning mw_resource_table rows.
type domainTableRow struct {
	ID         string
	ResourceID string
	TableName  string
	RevisionID string
	CreatedAt  time.Time
}
