// Package workflow 持久化工作流定义、实例和历史。
package workflow

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/workflow"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/pgerr"
)

const (
	instanceColumns = "id, workflow_id, workflow_version, document_id, current_state, version, created_at, updated_at, created_by, disposed_at, dispose_reason"
	historyColumns  = "id, instance_id, action, from_state, to_state, actor, created_at"
)

// Repository 是 PostgreSQL 工作流仓储。
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository 创建工作流仓储。
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// RunInTx 在数据库事务中运行 fn。
func (r *Repository) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTx(ctx, r.pool, fn)
}

// CreateDefinition 原子地插入定义及其状态和流转。
func (r *Repository) CreateDefinition(ctx context.Context, d *domain.Definition) error {
	return r.RunInTx(ctx, func(ctx context.Context) error {
		q := dbtx.From(ctx, r.pool)
		if _, err := q.Exec(ctx, `
			INSERT INTO mw_workflow (id, resource_id, logical_id, name, initial_state, version, active, created_at, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, true, $7, $8)`,
			d.ID, d.ResourceID, d.LogicalID, d.Name, d.InitialState, d.Version, d.CreatedAt, d.CreatedBy,
		); err != nil {
			if pgerr.IsUniqueViolation(err, "mw_workflow_resource_id_logical_id_key") {
				return domain.ErrDefinitionExists
			}
			return fmt.Errorf("insert workflow: %w", err)
		}
		return insertDefinitionObjects(ctx, q, d)
	})
}

// insertDefinitionObjects 插入定义的状态和流转。
func insertDefinitionObjects(ctx context.Context, q dbtx.Querier, d *domain.Definition) error {
	for i, s := range d.States {
		if _, err := q.Exec(ctx, `
			INSERT INTO mw_workflow_state (workflow_id, code, name, final, sort_order, assignee_permission, timeout_minutes, escalate_permission, sign_mode, signers)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			d.ID, s.Code, s.Name, s.Final, i, s.AssigneePermission, s.TimeoutMinutes, s.EscalatePermission, normalizeSignMode(s.SignMode), signersOrEmpty(s.Signers),
		); err != nil {
			return fmt.Errorf("insert workflow state %s: %w", s.Code, err)
		}
	}
	for _, t := range d.Transitions {
		if _, err := q.Exec(ctx, `
			INSERT INTO mw_workflow_transition (workflow_id, action, from_state, to_state, permission, veto)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			d.ID, t.Action, t.From, t.To, t.Permission, t.Veto,
		); err != nil {
			return fmt.Errorf("insert workflow transition %s: %w", t.Action, err)
		}
	}
	return nil
}

// CreateDefinitionVersion 在同一事务内停用旧版本并插入新版本，
// 保证一个逻辑流程只有一个当前版本。
func (r *Repository) CreateDefinitionVersion(ctx context.Context, d *domain.Definition, previousID string) error {
	return r.RunInTx(ctx, func(ctx context.Context) error {
		q := dbtx.From(ctx, r.pool)
		if _, err := q.Exec(ctx, `UPDATE mw_workflow SET active=false WHERE id=$1`, previousID); err != nil {
			return fmt.Errorf("retire workflow version: %w", err)
		}
		if _, err := q.Exec(ctx, `
			INSERT INTO mw_workflow (id, resource_id, logical_id, name, initial_state, version, active, created_at, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, true, $7, $8)`,
			d.ID, d.ResourceID, d.LogicalID, d.Name, d.InitialState, d.Version, d.CreatedAt, d.CreatedBy,
		); err != nil {
			if pgerr.IsUniqueViolation(err, "uq_mw_workflow_active_logical") {
				return domain.ErrDefinitionExists
			}
			return fmt.Errorf("insert workflow version: %w", err)
		}
		return insertDefinitionObjects(ctx, q, d)
	})
}

