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

// ErrNotFound reports that a repository update or delete matched no row.
var ErrNotFound = errors.New("metadata not found")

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

// RelationKind is the semantic kind of a relation.
type RelationKind string

// Relation kinds. master_detail binds a detail resource to its master through
// a required reference field (owner field) on the detail resource.
const (
	RelationKindReference    RelationKind = "reference"
	RelationKindMasterDetail RelationKind = "master_detail"
	// RelationKindSelf is a legacy self-relation (source equals target). It has
	// no runtime semantics; it is preserved so existing manifests stay valid.
	RelationKindSelf RelationKind = "self"
)

// Valid reports whether k is a registered relation kind.
func (k RelationKind) Valid() bool {
	switch k {
	case RelationKindReference, RelationKindMasterDetail, RelationKindSelf:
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
	// DisabledAt marks a package deactivated via the install service; a nil
	// value means the package is active. Disabled packages fail closed at
	// runtime but keep their data and published metadata.
	DisabledAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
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

// Relation defines an association between two resources. OwnerField is set
// only for master_detail relations and names the required reference field on
// the target resource.
type Relation struct {
	ID               string
	PackageID        string
	Name             string
	SourceResourceID string
	TargetResourceID string
	Kind             RelationKind
	OwnerField       string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Revision is an immutable snapshot of a package's metadata at publish time.
type Revision struct {
	ID        string
	PackageID string
	Version   string
	Snapshot  map[string]any
	// ManifestDigest is the SHA-256 of the canonical install manifest JSON;
	// empty for revisions created outside the manifest install flow.
	ManifestDigest string
	CreatedAt      time.Time
	CreatedBy      string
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

// InstallOperation enumerates the package lifecycle operations recorded in
// the install journal (ADR-024).
type InstallOperation string

// Install operations recorded on mw_package_install.
const (
	InstallOpInstall    InstallOperation = "install"
	InstallOpUpgrade    InstallOperation = "upgrade"
	InstallOpRollback   InstallOperation = "rollback"
	InstallOpDeactivate InstallOperation = "deactivate"
	InstallOpReactivate InstallOperation = "reactivate"
)

// InstallOutcome is the result of one journal entry.
type InstallOutcome string

// Install outcomes.
const (
	InstallOutcomeSuccess InstallOutcome = "success"
	InstallOutcomeFailed  InstallOutcome = "failed"
)

// InstallRecord is one append-only entry in the package operation journal.
type InstallRecord struct {
	ID          string
	PackageID   string
	Operation   InstallOperation
	FromVersion string
	ToVersion   string
	RevisionID  string
	Outcome     InstallOutcome
	Message     string
	CreatedAt   time.Time
}

// PublishedPackage holds the currently published metadata for a package.
type PublishedPackage struct {
	Package   Package
	Revision  Revision
	Resources []Resource
	Fields    []Field
	Relations []Relation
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
