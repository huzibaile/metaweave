// Package workflow persists workflow definitions, instances and history.
package workflow

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "metaweave/internal/domain/workflow"
	"metaweave/internal/platform/dbtx"
	"metaweave/internal/platform/pgerr"
)

const (
	instanceColumns = "id, workflow_id, document_id, current_state, version, created_at, updated_at, created_by"
	historyColumns  = "id, instance_id, action, from_state, to_state, actor, created_at"
)

// Repository is the PostgreSQL workflow repository.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository creates a workflow repository.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// RunInTx runs fn inside a database transaction.
func (r *Repository) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTx(ctx, r.pool, fn)
}

// CreateDefinition inserts a definition with its states and transitions atomically.
func (r *Repository) CreateDefinition(ctx context.Context, d *domain.Definition) error {
	return r.RunInTx(ctx, func(ctx context.Context) error {
		q := dbtx.From(ctx, r.pool)
		if _, err := q.Exec(ctx, `
			INSERT INTO mw_workflow (id, resource_id, logical_id, name, initial_state, created_at, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			d.ID, d.ResourceID, d.LogicalID, d.Name, d.InitialState, d.CreatedAt, d.CreatedBy,
		); err != nil {
			if pgerr.IsUniqueViolation(err, "mw_workflow_resource_id_logical_id_key") {
				return domain.ErrDefinitionExists
			}
			return fmt.Errorf("insert workflow: %w", err)
		}
		return insertDefinitionObjects(ctx, q, d)
	})
}

// insertDefinitionObjects inserts the states and transitions of a definition.
func insertDefinitionObjects(ctx context.Context, q dbtx.Querier, d *domain.Definition) error {
	for i, s := range d.States {
		if _, err := q.Exec(ctx, `
			INSERT INTO mw_workflow_state (workflow_id, code, name, final, sort_order)
			VALUES ($1, $2, $3, $4, $5)`,
			d.ID, s.Code, s.Name, s.Final, i,
		); err != nil {
			return fmt.Errorf("insert workflow state %s: %w", s.Code, err)
		}
	}
	for _, t := range d.Transitions {
		if _, err := q.Exec(ctx, `
			INSERT INTO mw_workflow_transition (workflow_id, action, from_state, to_state, permission)
			VALUES ($1, $2, $3, $4, $5)`,
			d.ID, t.Action, t.From, t.To, t.Permission,
		); err != nil {
			return fmt.Errorf("insert workflow transition %s: %w", t.Action, err)
		}
	}
	return nil
}

// GetDefinitionByResourceLogical loads a definition by resource and logical id.
func (r *Repository) GetDefinitionByResourceLogical(ctx context.Context, resourceID, logicalID string) (*domain.Definition, error) {
	var id string
	err := dbtx.From(ctx, r.pool).QueryRow(ctx, `
		SELECT id FROM mw_workflow WHERE resource_id=$1 AND logical_id=$2`, resourceID, logicalID,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find workflow by logical id: %w", err)
	}
	return r.GetDefinition(ctx, id)
}

// ListDefinitionsByResource loads every definition bound to one resource,
// ordered by logical id so callers get stable output.
func (r *Repository) ListDefinitionsByResource(ctx context.Context, resourceID string) ([]domain.Definition, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, `
		SELECT id FROM mw_workflow WHERE resource_id=$1 ORDER BY logical_id`, resourceID)
	if err != nil {
		return nil, fmt.Errorf("list workflows by resource: %w", err)
	}
	defer rows.Close()
	ids := make([]string, 0, 4)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan workflow id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflows: %w", err)
	}
	out := make([]domain.Definition, 0, len(ids))
	for _, id := range ids {
		def, err := r.GetDefinition(ctx, id)
		if err != nil {
			return nil, err
		}
		if def != nil {
			out = append(out, *def)
		}
	}
	return out, nil
}

// UpdateDefinition replaces a definition's name, initial state, states and
// transitions. Existing instances keep their current state code.
func (r *Repository) UpdateDefinition(ctx context.Context, d *domain.Definition) error {
	return r.RunInTx(ctx, func(ctx context.Context) error {
		q := dbtx.From(ctx, r.pool)
		if _, err := q.Exec(ctx, `
			UPDATE mw_workflow SET name=$2, initial_state=$3 WHERE id=$1`,
			d.ID, d.Name, d.InitialState,
		); err != nil {
			return fmt.Errorf("update workflow: %w", err)
		}
		if _, err := q.Exec(ctx, `DELETE FROM mw_workflow_state WHERE workflow_id=$1`, d.ID); err != nil {
			return fmt.Errorf("clear workflow states: %w", err)
		}
		if _, err := q.Exec(ctx, `DELETE FROM mw_workflow_transition WHERE workflow_id=$1`, d.ID); err != nil {
			return fmt.Errorf("clear workflow transitions: %w", err)
		}
		return insertDefinitionObjects(ctx, q, d)
	})
}

// GetDefinition loads a definition with its states and transitions.
func (r *Repository) GetDefinition(ctx context.Context, id string) (*domain.Definition, error) {
	q := dbtx.From(ctx, r.pool)
	var d domain.Definition
	err := q.QueryRow(ctx, `
		SELECT id, resource_id, logical_id, name, initial_state, created_at, created_by
		FROM mw_workflow WHERE id=$1`, id,
	).Scan(&d.ID, &d.ResourceID, &d.LogicalID, &d.Name, &d.InitialState, &d.CreatedAt, &d.CreatedBy)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get workflow: %w", err)
	}

	rows, err := q.Query(ctx, `
		SELECT code, name, final FROM mw_workflow_state
		WHERE workflow_id=$1 ORDER BY sort_order, code`, id)
	if err != nil {
		return nil, fmt.Errorf("get workflow states: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var s domain.State
		if err := rows.Scan(&s.Code, &s.Name, &s.Final); err != nil {
			return nil, fmt.Errorf("scan workflow state: %w", err)
		}
		d.States = append(d.States, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflow states: %w", err)
	}

	trows, err := q.Query(ctx, `
		SELECT action, from_state, to_state, permission FROM mw_workflow_transition
		WHERE workflow_id=$1 ORDER BY from_state, action`, id)
	if err != nil {
		return nil, fmt.Errorf("get workflow transitions: %w", err)
	}
	defer trows.Close()
	for trows.Next() {
		var t domain.Transition
		if err := trows.Scan(&t.Action, &t.From, &t.To, &t.Permission); err != nil {
			return nil, fmt.Errorf("scan workflow transition: %w", err)
		}
		d.Transitions = append(d.Transitions, t)
	}
	if err := trows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflow transitions: %w", err)
	}
	return &d, nil
}

// CreateInstance inserts a workflow instance.
func (r *Repository) CreateInstance(ctx context.Context, i *domain.Instance) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, `
		INSERT INTO mw_workflow_instance (id, workflow_id, document_id, current_state, version, created_at, updated_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		i.ID, i.WorkflowID, i.DocumentID, i.CurrentState, i.Version, i.CreatedAt, i.UpdatedAt, i.CreatedBy,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "mw_workflow_instance_workflow_id_document_id_key") {
			return domain.ErrInstanceExists
		}
		return fmt.Errorf("insert workflow instance: %w", err)
	}
	return nil
}

// GetInstance loads one instance.
func (r *Repository) GetInstance(ctx context.Context, id string) (*domain.Instance, error) {
	return r.instanceBy(ctx, `SELECT `+instanceColumns+`
		FROM mw_workflow_instance WHERE id=$1`, id)
}

// GetInstanceByDocument loads the instance for a document in a workflow.
func (r *Repository) GetInstanceByDocument(ctx context.Context, workflowID, documentID string) (*domain.Instance, error) {
	return r.instanceBy(ctx, `SELECT `+instanceColumns+`
		FROM mw_workflow_instance WHERE workflow_id=$1 AND document_id=$2`, workflowID, documentID)
}

func (r *Repository) instanceBy(ctx context.Context, query string, args ...any) (*domain.Instance, error) {
	var i domain.Instance
	err := dbtx.From(ctx, r.pool).QueryRow(ctx, query, args...).Scan(
		&i.ID, &i.WorkflowID, &i.DocumentID, &i.CurrentState, &i.Version, &i.CreatedAt, &i.UpdatedAt, &i.CreatedBy,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get workflow instance: %w", err)
	}
	return &i, nil
}

// UpdateInstanceState applies an optimistic update; a stale version fails.
func (r *Repository) UpdateInstanceState(ctx context.Context, id, fromState, toState string, version int, updatedAt time.Time) error {
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx, `
		UPDATE mw_workflow_instance
		SET current_state=$1, version=version+1, updated_at=$2
		WHERE id=$3 AND current_state=$4 AND version=$5`,
		toState, updatedAt, id, fromState, version,
	)
	if err != nil {
		return fmt.Errorf("update workflow instance: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return domain.ErrConcurrentUpdate
	}
	return nil
}

// AppendHistory records an applied transition.
func (r *Repository) AppendHistory(ctx context.Context, h *domain.History, idempotencyKey string) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, `
		INSERT INTO mw_workflow_history (id, instance_id, action, from_state, to_state, actor, idempotency_key, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		h.ID, h.InstanceID, h.Action, h.FromState, h.ToState, h.Actor, idempotencyKey, h.CreatedAt,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "uq_mw_workflow_history_key") {
			return domain.ErrDuplicateTransition
		}
		return fmt.Errorf("append workflow history: %w", err)
	}
	return nil
}

// GetHistoryByKey finds a previously applied idempotent transition.
func (r *Repository) GetHistoryByKey(ctx context.Context, instanceID, idempotencyKey string) (*domain.History, error) {
	if idempotencyKey == "" {
		return nil, nil
	}
	var h domain.History
	err := dbtx.From(ctx, r.pool).QueryRow(ctx, `
		SELECT `+historyColumns+`
		FROM mw_workflow_history WHERE instance_id=$1 AND idempotency_key=$2`,
		instanceID, idempotencyKey,
	).Scan(&h.ID, &h.InstanceID, &h.Action, &h.FromState, &h.ToState, &h.Actor, &h.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get workflow history: %w", err)
	}
	return &h, nil
}

// ListHistory returns applied transitions in order.
func (r *Repository) ListHistory(ctx context.Context, instanceID string) ([]domain.History, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, `
		SELECT `+historyColumns+`
		FROM mw_workflow_history WHERE instance_id=$1 ORDER BY created_at, id`, instanceID)
	if err != nil {
		return nil, fmt.Errorf("list workflow history: %w", err)
	}
	defer rows.Close()
	var out []domain.History
	for rows.Next() {
		var h domain.History
		if err := rows.Scan(&h.ID, &h.InstanceID, &h.Action, &h.FromState, &h.ToState, &h.Actor, &h.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan workflow history: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
