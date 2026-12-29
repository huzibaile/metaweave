// Package automation 使用 PostgreSQL 实现受控 DSL 异步 Job 的仓储。
//
// 所有状态迁移都在单条条件 UPDATE 或带行锁的事务中完成，避免两个 worker
// 同时领取/终结同一个 Job，或旧租约持有者覆盖新尝试的结果。幂等与每主体配额
// 通过事务级 advisory lock 串行化；租约领取与回收使用 SKIP LOCKED。
package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/automation"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/pgerr"
)

const idempotencyIndexName = "mw_automation_job_idempotency_idx"

const automationJobColumns = `id::text, principal_id, COALESCE(idempotency_key, ''),
	name, dsl, input, request_hash, status, attempt, max_attempts, timeout_ms, progress,
	result, error, cancel_requested, worker_id, lease_expires_at, available_at,
	created_at, updated_at, started_at, finished_at`

const automationJobColumnsPrefixed = `j.id::text, j.principal_id, COALESCE(j.idempotency_key, ''),
	j.name, j.dsl, j.input, j.request_hash, j.status, j.attempt, j.max_attempts, j.timeout_ms, j.progress,
	j.result, j.error, j.cancel_requested, j.worker_id, j.lease_expires_at, j.available_at,
	j.created_at, j.updated_at, j.started_at, j.finished_at`

const automationJobSelect = `SELECT ` + automationJobColumns + ` FROM mw_automation_job`

// Repository 是 domain.Store 的 PostgreSQL 实现。
type Repository struct {
	pool *pgxpool.Pool
}

var _ domain.Store = (*Repository)(nil)

// NewRepository 创建自动化 Job 仓储。
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAutomationJob(row rowScanner) (domain.Job, error) {
	var (
		job    domain.Job
		status string
		dsl    []byte
		input  []byte
		result []byte
	)
	err := row.Scan(
		&job.ID, &job.PrincipalID, &job.IdempotencyKey, &job.Name, &dsl, &input,
		&job.RequestHash, &status, &job.Attempt, &job.MaxAttempts, &job.TimeoutMS,
		&job.Progress, &result, &job.Error, &job.CancelRequested, &job.WorkerID,
		&job.LeaseExpiresAt, &job.AvailableAt, &job.CreatedAt, &job.UpdatedAt,
		&job.StartedAt, &job.FinishedAt,
	)
	if err != nil {
		return domain.Job{}, err
	}
	job.Status = domain.Status(status)
	if len(dsl) > 0 {
		job.DSL = append(json.RawMessage(nil), dsl...)
	}
	if len(input) > 0 {
		var decoded map[string]domain.InputValue
		if err := json.Unmarshal(input, &decoded); err != nil {
			return domain.Job{}, fmt.Errorf("decode automation job input: %w", err)
		}
		job.Input = decoded
	}
	if len(result) > 0 {
		job.Result = append(json.RawMessage(nil), result...)
	}
	return job, nil
}

// normalizeJobID 把外部输入的 Job ID 归一为 uuid 文本；无法解析的 ID 与不存在
// 等价，避免把 PostgreSQL 的 uuid 转换错误暴露为 500。
func normalizeJobID(jobID string) (string, bool) {
	parsed, err := uuid.Parse(jobID)
	if err != nil {
		return "", false
	}
	return parsed.String(), true
}