// GetDefinitionByResourceLogical 按资源和逻辑 ID 加载定义。
func (r *Repository) GetDefinitionByResourceLogical(ctx context.Context, resourceID, logicalID string) (*domain.Definition, error) {
	var id string
	err := dbtx.From(ctx, r.pool).QueryRow(ctx, `
		SELECT id FROM mw_workflow WHERE resource_id=$1 AND logical_id=$2 AND active`, resourceID, logicalID,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find workflow by logical id: %w", err)
	}
	return r.GetDefinition(ctx, id)
}

// ListDefinitionsByResource 加载绑定到单个资源的全部定义，
// 按逻辑 ID 排序以便调用方获得稳定输出。
func (r *Repository) ListDefinitionsByResource(ctx context.Context, resourceID string) ([]domain.Definition, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, `
		SELECT id FROM mw_workflow WHERE resource_id=$1 AND active ORDER BY logical_id`, resourceID)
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

// GetDefinition 加载定义及其状态和流转。
func (r *Repository) GetDefinition(ctx context.Context, id string) (*domain.Definition, error) {
	q := dbtx.From(ctx, r.pool)
	var d domain.Definition
	err := q.QueryRow(ctx, `
		SELECT id, resource_id, logical_id, name, initial_state, version, created_at, created_by
		FROM mw_workflow WHERE id=$1`, id,
	).Scan(&d.ID, &d.ResourceID, &d.LogicalID, &d.Name, &d.InitialState, &d.Version, &d.CreatedAt, &d.CreatedBy)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get workflow: %w", err)
	}

	rows, err := q.Query(ctx, `
		SELECT code, name, final, assignee_permission, timeout_minutes, escalate_permission, sign_mode, signers
		FROM mw_workflow_state WHERE workflow_id=$1 ORDER BY sort_order, code`, id)
	if err != nil {
		return nil, fmt.Errorf("get workflow states: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var s domain.State
		if err := rows.Scan(&s.Code, &s.Name, &s.Final, &s.AssigneePermission, &s.TimeoutMinutes, &s.EscalatePermission, &s.SignMode, &s.Signers); err != nil {
			return nil, fmt.Errorf("scan workflow state: %w", err)
		}
		d.States = append(d.States, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflow states: %w", err)
	}

	trows, err := q.Query(ctx, `
		SELECT action, from_state, to_state, permission, veto FROM mw_workflow_transition
		WHERE workflow_id=$1 ORDER BY from_state, action`, id)
	if err != nil {
		return nil, fmt.Errorf("get workflow transitions: %w", err)
	}
	defer trows.Close()
	for trows.Next() {
		var t domain.Transition
		if err := trows.Scan(&t.Action, &t.From, &t.To, &t.Permission, &t.Veto); err != nil {
			return nil, fmt.Errorf("scan workflow transition: %w", err)
		}
		d.Transitions = append(d.Transitions, t)
	}
	if err := trows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflow transitions: %w", err)
	}
	return &d, nil
}

