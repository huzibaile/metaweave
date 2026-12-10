// Package action defines controlled business actions and the transactional outbox.
package action

import (
	"errors"
	"time"
)

// Kind identifies a built-in document command or a registered domain command.
type Kind string

// Built-in document action kinds.
const (
	KindDocumentCreate Kind = "document.create"
	KindDocumentUpdate Kind = "document.update"
	KindDocumentDelete Kind = "document.delete"
)

// ErrAlreadyExists reports an action name uniqueness conflict.
var ErrAlreadyExists = errors.New("action already exists")

// Action is a registered, controlled business action.
type Action struct {
	ID          string
	Name        string
	Kind        Kind
	ResourceID  string
	Permission  string
	Description string
	Enabled     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ExecutionStatus is the terminal outcome of an action execution.
type ExecutionStatus string

// Execution status values.
const (
	StatusSucceeded ExecutionStatus = "succeeded"
	StatusFailed    ExecutionStatus = "failed"
)

// Execution is one invocation of an action and the idempotency anchor.
type Execution struct {
	ID             string
	ActionID       string
	IdempotencyKey string
	PrincipalID    string
	Input          map[string]any
	Status         ExecutionStatus
	Result         map[string]any
	Error          string
	CreatedAt      time.Time
}

// Event is a transactional outbox message.
type Event struct {
	ID            string
	EventType     string
	AggregateType string
	AggregateID   string
	Payload       map[string]any
	OccurredAt    time.Time
	PublishedAt   *time.Time
	Attempts      int
}
