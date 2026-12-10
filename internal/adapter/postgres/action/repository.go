// Package action implements the action repository with PostgreSQL.
package action

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "metaweave/internal/domain/action"
	"metaweave/internal/platform/dbtx"
	"metaweave/internal/platform/pgerr"
)

// uniqueViolation is the PostgreSQL SQLSTATE for unique constraint violations.
const (
	// executionKeyConstraint names the idempotency index on mw_action_execution.
	executionKeyConstraint = "uq_mw_action_execution_key"
	// actionNameConstraint names the unique action name constraint.
	actionNameConstraint = "mw_action_name_key"
)

// Repository implements domain.Repository with PostgreSQL.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository returns a new action repository.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// CreateAction persists a new action definition.
func (r *Repository) CreateAction(ctx context.Context, a *domain.Action) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_action (id, name, kind, resource_id, permission, description, enabled, created_at, updated_at)
		 VALUES ($1::uuid,$2,$3,$4::uuid,$5,$6,$7,$8,$9)`,
		a.ID, a.Name, string(a.Kind), a.ResourceID, a.Permission, a.Description, a.Enabled, a.CreatedAt, a.UpdatedAt,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, actionNameConstraint) {
			return domain.ErrAlreadyExists
		}
		return fmt.Errorf("create action: %w", err)
	}
	return nil
}

// GetActionByName returns the action with the given name, or nil when absent.
func (r *Repository) GetActionByName(ctx context.Context, name string) (*domain.Action, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT id, name, kind, resource_id, permission, description, enabled, created_at, updated_at FROM mw_action WHERE name=$1`,
		name,
	)
	var a domain.Action
	err := row.Scan(&a.ID, &a.Name, &a.Kind, &a.ResourceID, &a.Permission, &a.Description, &a.Enabled, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get action by name: %w", err)
	}
	return &a, nil
}

// CreateExecution inserts a new execution.
func (r *Repository) CreateExecution(ctx context.Context, e *domain.Execution) error {
	inputJSON, err := marshalObject(e.Input)
	if err != nil {
		return fmt.Errorf("marshal input: %w", err)
	}
	resultJSON, err := marshalObject(e.Result)
	if err != nil {
		return fmt.Errorf("marshal result: %w", err)
	}
	_, err = dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_action_execution (id, action_id, idempotency_key, principal_id, input, status, result, error, created_at)
		 VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9)`,
		e.ID, e.ActionID, e.IdempotencyKey, e.PrincipalID, inputJSON, string(e.Status), resultJSON, e.Error, e.CreatedAt,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, executionKeyConstraint) {
			return domain.ErrIdempotencyConflict
		}
		return fmt.Errorf("create execution: %w", err)
	}
	return nil
}

// GetExecutionByKey returns the execution for the key, or nil when absent.
func (r *Repository) GetExecutionByKey(ctx context.Context, actionID, idempotencyKey string) (*domain.Execution, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT id, action_id, idempotency_key, principal_id, input, status, result, error, created_at
		 FROM mw_action_execution WHERE action_id=$1::uuid AND idempotency_key=$2`,
		actionID, idempotencyKey,
	)
	e, err := scanExecution(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get execution by key: %w", err)
	}
	return e, nil
}

// CompleteExecution updates the terminal status and result of an execution.
func (r *Repository) CompleteExecution(ctx context.Context, e *domain.Execution) error {
	resultJSON, err := marshalObject(e.Result)
	if err != nil {
		return fmt.Errorf("marshal result: %w", err)
	}
	_, err = dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_action_execution SET status=$1, result=$2, error=$3 WHERE id=$4::uuid`,
		string(e.Status), resultJSON, e.Error, e.ID,
	)
	if err != nil {
		return fmt.Errorf("complete execution: %w", err)
	}
	return nil
}

// AppendEvent appends an outbox event within the ambient transaction.
func (r *Repository) AppendEvent(ctx context.Context, e *domain.Event) error {
	payloadJSON, err := marshalObject(e.Payload)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}
	_, err = dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_outbox (id, event_type, aggregate_type, aggregate_id, payload, occurred_at, attempts)
		 VALUES ($1::uuid,$2,$3,$4,$5,$6,0)`,
		e.ID, e.EventType, e.AggregateType, e.AggregateID, payloadJSON, e.OccurredAt,
	)
	if err != nil {
		return fmt.Errorf("append event: %w", err)
	}
	return nil
}

// ListUnpublished returns up to limit events awaiting publication.
func (r *Repository) ListUnpublished(ctx context.Context, limit int) ([]domain.Event, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, event_type, aggregate_type, aggregate_id, payload, occurred_at, published_at, attempts
		 FROM mw_outbox WHERE published_at IS NULL ORDER BY occurred_at LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list unpublished: %w", err)
	}
	defer rows.Close()

	var events []domain.Event
	for rows.Next() {
		var e domain.Event
		var payloadJSON []byte
		if err := rows.Scan(&e.ID, &e.EventType, &e.AggregateType, &e.AggregateID, &payloadJSON, &e.OccurredAt, &e.PublishedAt, &e.Attempts); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		if len(payloadJSON) > 0 {
			if err := json.Unmarshal(payloadJSON, &e.Payload); err != nil {
				return nil, fmt.Errorf("unmarshal payload: %w", err)
			}
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate events: %w", err)
	}
	return events, nil
}

// MarkPublished marks an event as published.
func (r *Repository) MarkPublished(ctx context.Context, id string, at time.Time) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_outbox SET published_at=$1 WHERE id=$2::uuid`,
		at, id,
	)
	if err != nil {
		return fmt.Errorf("mark published: %w", err)
	}
	return nil
}

// MarkAttempt increments the attempt counter of an event.
func (r *Repository) MarkAttempt(ctx context.Context, id string) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_outbox SET attempts=attempts+1 WHERE id=$1::uuid`,
		id,
	)
	if err != nil {
		return fmt.Errorf("mark attempt: %w", err)
	}
	return nil
}

func scanExecution(row pgx.Row) (*domain.Execution, error) {
	var e domain.Execution
	var inputJSON, resultJSON []byte
	if err := row.Scan(&e.ID, &e.ActionID, &e.IdempotencyKey, &e.PrincipalID, &inputJSON, &e.Status, &resultJSON, &e.Error, &e.CreatedAt); err != nil {
		return nil, err
	}
	if len(inputJSON) > 0 {
		if err := json.Unmarshal(inputJSON, &e.Input); err != nil {
			return nil, fmt.Errorf("unmarshal input: %w", err)
		}
	}
	if len(resultJSON) > 0 {
		if err := json.Unmarshal(resultJSON, &e.Result); err != nil {
			return nil, fmt.Errorf("unmarshal result: %w", err)
		}
	}
	return &e, nil
}

// marshalObject marshals a map to JSON, defaulting nil maps to an empty object
// so NOT NULL jsonb columns never receive a JSON null.
func marshalObject(m map[string]any) ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(m)
}
