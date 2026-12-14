package document

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/document"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

// SchemaRepository 使用 PostgreSQL 实现 domain.SchemaRepository。
type SchemaRepository struct {
	pool *pgxpool.Pool
}

// NewSchemaRepository 返回一个新的 schema 仓储。
func NewSchemaRepository(pool *pgxpool.Pool) *SchemaRepository {
	return &SchemaRepository{pool: pool}
}

// GetTable 返回给定资源与修订版本对应的资源表。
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
	if err := r.fillColumns(ctx, &t); err != nil {
		return nil, err
	}
	if err := r.fillRelations(ctx, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// fillColumns 把物理列装载为列映射。
func (r *SchemaRepository) fillColumns(ctx context.Context, t *domain.ResourceTable) error {
	cols, err := r.ListColumns(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("list columns: %w", err)
	}
	for _, c := range cols {
		t.Columns = append(t.Columns, domain.ColumnMapping{
			FieldLogicalID:      c.FieldLogicalID,
			ColumnName:          c.ColumnName,
			FieldType:           c.ColumnType,
			Formula:             c.Formula,
			Required:            c.Required,
			DefaultValue:        c.DefaultValue,
			ReferenceResourceID: c.ReferenceResourceID,
			ReadPermission:      c.ReadPermission,
			WritePermission:     c.WritePermission,
		})
	}
	return nil
}

// fillRelations 加载表的明细关系。
func (r *SchemaRepository) fillRelations(ctx context.Context, t *domain.ResourceTable) error {
	relRows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, resource_table_id, name, target_resource_id, child_table_name, owner_field, created_at FROM mw_resource_table_relation WHERE resource_table_id=$1::uuid ORDER BY name`,
		t.ID,
	)
	if err != nil {
		return fmt.Errorf("list table relations: %w", err)
	}
	defer relRows.Close()
	for relRows.Next() {
		var rel domain.TableRelation
		if err := relRows.Scan(&rel.ID, &rel.ResourceTableID, &rel.Name, &rel.TargetResourceID, &rel.ChildTableName, &rel.OwnerField, &rel.CreatedAt); err != nil {
			return fmt.Errorf("scan table relation: %w", err)
		}
		t.Relations = append(t.Relations, rel)
	}
	if err := relRows.Err(); err != nil {
		return fmt.Errorf("iterate table relations: %w", err)
	}
	return nil
}

// CreateTable 持久化资源表映射。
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

// CreateColumn 持久化表列映射。
func (r *SchemaRepository) CreateColumn(ctx context.Context, column *domain.TableColumn) error {
	var refID *string
	if column.ReferenceResourceID != "" {
		refID = &column.ReferenceResourceID
	}
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_table_column (id, resource_table_id, field_id, field_logical_id, column_name, column_type, formula, required, default_value, reference_resource_id, read_permission, write_permission, created_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		column.ID, column.ResourceTableID, column.FieldID, column.FieldLogicalID, column.ColumnName, column.ColumnType, column.Formula, column.Required, column.DefaultValue, refID, column.ReadPermission, column.WritePermission, column.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("create table column: %w", err)
	}
	return nil
}

// ListColumns 返回资源表的列。
func (r *SchemaRepository) ListColumns(ctx context.Context, resourceTableID string) ([]domain.TableColumn, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, resource_table_id, field_id, field_logical_id, column_name, column_type, formula, required, default_value, reference_resource_id, read_permission, write_permission, created_at FROM mw_table_column WHERE resource_table_id=$1::uuid ORDER BY created_at`,
		resourceTableID,
	)
	if err != nil {
		return nil, fmt.Errorf("list columns: %w", err)
	}
	defer rows.Close()

	var cols []domain.TableColumn
	for rows.Next() {
		var c domain.TableColumn
		var refID *string
		if err := rows.Scan(&c.ID, &c.ResourceTableID, &c.FieldID, &c.FieldLogicalID, &c.ColumnName, &c.ColumnType, &c.Formula, &c.Required, &c.DefaultValue, &refID, &c.ReadPermission, &c.WritePermission, &c.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan column: %w", err)
		}
		if refID != nil {
			c.ReferenceResourceID = *refID
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate columns: %w", err)
	}
	return cols, nil
}

// domainTableRow 是扫描 mw_resource_table 行的辅助结构。
type domainTableRow struct {
	ID         string
	ResourceID string
	TableName  string
	RevisionID string
	CreatedAt  time.Time
}

// CreateTableRelation 记录一条物化的 master_detail 绑定。
func (r *SchemaRepository) CreateTableRelation(ctx context.Context, relation *domain.TableRelation) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_resource_table_relation (id, resource_table_id, name, target_resource_id, child_table_name, owner_field, created_at) VALUES ($1::uuid,$2::uuid,$3,$4::uuid,$5,$6,$7)`,
		relation.ID, relation.ResourceTableID, relation.Name, relation.TargetResourceID, relation.ChildTableName, relation.OwnerField, relation.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("create table relation: %w", err)
	}
	return nil
}

// ListReferencesTo 返回引用目标为给定资源的物理列。
// ListParentTables 返回以给定物理表为明细表的主表。
func (r *SchemaRepository) ListParentTables(ctx context.Context, childTableName string) ([]domain.ResourceTable, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT DISTINCT rt.id, rt.resource_id, rt.table_name, rt.revision_id, rt.created_at
		 FROM mw_resource_table_relation rel
		 JOIN mw_resource_table rt ON rt.id = rel.resource_table_id
		 WHERE rel.child_table_name = $1`,
		childTableName,
	)
	if err != nil {
		return nil, fmt.Errorf("list parent tables: %w", err)
	}
	defer rows.Close()
	var tables []domain.ResourceTable
	for rows.Next() {
		var t domain.ResourceTable
		if err := rows.Scan(&t.ID, &t.ResourceID, &t.TableName, &t.RevisionID, &t.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan parent table: %w", err)
		}
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate parent tables: %w", err)
	}
	for i := range tables {
		if err := r.fillRelations(ctx, &tables[i]); err != nil {
			return nil, err
		}
		if err := r.fillColumns(ctx, &tables[i]); err != nil {
			return nil, err
		}
	}
	return tables, nil
}

func (r *SchemaRepository) ListReferencesTo(ctx context.Context, targetResourceID string) ([]domain.ReferenceColumn, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT t.table_name, c.field_logical_id FROM mw_table_column c JOIN mw_resource_table t ON t.id = c.resource_table_id WHERE c.reference_resource_id = $1::uuid`,
		targetResourceID,
	)
	if err != nil {
		return nil, fmt.Errorf("list references: %w", err)
	}
	defer rows.Close()
	var refs []domain.ReferenceColumn
	for rows.Next() {
		var ref domain.ReferenceColumn
		if err := rows.Scan(&ref.TableName, &ref.ColumnLogicalID); err != nil {
			return nil, fmt.Errorf("scan reference: %w", err)
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate references: %w", err)
	}
	return refs, nil
}
