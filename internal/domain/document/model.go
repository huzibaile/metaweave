// Package document 定义业务数据（文档）领域模型。
package document

import (
	"time"
)

// ColumnMapping 描述资源表的一个字段到列的映射。
type ColumnMapping struct {
	FieldLogicalID      string
	ColumnName          string
	FieldType           string
	Formula             string
	Required            bool
	DefaultValue        string
	ReferenceResourceID string
	ReadPermission      string
	WritePermission     string
}

// TableRelation 是一个已物化的 master_detail 绑定：其所属表为主表，
// ChildTableName 为明细表，该表的 OwnerField
// 反向指向主记录。
type TableRelation struct {
	ID               string
	ResourceTableID  string
	Name             string
	TargetResourceID string
	ChildTableName   string
	OwnerField       string
	CreatedAt        time.Time
}

// ResourceTable 将已发布的资源映射到物理业务表。
type ResourceTable struct {
	ID         string
	ResourceID string
	TableName  string
	RevisionID string
	Columns    []ColumnMapping
	Relations  []TableRelation
	CreatedAt  time.Time
}

// TableColumn 将已发布的字段映射到物理列。
type TableColumn struct {
	ID                  string
	ResourceTableID     string
	FieldID             string
	FieldLogicalID      string
	ColumnName          string
	ColumnType          string
	Formula             string
	Required            bool
	DefaultValue        string
	ReferenceResourceID string
	ReadPermission      string
	WritePermission     string
	CreatedAt           time.Time
}

// 文档生命周期状态。草稿文档可编辑；已提交和
// 已取消文档不可变；取消和归档是显式的
// 状态转换。
const (
	DocStatusDraft     = 0
	DocStatusSubmitted = 1
	DocStatusCancelled = 2
)

// Record 是一个业务文档实例。
type Record struct {
	ID         string         `json:"id"`
	ResourceID string         `json:"resourceId"`
	Data       map[string]any `json:"data"`
	Version    int64          `json:"version"`
	DocStatus  int            `json:"docStatus"`
	ArchivedAt *time.Time     `json:"archivedAt"`
	DeletedAt  *time.Time     `json:"deletedAt"`
	CreatedAt  time.Time      `json:"createdAt"`
	UpdatedAt  time.Time      `json:"updatedAt"`
	CreatedBy  string         `json:"createdBy"`
	UpdatedBy  string         `json:"updatedBy"`
	OrgUnitID  string         `json:"orgUnitId"`
}

// BatchItem 标识一个文档及其预期版本。
type BatchItem struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

// BatchResult 报告一个批处理项的结果。
type BatchResult struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// IsDeleted 报告记录是否已软删除。
func (r *Record) IsDeleted() bool { return r.DeletedAt != nil }

// IsArchived 报告记录是否已归档。
func (r *Record) IsArchived() bool { return r.ArchivedAt != nil }

// CreateInput 是创建记录的输入。
type CreateInput struct {
	Data  map[string]any
	Actor string
}

// UpdateInput 是更新记录的输入。
type UpdateInput struct {
	ID      string
	Data    map[string]any
	Version int64
	Actor   string
}
