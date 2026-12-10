// Package audit defines the core audit domain model.
package audit

import "time"

// Severity classifies an audit record.
type Severity string

// Severity values ordered from informational to critical.
const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityError    Severity = "error"
	SeverityCritical Severity = "critical"
)

// Effect values classify the outcome of an audited action.
const (
	EffectAllow   = "allow"
	EffectDeny    = "deny"
	EffectError   = "error"
	EffectTimeout = "timeout"
)

// ResourceKind values identify the audited aggregate.
const (
	ResourceKindDocument  = "mw_document"
	ResourceKindPackage   = "mw_package"
	ResourceKindResource  = "mw_resource"
	ResourceKindField     = "mw_field"
	ResourceKindAction    = "action"
	ResourceKindWorkflow  = "mw_workflow"
	ResourceKindPrincipal = "mw_principal"
	ResourceKindRole      = "mw_role"
	ResourceKindGrant     = "mw_grant"
)

// Record is an immutable audit log entry for a management action.
type Record struct {
	ID           string
	Timestamp    time.Time
	PrincipalID  string
	Action       string
	ResourceKind string
	ResourceID   string
	Effect       string
	Before       map[string]any
	After        map[string]any
	RequestID    string
	IP           string
	Severity     Severity
	Outcome      string
	Message      string
}
