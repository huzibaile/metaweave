// Package metadata defines the core metadata domain model.
package metadata

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

// ErrAlreadyExists reports a uniqueness conflict in the metadata repository.
var ErrAlreadyExists = errors.New("metadata already exists")

// PackageKind classifies a package in the platform layering.
type PackageKind string

// Package kinds ordered from platform kernel to customer extension.
const (
	PackageKindKernel            PackageKind = "kernel"
	PackageKindCommon            PackageKind = "common"
	PackageKindIndustry          PackageKind = "industry"
	PackageKindApplication       PackageKind = "application"
	PackageKindCustomerExtension PackageKind = "customer_extension"
)

// Valid reports whether the package kind is registered.
func (k PackageKind) Valid() bool {
	switch k {
	case PackageKindKernel, PackageKindCommon, PackageKindIndustry, PackageKindApplication, PackageKindCustomerExtension:
		return true
	}
	return false
}

// ResourceKind classifies a resource.
type ResourceKind string

// Resource kinds.
const (
	ResourceKindEntity       ResourceKind = "entity"
	ResourceKindDocument     ResourceKind = "document"
	ResourceKindWorkflowTask ResourceKind = "workflow_task"
)

// Valid reports whether the resource kind is registered.
func (k ResourceKind) Valid() bool {
	switch k {
	case ResourceKindEntity, ResourceKindDocument, ResourceKindWorkflowTask:
		return true
	}
	return false
}

// FieldType is the logical data type of a field.
type FieldType string

// Field types supported by metadata and formula evaluation.
const (
	FieldTypeString    FieldType = "string"
	FieldTypeText      FieldType = "text"
	FieldTypeInteger   FieldType = "integer"
	FieldTypeDecimal   FieldType = "decimal"
	FieldTypeBoolean   FieldType = "boolean"
	FieldTypeDate      FieldType = "date"
	FieldTypeDateTime  FieldType = "datetime"
	FieldTypeReference FieldType = "reference"
	FieldTypeFormula   FieldType = "formula"
)

// Valid reports whether t is a supported field type.
func (t FieldType) Valid() bool {
	switch t {
	case FieldTypeString, FieldTypeText, FieldTypeInteger, FieldTypeDecimal,
		FieldTypeBoolean, FieldTypeDate, FieldTypeDateTime, FieldTypeReference, FieldTypeFormula:
		return true
	}
	return false
}

// Package is an installable unit of metadata and extensions.
type Package struct {
	ID          string
	Namespace   string
	Name        string
	Kind        PackageKind
	Description string
	Version     string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Resource is a logical business object described by metadata.
type Resource struct {
	ID          string
	PackageID   string
	LogicalID   string
	Name        string
	Kind        ResourceKind
	Description string
	Label       string
	PluralLabel string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Field is a logical field belonging to a resource.
type Field struct {
	ID                  string
	ResourceID          string
	LogicalID           string
	Name                string
	Label               string
	FieldType           FieldType
	Required            bool
	Unique              bool
	Indexed             bool
	DefaultValue        string
	Formula             string
	ReferenceResourceID string
	SortOrder           int
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// Relation defines an association between two resources.
type Relation struct {
	ID               string
	PackageID        string
	Name             string
	SourceResourceID string
	TargetResourceID string
	Kind             string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Revision is an immutable snapshot of a package's metadata at publish time.
type Revision struct {
	ID        string
	PackageID string
	Version   string
	Snapshot  map[string]any
	CreatedAt time.Time
	CreatedBy string
}

// PublishRecord tracks a publication event.
type PublishRecord struct {
	ID          string
	PackageID   string
	RevisionID  string
	Version     string
	PublishedAt time.Time
	PublishedBy string
}

// PublishedPackage holds the currently published metadata for a package.
type PublishedPackage struct {
	Package   Package
	Revision  Revision
	Resources []Resource
	Fields    []Field
}

// identifierPattern matches SQL-safe identifiers: a lowercase letter followed
// by lowercase letters, digits or underscores, at most 48 characters. Logical
// IDs become physical table and column names, so quotes, spaces and hyphens
// are rejected rather than escaped.
var identifierPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

// ValidateIdentifier reports whether value is a safe logical identifier.
func ValidateIdentifier(kind, value string) error {
	if !identifierPattern.MatchString(value) {
		return fmt.Errorf("%s %q must match %s", kind, value, identifierPattern.String())
	}
	return nil
}
