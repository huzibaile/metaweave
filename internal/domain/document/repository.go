package document

import (
	"context"
	"errors"
	"time"
)

// Repository 错误。
var (
	ErrRecordNotFound  = errors.New("record not found")
	ErrVersionConflict = errors.New("version conflict")
	ErrInvalidState    = errors.New("document state does not allow this operation")
	ErrArchived        = errors.New("document is archived")
	ErrDuplicateValue  = errors.New("duplicate field value")
)

// ReferenceColumn 标识一个引用某资源的物理列。
type ReferenceColumn struct {
	TableName       string
	ColumnLogicalID string
}

// SchemaRepository 管理物理表映射。
type SchemaRepository interface {
	GetTable(ctx context.Context, resourceID, revisionID string) (*ResourceTable, error)
	CreateTable(ctx context.Context, table *ResourceTable) error
	CreateColumn(ctx context.Context, column *TableColumn) error
	ListColumns(ctx context.Context, resourceTableID string) ([]TableColumn, error)
	// CreateTableRelation 记录一个已物化的 master_detail 绑定。
	CreateTableRelation(ctx context.Context, relation *TableRelation) error
	// ListReferencesTo 返回引用目标为指定资源的物理列，
	// 覆盖所有已发布修订。
	ListReferencesTo(ctx context.Context, targetResourceID string) ([]ReferenceColumn, error)
	// ListParentTables 返回以指定物理表为明细表的主表，
	// 用于明细变更后重算主表聚合公式。
	ListParentTables(ctx context.Context, childTableName string) ([]ResourceTable, error)
}

// RecordRepository 管理业务记录。
type RecordRepository interface {
	Create(ctx context.Context, tableName string, record *Record) error
	GetByID(ctx context.Context, tableName, id string) (*Record, error)
	// GetIncludingDeleted 按 ID 获取记录，包含已软删除的记录。
	GetIncludingDeleted(ctx context.Context, tableName, id string) (*Record, error)
	Update(ctx context.Context, tableName string, record *Record) error
	// SoftDelete 将记录标记为已删除，但不物理删除。
	SoftDelete(ctx context.Context, tableName, id, actor string, at time.Time) error
	// SetDocStatus 在预期版本和当前状态的保护下应用
	// 生命周期状态转换。
	SetDocStatus(ctx context.Context, tableName, id string, from, to int, version int64, actor string, at time.Time) error
	// Restore 清除软删除标记并把版本加一；仅作用于已删除记录。
	Restore(ctx context.Context, tableName, id string, version int64, actor string, at time.Time) error
	// SetArchived 在预期版本下归档或取消归档记录。
	SetArchived(ctx context.Context, tableName, id string, archived bool, version int64, actor string, at time.Time) error
	// ListByOwner 返回所有者引用列匹配 ownerID 的存活记录，
	// 按创建时间排序。
	ListByOwner(ctx context.Context, tableName, ownerField, ownerID string) ([]Record, error)
	// ExistsReference 报告是否有存活记录在给定 JSONB 字段中
	// 含有值（用于删除保护）。
	ExistsReference(ctx context.Context, tableName, field, value string) (bool, error)
	// List 按选项返回一页记录及匹配总数，排序稳定（以 id 作为最后一级键）。
	List(ctx context.Context, tableName string, opts ListOptions) ([]Record, int64, error)
	// Aggregate 在给定条件下执行受控聚合；字段与分组列已由服务层校验。
	Aggregate(ctx context.Context, tableName string, opts AggregateOptions) ([]AggregateRow, error)
}
