// Package action 使用 PostgreSQL 实现动作仓储。
package action

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/action"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/pgerr"
)

// uniqueViolation 是 PostgreSQL 中唯一约束冲突的 SQLSTATE。
const (
	// executionKeyConstraint 指定 mw_action_execution 上的幂等索引名。
	executionKeyConstraint = "uq_mw_action_execution_key"
	// actionNameConstraint 指定动作名称唯一约束名。
	actionNameConstraint = "mw_action_name_key"
)

// Repository 使用 PostgreSQL 实现 domain.Repository。
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository 返回一个新的动作仓储。
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// CreateAction 持久化新的动作定义。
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

// GetActionByName 返回指定名称的动作，不存在时返回 nil。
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

// CreateExecution 插入一条新的执行记录。
// ListActions 返回动作定义，resourceID 非空时按资源过滤，按名称排序。
func (r *Repository) ListActions(ctx context.Context, resourceID string) ([]domain.Action, error) {
	query := `SELECT id, name, kind, resource_id, permission, description, enabled, created_at, updated_at FROM mw_action`
	args := []any{}
	if resourceID != "" {
		query += ` WHERE resource_id=$1::uuid`
		args = append(args, resourceID)
	}
	query += ` ORDER BY name`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list actions: %w", err)
	}
	defer rows.Close()
	var out []domain.Action
	for rows.Next() {
		var a domain.Action
		if err := rows.Scan(&a.ID, &a.Name, &a.Kind, &a.ResourceID, &a.Permission, &a.Description, &a.Enabled, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan action: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate actions: %w", err)
	}
	return out, nil
}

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

// GetExecutionByKey 返回该键对应的执行记录，不存在时返回 nil。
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

// CompleteExecution 更新执行记录的终态状态和结果。
func (r *Repository) CompleteExecution(ctx context.Context, e *domain.Execution) error {
	resultJSON, err := marshalObject(e.Result)
	if err != nil {
		return fmt.Errorf("marshal result: %w", err)
	}
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_action_execution SET status=$1, result=$2, error=$3 WHERE id=$4::uuid`,
		string(e.Status), resultJSON, e.Error, e.ID,
	)
	if err != nil {
		return fmt.Errorf("complete execution: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("complete execution: execution %s not found", e.ID)
	}
	return nil
}

// AppendEvent 在当前环境事务中追加一条 outbox 事件。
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

// ListUnpublished 返回最多 limit 条待发布的事件。
func (r *Repository) ListUnpublished(ctx context.Context, limit int) ([]domain.Event, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, event_type, aggregate_type, aggregate_id, payload, occurred_at, published_at, attempts, dead_lettered_at
		 FROM mw_outbox WHERE published_at IS NULL AND dead_lettered_at IS NULL ORDER BY occurred_at LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list unpublished: %w", err)
	}
	defer rows.Close()
	return scanEvents(rows)
}

// ClaimUnpublished 抢占最多 limit 条待发布事件并把租约延长到 lease。
// FOR UPDATE SKIP LOCKED 让并发中继各自拿到不同事件；租约过期的
// 事件可以被其他实例重新抢占，因此投递仍是至少一次。
func (r *Repository) ClaimUnpublished(ctx context.Context, limit int, worker string, lease time.Duration, maxAttempts int) ([]domain.Event, error) {
	if limit <= 0 {
		limit = 100
	}
	if worker == "" {
		return nil, fmt.Errorf("claim unpublished: worker is required")
	}
	if lease <= 0 {
		return nil, fmt.Errorf("claim unpublished: lease must be positive")
	}
	if maxAttempts <= 0 {
		maxAttempts = 10
	}
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`WITH claimed AS (
		     SELECT id FROM mw_outbox
		     WHERE published_at IS NULL
		       AND dead_lettered_at IS NULL
		       AND attempts < $4
		       AND (lease_expires_at IS NULL OR lease_expires_at <= now())
		     ORDER BY occurred_at, id
		     LIMIT $1
		     FOR UPDATE SKIP LOCKED
		 )
		 UPDATE mw_outbox o
		 SET lease_expires_at = now() + make_interval(secs => $2),
		     leased_by = $3
		 FROM claimed c
		 WHERE o.id = c.id
		 RETURNING o.id, o.event_type, o.aggregate_type, o.aggregate_id, o.payload,
		           o.occurred_at, o.published_at, o.attempts, o.dead_lettered_at`,
		limit, lease.Seconds(), worker, maxAttempts,
	)
	if err != nil {
		return nil, fmt.Errorf("claim unpublished: %w", err)
	}
	defer rows.Close()
	return scanEvents(rows)
}

func scanEvents(rows pgx.Rows) ([]domain.Event, error) {
	var events []domain.Event
	for rows.Next() {
		var e domain.Event
		var payloadJSON []byte
		if err := rows.Scan(&e.ID, &e.EventType, &e.AggregateType, &e.AggregateID, &payloadJSON, &e.OccurredAt, &e.PublishedAt, &e.Attempts, &e.DeadLetteredAt); err != nil {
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

// MarkPublished 将事件标记为已发布，并释放租约。
func (r *Repository) MarkPublished(ctx context.Context, id, worker string, at time.Time) error {
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_outbox
		 SET published_at=$1, lease_expires_at=NULL, leased_by=NULL
		 WHERE id=$2::uuid AND dead_lettered_at IS NULL
		   AND (leased_by IS NULL OR leased_by=$3)`,
		at, id, worker,
	)
	if err != nil {
		return fmt.Errorf("mark published: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("mark published: lease for event %s is no longer held by %s", id, worker)
	}
	return nil
}