// CreateInstance 插入一个工作流实例。
func (r *Repository) CreateInstance(ctx context.Context, i *domain.Instance) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, `
		INSERT INTO mw_workflow_instance (id, workflow_id, workflow_version, document_id, current_state, version, created_at, updated_at, created_by, disposed_at, dispose_reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		i.ID, i.WorkflowID, i.WorkflowVersion, i.DocumentID, i.CurrentState, i.Version, i.CreatedAt, i.UpdatedAt, i.CreatedBy, i.DisposedAt, i.DisposeReason,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "mw_workflow_instance_workflow_id_document_id_key") {
			return domain.ErrInstanceExists
		}
		return fmt.Errorf("insert workflow instance: %w", err)
	}
	return nil
}

// GetInstance 加载单个实例。
func (r *Repository) GetInstance(ctx context.Context, id string) (*domain.Instance, error) {
	return r.instanceBy(ctx, `SELECT `+instanceColumns+`
		FROM mw_workflow_instance WHERE id=$1`, id)
}

// GetInstanceByDocument 加载文档在某个工作流中的实例。
func (r *Repository) GetInstanceByDocument(ctx context.Context, workflowID, documentID string) (*domain.Instance, error) {
	return r.instanceBy(ctx, `SELECT `+instanceColumns+`
		FROM mw_workflow_instance WHERE workflow_id=$1 AND document_id=$2`, workflowID, documentID)
}

// ListInstancesByDocument 返回文档关联的全部实例（含已处置）。
func (r *Repository) ListInstancesByDocument(ctx context.Context, documentID string) ([]domain.Instance, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, `SELECT `+instanceColumns+`
		FROM mw_workflow_instance WHERE document_id=$1 ORDER BY created_at`, documentID)
	if err != nil {
		return nil, fmt.Errorf("list workflow instances: %w", err)
	}
	defer rows.Close()
	items, err := collectInstances(rows)
	if err != nil {
		return nil, err
	}
	return items, nil
}

func collectInstances(rows pgx.Rows) ([]domain.Instance, error) {
	var items []domain.Instance
	for rows.Next() {
		var i domain.Instance
		if err := rows.Scan(
			&i.ID, &i.WorkflowID, &i.WorkflowVersion, &i.DocumentID, &i.CurrentState, &i.Version, &i.CreatedAt, &i.UpdatedAt, &i.CreatedBy, &i.DisposedAt, &i.DisposeReason,
		); err != nil {
			return nil, fmt.Errorf("scan workflow instance: %w", err)
		}
		items = append(items, i)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflow instances: %w", err)
	}
	return items, nil
}

// SetInstanceDisposed 以乐观锁设置或清除实例处置标记。
func (r *Repository) SetInstanceDisposed(ctx context.Context, id string, version int, disposedAt *time.Time, reason string) error {
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx, `
		UPDATE mw_workflow_instance
		SET disposed_at=$1, dispose_reason=$2, version=version+1, updated_at=now()
		WHERE id=$3 AND version=$4`,
		disposedAt, reason, id, version,
	)
	if err != nil {
		return fmt.Errorf("set workflow instance disposed: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return domain.ErrConcurrentUpdate
	}
	return nil
}

func (r *Repository) instanceBy(ctx context.Context, query string, args ...any) (*domain.Instance, error) {
	var i domain.Instance
	err := dbtx.From(ctx, r.pool).QueryRow(ctx, query, args...).Scan(
		&i.ID, &i.WorkflowID, &i.WorkflowVersion, &i.DocumentID, &i.CurrentState, &i.Version, &i.CreatedAt, &i.UpdatedAt, &i.CreatedBy, &i.DisposedAt, &i.DisposeReason,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get workflow instance: %w", err)
	}
	return &i, nil
}

// UpdateInstanceState 应用一次乐观更新；版本过期则失败。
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

// AppendHistory 记录一次已应用的流转。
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

// GetHistoryByKey 查找此前已应用的幂等流转。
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

// ListHistory 按顺序返回已应用的流转。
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

const taskColumns = "id, instance_id, resource_id, document_id, state, required_permission, escalate_permission, due_at, escalated_at, sign_mode, signers, created_at, updated_at"

// CreateTask 创建一条待办任务；同一实例同一状态只允许一条。
func (r *Repository) CreateTask(ctx context.Context, t *domain.Task) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, `
		INSERT INTO mw_workflow_task (id, instance_id, resource_id, document_id, state, required_permission, escalate_permission, due_at, sign_mode, signers, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		t.ID, t.InstanceID, t.ResourceID, t.DocumentID, t.State, t.RequiredPermission, t.EscalatePermission, t.DueAt, normalizeSignMode(t.SignMode), signersOrEmpty(t.Signers), t.CreatedAt, t.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert workflow task: %w", err)
	}
	return nil
}

