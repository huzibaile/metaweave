// Package document defines the business data (document) domain model.
package document

import (
	"time"
)

// ColumnMapping describes one field-to-column mapping for a resource table.
type ColumnMapping struct {
	FieldLogicalID      string
	ColumnName          string
	FieldType           string
	Formula             string
	Required            bool
	DefaultValue        string
	ReferenceResourceID string
}

// TableRelation is a materialized master_detail binding: the table it belongs
// to is the master, and ChildTableName is the detail table whose OwnerField
// points back at the master record.
type TableRelation struct {
	ID               string
	ResourceTableID  string
	Name             string
	TargetResourceID string
	ChildTableName   string
	OwnerField       string
	CreatedAt        time.Time
}

// ResourceTable maps a published resource to a physical business table.
type ResourceTable struct {
	ID         string
	ResourceID string
	TableName  string
	RevisionID string
	Columns    []ColumnMapping
	Relations  []TableRelation
	CreatedAt  time.Time
}

// TableColumn maps a published field to a physical column.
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
	CreatedAt           time.Time
}

// Document lifecycle statuses. Draft documents are editable; submitted and
// cancelled documents are immutable; cancellation and archival are explicit
// transitions.
const (
	DocStatusDraft     = 0
	DocStatusSubmitted = 1
	DocStatusCancelled = 2
)

// Record is a business document instance.
type Record struct {
	ID         string
	ResourceID string
	Data       map[string]any
	Version    int64
	DocStatus  int
	ArchivedAt *time.Time
	DeletedAt  *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	CreatedBy  string
	UpdatedBy  string
}

// BatchItem identifies one document and its expected version.
type BatchItem struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

// BatchResult reports the outcome for one batch item.
type BatchResult struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// IsDeleted reports whether the record is soft-deleted.
func (r *Record) IsDeleted() bool { return r.DeletedAt != nil }

// IsArchived reports whether the record is archived.
func (r *Record) IsArchived() bool { return r.ArchivedAt != nil }

// CreateInput is input for creating a record.
type CreateInput struct {
	Data  map[string]any
	Actor string
}

// UpdateInput is input for updating a record.
type UpdateInput struct {
	ID      string
	Data    map[string]any
	Version int64
	Actor   string
}
