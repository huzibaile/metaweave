// Package audit defines the core audit domain model.
package audit

import "time"

// Severity classifies an audit record.
type Severity string

const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityError    Severity = "error"
	SeverityCritical Severity = "critical"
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
