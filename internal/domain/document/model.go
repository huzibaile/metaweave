// Package document defines the business data (document) domain model.
package document

import (
	"time"
)

// ColumnMapping describes one field-to-column mapping for a resource table.
type ColumnMapping struct {
	FieldLogicalID string
	ColumnName     string
	FieldType      string
	Formula        string
	Required       bool
}

// ResourceTable maps a published resource to a physical business table.
type ResourceTable struct {
	ID         string
	ResourceID string
	TableName  string
	RevisionID string
	Columns    []ColumnMapping
	CreatedAt  time.Time
}

// TableColumn maps a published field to a physical column.
type TableColumn struct {
	ID              string
	ResourceTableID string
	FieldID         string
	FieldLogicalID  string
	ColumnName      string
	ColumnType      string
	Formula         string
	Required        bool
	CreatedAt       time.Time
}

// Record is a business document instance.
type Record struct {
	ID         string
	ResourceID string
	Data       map[string]any
	Version    int64
	CreatedAt  time.Time
	UpdatedAt  time.Time
	CreatedBy  string
	UpdatedBy  string
}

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
