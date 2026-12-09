package action

import (
	"context"
	"errors"
	"time"
)

// ErrIdempotencyConflict indicates an execution with the same key already exists.
var ErrIdempotencyConflict = errors.New("action execution idempotency conflict")

// Repository persists actions, executions and outbox events.
//
// All methods honor an ambient transaction carried by ctx (see platform/dbtx),
// so business writes and outbox appends can commit atomically.
type Repository interface {
	// CreateAction persists a new action definition.
	CreateAction(ctx context.Context, a *Action) error
	// GetActionByName returns the action with the given name, or nil when absent.
	GetActionByName(ctx context.Context, name string) (*Action, error)

	// CreateExecution inserts a new execution. It returns ErrIdempotencyConflict
	// when an execution with the same (action_id, idempotency_key) already exists.
	CreateExecution(ctx context.Context, e *Execution) error
	// GetExecutionByKey returns the execution for the key, or nil when absent.
	GetExecutionByKey(ctx context.Context, actionID, idempotencyKey string) (*Execution, error)
	// CompleteExecution updates the terminal status and result of an execution.
	CompleteExecution(ctx context.Context, e *Execution) error

	// AppendEvent appends an outbox event within the ambient transaction.
	AppendEvent(ctx context.Context, e *Event) error
	// ListUnpublished returns up to limit events awaiting publication.
	ListUnpublished(ctx context.Context, limit int) ([]Event, error)
	// MarkPublished marks an event as published.
	MarkPublished(ctx context.Context, id string, at time.Time) error
	// MarkAttempt increments the attempt counter of an event.
	MarkAttempt(ctx context.Context, id string) error
}