// CreateJob 在一个事务中完成主体级幂等检查、在途配额检查与插入。
// advisory lock 按主体串行化并发提交，保证配额与幂等判断不会被并发穿透。
func (r *Repository) CreateJob(ctx context.Context, job domain.Job, quota domain.Quota) (domain.Job, error) {
	dsl := []byte(job.DSL)
	if len(dsl) == 0 {
		dsl = []byte("[]")
	}
	input := job.Input
	if input == nil {
		input = map[string]domain.InputValue{}
	}
	inputJSON, err := json.Marshal(input)
	if err != nil {
		return domain.Job{}, fmt.Errorf("marshal automation job input: %w", err)
	}

	var created domain.Job
	err = dbtx.RunInTx(ctx, r.pool, func(txCtx context.Context) error {
		q := dbtx.From(txCtx, r.pool)
		if _, err := q.Exec(txCtx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, job.PrincipalID); err != nil {
			return fmt.Errorf("lock automation principal quota: %w", err)
		}

		if job.IdempotencyKey != "" {
			existing, err := scanAutomationJob(q.QueryRow(txCtx,
				automationJobSelect+` WHERE principal_id=$1 AND idempotency_key=$2`,
				job.PrincipalID, job.IdempotencyKey))
			if err == nil {
				if existing.RequestHash != job.RequestHash {
					return domain.ErrIdempotencyConflict
				}
				created = existing
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("lookup automation idempotency key: %w", err)
			}
		}

		if quota.MaxActive > 0 {
			var active int
			if err := q.QueryRow(txCtx,
				`SELECT count(*) FROM mw_automation_job
				 WHERE principal_id=$1 AND status IN ('queued', 'running')`,
				job.PrincipalID,
			).Scan(&active); err != nil {
				return fmt.Errorf("count active automation jobs: %w", err)
			}
			if active >= quota.MaxActive {
				return domain.ErrQuotaExceeded
			}
		}

		row := q.QueryRow(txCtx,
			`INSERT INTO mw_automation_job (
				id, principal_id, idempotency_key, name, dsl, input, request_hash, status,
				attempt, max_attempts, timeout_ms, progress, result, error, cancel_requested,
				worker_id, lease_expires_at, available_at, created_at, updated_at, started_at, finished_at
			) VALUES (
				$1::uuid, $2, nullif($3, ''), $4, $5::jsonb, $6::jsonb, $7, $8,
				$9, $10, $11, $12, NULL, '', $13,
				'', NULL, $14, $15, $16, NULL, NULL
			)
			RETURNING `+automationJobColumns,
			job.ID, job.PrincipalID, job.IdempotencyKey, job.Name, string(dsl), string(inputJSON),
			job.RequestHash, string(job.Status), job.Attempt, job.MaxAttempts, job.TimeoutMS,
			job.Progress, job.CancelRequested, job.AvailableAt, job.CreatedAt, job.UpdatedAt,
		)
		inserted, scanErr := scanAutomationJob(row)
		if scanErr != nil {
			if pgerr.IsUniqueViolation(scanErr, idempotencyIndexName) {
				return domain.ErrIdempotencyConflict
			}
			if pgerr.IsUniqueViolation(scanErr) {
				return fmt.Errorf("create automation job: %w", scanErr)
			}
			return fmt.Errorf("create automation job: %w", scanErr)
		}
		created = inserted
		return nil
	})
	if err != nil {
		return domain.Job{}, err
	}
	return created.Clone(), nil
}