// SweepDeadLettered 将超过最大尝试次数的事件标记为死信并释放租约。
func (r *Repository) SweepDeadLettered(ctx context.Context, maxAttempts int) (int, error) {
	if maxAttempts <= 0 {
		maxAttempts = 10
	}
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_outbox
		 SET dead_lettered_at=now(), lease_expires_at=NULL, leased_by=NULL
		 WHERE published_at IS NULL
		   AND dead_lettered_at IS NULL
		   AND attempts >= $1
		   AND (lease_expires_at IS NULL OR lease_expires_at <= now())`,
		maxAttempts,
	)
	if err != nil {
		return 0, fmt.Errorf("sweep dead lettered: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// ListDeadLettered 返回最多 limit 条死信事件，按死信时间排序。
func (r *Repository) ListDeadLettered(ctx context.Context, limit int) ([]domain.Event, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, event_type, aggregate_type, aggregate_id, payload, occurred_at, published_at, attempts, dead_lettered_at
		 FROM mw_outbox WHERE dead_lettered_at IS NOT NULL ORDER BY dead_lettered_at DESC LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list dead lettered: %w", err)
	}
	defer rows.Close()
	return scanEvents(rows)
}

// ReplayDeadLettered 重置死信事件，使其可以被中继重新领取。
func (r *Repository) ReplayDeadLettered(ctx context.Context, id string) (bool, error) {
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_outbox
		 SET attempts=0, dead_lettered_at=NULL, lease_expires_at=NULL, leased_by=NULL
		 WHERE id=$1::uuid AND dead_lettered_at IS NOT NULL AND published_at IS NULL`,
		id,
	)
	if err != nil {
		return false, fmt.Errorf("replay dead lettered: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// MarkAttempt 递增事件的尝试计数并释放租约。
func (r *Repository) MarkAttempt(ctx context.Context, id, worker string) error {
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_outbox
		 SET attempts=attempts+1, lease_expires_at=NULL, leased_by=NULL
		 WHERE id=$1::uuid AND (leased_by IS NULL OR leased_by=$2)`,
		id, worker,
	)
	if err != nil {
		return fmt.Errorf("mark attempt: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("mark attempt: lease for event %s is no longer held by %s", id, worker)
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

// marshalObject 将 map 序列化为 JSON，nil map 默认转为空对象，
// 以免 NOT NULL 的 jsonb 列收到 JSON null。
func marshalObject(m map[string]any) ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(m)
}