// GetTask 返回实例在某状态下的待办任务。
func (r *Repository) GetTask(ctx context.Context, instanceID, state string) (*domain.Task, error) {
	var t domain.Task
	err := dbtx.From(ctx, r.pool).QueryRow(ctx, `SELECT `+taskColumns+`
		FROM mw_workflow_task WHERE instance_id=$1 AND state=$2`, instanceID, state,
	).Scan(&t.ID, &t.InstanceID, &t.ResourceID, &t.DocumentID, &t.State, &t.RequiredPermission, &t.EscalatePermission, &t.DueAt, &t.EscalatedAt, &t.SignMode, &t.Signers, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get workflow task: %w", err)
	}
	return &t, nil
}

// ListOpenTasks 返回全部待办任务，供任务箱与超时扫描使用。
func (r *Repository) ListOpenTasks(ctx context.Context, limit int) ([]domain.Task, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, `SELECT `+taskColumns+`
		FROM mw_workflow_task ORDER BY COALESCE(due_at, created_at), id LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list workflow tasks: %w", err)
	}
	defer rows.Close()
	var out []domain.Task
	for rows.Next() {
		var t domain.Task
		if err := rows.Scan(&t.ID, &t.InstanceID, &t.ResourceID, &t.DocumentID, &t.State, &t.RequiredPermission, &t.EscalatePermission, &t.DueAt, &t.EscalatedAt, &t.SignMode, &t.Signers, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan workflow task: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflow tasks: %w", err)
	}
	return out, nil
}

// EscalateTask 将到期任务切换为升级后的权限动作。
func (r *Repository) EscalateTask(ctx context.Context, id, permission string, at time.Time) error {
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx, `
		UPDATE mw_workflow_task
		SET required_permission=$1, escalated_at=$2, updated_at=$2
		WHERE id=$3 AND escalated_at IS NULL`,
		permission, at, id,
	)
	if err != nil {
		return fmt.Errorf("escalate workflow task: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return domain.ErrTaskNotFound
	}
	return nil
}

// CompleteTask 删除已流转离开状态的任务。
func (r *Repository) CompleteTask(ctx context.Context, instanceID, state string) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, `
		DELETE FROM mw_workflow_task WHERE instance_id=$1 AND state=$2`, instanceID, state)
	if err != nil {
		return fmt.Errorf("complete workflow task: %w", err)
	}
	return nil
}

// normalizeSignMode 把缺省值落为 single，保持旧调用方兼容。
func normalizeSignMode(mode string) string {
	if mode == "" {
		return "single"
	}
	return mode
}

func signersOrEmpty(signers []string) []string {
	if signers == nil {
		return []string{}
	}
	return signers
}

// AppendSignoff 记录一位会签人的意见；同一会签人重复提交返回冲突。
func (r *Repository) AppendSignoff(ctx context.Context, signoff *domain.Signoff) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, `
		INSERT INTO mw_workflow_signoff (task_id, signer_id, decision, created_at)
		VALUES ($1, $2, $3, $4)`,
		signoff.TaskID, signoff.SignerID, signoff.Decision, signoff.CreatedAt,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "mw_workflow_signoff_pkey") {
			return domain.ErrAlreadySigned
		}
		return fmt.Errorf("append workflow signoff: %w", err)
	}
	return nil
}

// ListSignoffs 按时间顺序返回任务已记录的会签意见。
func (r *Repository) ListSignoffs(ctx context.Context, taskID string) ([]domain.Signoff, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, `
		SELECT task_id, signer_id, decision, created_at
		FROM mw_workflow_signoff WHERE task_id=$1 ORDER BY created_at, signer_id`, taskID)
	if err != nil {
		return nil, fmt.Errorf("list workflow signoffs: %w", err)
	}
	defer rows.Close()
	var out []domain.Signoff
	for rows.Next() {
		var signoff domain.Signoff
		if err := rows.Scan(&signoff.TaskID, &signoff.SignerID, &signoff.Decision, &signoff.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan workflow signoff: %w", err)
		}
		out = append(out, signoff)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflow signoffs: %w", err)
	}
	return out, nil
}
