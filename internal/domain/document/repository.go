package document

import (
	"context"
	"errors"
)

// Repository errors.
var (
	ErrRecordNotFound  = errors.New("record not found")
	ErrVersionConflict = errors.New("version conflict")
)

// SchemaRepository manages physical table mappings.
type SchemaRepository interface {
	GetTable(ctx context.Context, resourceID, revisionID string) (*ResourceTable, error)
	CreateTable(ctx context.Context, table *ResourceTable) error
	CreateColumn(ctx context.Context, column *TableColumn) error
	ListColumns(ctx context.Context, resourceTableID string) ([]TableColumn, error)
}

// RecordRepository manages business records.
type RecordRepository interface {
	Create(ctx context.Context, tableName string, record *Record) error
	GetByID(ctx context.Context, tableName, id string) (*Record, error)
	Update(ctx context.Context, tableName string, record *Record) error
	Delete(ctx context.Context, tableName, id string) error
}