// GetJob 返回 Job；不存在（或 ID 不是合法 UUID）返回 ErrNotFound。
func (r *Repository) GetJob(ctx context.Context, jobID string) (domain.Job, error) {
	jobID, ok := normalizeJobID(jobID)
	if !ok {
		return domain.Job{}, domain.ErrNotFound
	}
	job, err := scanAutomationJob(dbtx.From(ctx, r.pool).QueryRow(ctx,
		automationJobSelect+` WHERE id=$1::uuid`, jobID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Job{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Job{}, fmt.Errorf("get automation job: %w", err)
	}
	return job, nil
}

// ListJobs 返回某主体的 Job，按 created_at DESC、id DESC；过滤与分页语义与
// MemoryStore 一致。是否擦除 DSL/input/result 由服务层统一处理。
func (r *Repository) ListJobs(ctx context.Context, principalID string, filter domain.ListFilter) ([]domain.Job, error) {
	normalized, err := filter.Normalize()
	if err != nil {
		return nil, err
	}
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		automationJobSelect+`
		WHERE principal_id=$1 AND ($2='' OR status=$2)
		ORDER BY created_at DESC, id DESC
		LIMIT $3 OFFSET $4`,
		principalID, string(normalized.Status), normalized.Limit, normalized.Offset,
	)
	if err != nil {
		return nil, fmt.Errorf("list automation jobs: %w", err)
	}
	defer rows.Close()

	jobs := make([]domain.Job, 0)
	for rows.Next() {
		job, scanErr := scanAutomationJob(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan automation job: %w", scanErr)
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list automation jobs: %w", err)
	}
	return jobs, nil
}

// ClaimJob 原子领取一个到期 queued Job。候选排序为 available_at、created_at、id，
// 与内存实现一致；SKIP LOCKED 让有界 worker 并发领取时不会互相阻塞或重复领取。
func (r *Repository) ClaimJob(ctx context.Context, workerID string, lease time.Duration, now time.Time) (domain.Job, bool, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`WITH candidate AS (
			SELECT id FROM mw_automation_job
			WHERE status='queued' AND available_at <= $3 AND attempt < max_attempts
			ORDER BY available_at ASC, created_at ASC, id ASC
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE mw_automation_job j
		SET status='running', attempt=j.attempt+1, worker_id=$1,
		    lease_expires_at=$2, available_at=$3, updated_at=$3,
		    started_at=COALESCE(j.started_at,$3), finished_at=NULL,
		    progress=0, result=NULL, error=''
		FROM candidate c WHERE j.id=c.id
		RETURNING `+automationJobColumnsPrefixed,
		workerID, now.Add(lease), now,
	)
	job, err := scanAutomationJob(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Job{}, false, nil
	}
	if err != nil {
		return domain.Job{}, false, fmt.Errorf("claim automation job: %w", err)
	}
	return job, true, nil
}

// HeartbeatJob 仅允许当前 worker 的当前 attempt 更新 running Job 的进度。
// 进度单调不降并夹在 0..100；返回最新行以便 worker 读取 cancel_requested。
func (r *Repository) HeartbeatJob(ctx context.Context, jobID, workerID string, attempt, progress int, now time.Time) (domain.Job, error) {
	normalizedID, ok := normalizeJobID(jobID)
	if !ok {
		return domain.Job{}, domain.ErrNotFound
	}
	q := dbtx.From(ctx, r.pool)
	job, err := scanAutomationJob(q.QueryRow(ctx,
		`UPDATE mw_automation_job
		 SET progress=GREATEST(progress, LEAST(100, GREATEST($4, 0))), updated_at=$5
		 WHERE id=$1::uuid AND status='running' AND worker_id=$2 AND attempt=$3
		 RETURNING `+automationJobColumns,
		normalizedID, workerID, attempt, progress, now,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Job{}, jobNotFoundOrLeaseLost(ctx, q, normalizedID)
	}
	if err != nil {
		return domain.Job{}, fmt.Errorf("heartbeat automation job: %w", err)
	}
	return job, nil
}

// FinishJob 终结当前 worker/attempt 名下的 running Job。若并发 CancelJob 已写入
// cancel_requested，则取消优先：就算执行器报成功/失败，也强制落为 canceled。
func (r *Repository) FinishJob(ctx context.Context, jobID, workerID string, attempt int, status domain.Status, progress int, result json.RawMessage, errMsg string, now time.Time) (domain.Job, error) {
	if status != domain.StatusSucceeded && status != domain.StatusFailed && status != domain.StatusCanceled {
		return domain.Job{}, fmt.Errorf("%w: invalid terminal status %q", domain.ErrInvalidInput, status)
	}
	normalizedID, ok := normalizeJobID(jobID)
	if !ok {
		return domain.Job{}, domain.ErrNotFound
	}
	var resultArg any
	if len(result) > 0 {
		resultArg = string(result)
	}
	q := dbtx.From(ctx, r.pool)
	job, err := scanAutomationJob(q.QueryRow(ctx,
		`UPDATE mw_automation_job
		 SET status=CASE WHEN cancel_requested OR $4='canceled' THEN 'canceled' ELSE $4 END,
		     error=CASE WHEN cancel_requested OR $4='canceled' THEN 'canceled by request'
		                WHEN $4='succeeded' THEN ''
		                ELSE $6 END,
		     result=CASE WHEN cancel_requested OR $4='canceled' THEN NULL ELSE $7::jsonb END,
		     progress=GREATEST(progress, LEAST(100, GREATEST($5, 0))),
		     lease_expires_at=NULL, finished_at=$8, updated_at=$8
		 WHERE id=$1::uuid AND status='running' AND worker_id=$2 AND attempt=$3
		 RETURNING `+automationJobColumns,
		normalizedID, workerID, attempt, string(status), progress, errMsg, resultArg, now,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Job{}, jobNotFoundOrLeaseLost(ctx, q, normalizedID)
	}
	if err != nil {
		return domain.Job{}, fmt.Errorf("finish automation job: %w", err)
	}
	return job, nil
}

// RetryJob 把当前 worker/attempt 名下的 running Job 放回 queued。若期间已有
// 取消请求，则直接落为 canceled（取消优先于重试）。租约/attempt 已失效时返回
// ErrLeaseLost，旧 worker 不能覆盖后来者的状态。
func (r *Repository) RetryJob(ctx context.Context, jobID, workerID string, attempt int, errMsg string, availableAt, now time.Time) (domain.Job, error) {
	normalizedID, ok := normalizeJobID(jobID)
	if !ok {
		return domain.Job{}, domain.ErrNotFound
	}
	q := dbtx.From(ctx, r.pool)
	job, err := scanAutomationJob(q.QueryRow(ctx,
		`UPDATE mw_automation_job
		 SET status=CASE WHEN cancel_requested THEN 'canceled' ELSE 'queued' END,
		     error=CASE WHEN cancel_requested THEN 'canceled by request' ELSE $4 END,
		     worker_id=CASE WHEN cancel_requested THEN worker_id ELSE '' END,
		     available_at=CASE WHEN cancel_requested THEN available_at ELSE $5 END,
		     lease_expires_at=NULL, result=NULL, progress=0,
		     finished_at=CASE WHEN cancel_requested THEN $6::timestamptz ELSE NULL::timestamptz END,
		     updated_at=$6::timestamptz
		 WHERE id=$1::uuid AND status='running' AND worker_id=$2 AND attempt=$3
		 RETURNING `+automationJobColumns,
		normalizedID, workerID, attempt, errMsg, availableAt, now,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Job{}, jobNotFoundOrLeaseLost(ctx, q, normalizedID)
	}
	if err != nil {
		return domain.Job{}, fmt.Errorf("retry automation job: %w", err)
	}
	return job, nil
}

// CancelJob 实现本人取消：queued 立即 canceled；running 只置 cancel_requested；
// 终态幂等返回。事务内对 Job 行加锁，使取消与 worker 的 finish/retry 串行化。
func (r *Repository) CancelJob(ctx context.Context, principalID, jobID string, now time.Time) (domain.Job, error) {
	normalizedID, ok := normalizeJobID(jobID)
	if !ok {
		return domain.Job{}, domain.ErrNotFound
	}
	var result domain.Job
	err := dbtx.RunInTx(ctx, r.pool, func(txCtx context.Context) error {
		q := dbtx.From(txCtx, r.pool)
		job, err := scanAutomationJob(q.QueryRow(txCtx,
			automationJobSelect+` WHERE id=$1::uuid FOR UPDATE`, normalizedID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock automation job for cancel: %w", err)
		}
		if job.PrincipalID != principalID {
			return domain.ErrForbidden
		}
		if job.Status.Terminal() {
			result = job.Clone()
			return nil
		}
		switch job.Status {
		case domain.StatusQueued:
			updated, err := scanAutomationJob(q.QueryRow(txCtx,
				`UPDATE mw_automation_job
				 SET status='canceled', cancel_requested=true, error='canceled by request',
				     worker_id='', lease_expires_at=NULL, available_at=$2, progress=0,
				     result=NULL, finished_at=$2, updated_at=$2
				 WHERE id=$1::uuid
				 RETURNING `+automationJobColumns,
				normalizedID, now,
			))
			if err != nil {
				return fmt.Errorf("cancel queued automation job: %w", err)
			}
			result = updated.Clone()
		case domain.StatusRunning:
			if job.CancelRequested {
				result = job.Clone()
				return nil
			}
			updated, err := scanAutomationJob(q.QueryRow(txCtx,
				`UPDATE mw_automation_job SET cancel_requested=true, updated_at=$2
				 WHERE id=$1::uuid
				 RETURNING `+automationJobColumns,
				normalizedID, now,
			))
			if err != nil {
				return fmt.Errorf("request automation job cancel: %w", err)
			}
			result = updated.Clone()
		default:
			result = job.Clone()
		}
		return nil
	})
	if err != nil {
		return domain.Job{}, err
	}
	return result, nil
}

// RecoverExpired 在事务中挑选并锁定租约到期的 running Job，逐个回收：
// cancel_requested → canceled；attempt >= max_attempts → failed；否则重新 queued。
// 返回顺序为 lease_expires_at、id，与内存实现一致。limit<=0 表示不限制。
func (r *Repository) RecoverExpired(ctx context.Context, now time.Time, limit int) ([]domain.RecoveredJob, error) {
	recovered := make([]domain.RecoveredJob, 0)
	err := dbtx.RunInTx(ctx, r.pool, func(txCtx context.Context) error {
		q := dbtx.From(txCtx, r.pool)
		query := automationJobSelect + `
			WHERE status='running' AND lease_expires_at IS NOT NULL AND lease_expires_at <= $1
			ORDER BY lease_expires_at ASC, id ASC`
		args := []any{now}
		if limit > 0 {
			query += ` LIMIT $2`
			args = append(args, limit)
		}
		query += ` FOR UPDATE SKIP LOCKED`
		rows, err := q.Query(txCtx, query, args...)
		if err != nil {
			return fmt.Errorf("select expired automation jobs: %w", err)
		}
		expired := make([]domain.Job, 0)
		for rows.Next() {
			job, scanErr := scanAutomationJob(rows)
			if scanErr != nil {
				rows.Close()
				return fmt.Errorf("scan expired automation job: %w", scanErr)
			}
			expired = append(expired, job)
		}
		if rowsErr := rows.Err(); rowsErr != nil {
			rows.Close()
			return fmt.Errorf("select expired automation jobs: %w", rowsErr)
		}
		rows.Close()

		for _, job := range expired {
			action := domain.RecoverRetry
			newStatus := domain.StatusQueued
			switch {
			case job.CancelRequested:
				action = domain.RecoverCancel
				newStatus = domain.StatusCanceled
				_, err = q.Exec(txCtx,
					`UPDATE mw_automation_job
					 SET status='canceled', error='canceled by request after lease expiry',
					     lease_expires_at=NULL, result=NULL, progress=0,
					     finished_at=$2, updated_at=$2
					 WHERE id=$1::uuid`,
					job.ID, now)
			case job.Attempt >= job.MaxAttempts:
				action = domain.RecoverFail
				newStatus = domain.StatusFailed
				_, err = q.Exec(txCtx,
					`UPDATE mw_automation_job
					 SET status='failed', error='lease expired; attempts exhausted',
					     lease_expires_at=NULL, result=NULL, progress=0,
					     finished_at=$2, updated_at=$2
					 WHERE id=$1::uuid`,
					job.ID, now)
			default:
				_, err = q.Exec(txCtx,
					`UPDATE mw_automation_job
					 SET status='queued', worker_id='', error='lease expired; requeued',
					     lease_expires_at=NULL, result=NULL, progress=0,
					     available_at=$2, finished_at=NULL, updated_at=$2
					 WHERE id=$1::uuid`,
					job.ID, now)
			}
			if err != nil {
				return fmt.Errorf("recover expired automation job %s: %w", job.ID, err)
			}
			recovered = append(recovered, domain.RecoveredJob{
				JobID:          job.ID,
				PrincipalID:    job.PrincipalID,
				PreviousStatus: domain.StatusRunning,
				Status:         newStatus,
				Attempt:        job.Attempt,
				MaxAttempts:    job.MaxAttempts,
				Action:         action,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return recovered, nil
}

// jobNotFoundOrLeaseLost 在条件 UPDATE 未命中时区分“不存在”与“租约已丢失”。
// 现有接口没有删除 Job 的入口，所以检查期间不存在被删除的并发路径。
func jobNotFoundOrLeaseLost(ctx context.Context, q dbtx.Querier, jobID string) error {
	var exists bool
	if err := q.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM mw_automation_job WHERE id=$1::uuid)`, jobID,
	).Scan(&exists); err != nil {
		return fmt.Errorf("check automation job existence: %w", err)
	}
	if !exists {
		return domain.ErrNotFound
	}
	return domain.ErrLeaseLost
}
