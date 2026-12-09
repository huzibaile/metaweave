package document

import (
	"context"
	"errors"
	"time"
)

// Repository errors.
var (
	ErrRecordNotFound  = errors.New("record not found")
	ErrVersionConflict = errors.New("version conflict")
	ErrInvalidState    = errors.New("document state does not allow this operation")
	ErrArchived        = errors.New("document is archived")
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
	// SoftDelete marks a record deleted without physically removing it.
	SoftDelete(ctx context.Context, tableName, id, actor string, at time.Time) error
	// SetDocStatus applies a lifecycle transition guarded by the expected
	// version and current status.
	SetDocStatus(ctx context.Context, tableName, id string, from, to int, version int64, actor string, at time.Time) error
	// SetArchived archives or unarchives a record under the expected version.
	SetArchived(ctx context.Context, tableName, id string, archived bool, version int64, actor string, at time.Time) error
}
