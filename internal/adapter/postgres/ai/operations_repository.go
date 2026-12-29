package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	domain "github.com/huzibaile/metaweave/internal/domain/ai"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/pgerr"
)

const asyncJobSelect = `SELECT id::text, action_id::text, action_name, principal_id,
	COALESCE(idempotency_key, ''), status, attempts, max_attempts, confirmed,
	input_hash, input_payload, COALESCE(invocation_id::text, ''), lease_owner,
	lease_expires_at, available_at, last_error, input_tokens, output_tokens,
	created_at, updated_at, started_at, finished_at
	FROM mw_ai_async_job`

func scanAsyncJob(row interface{ Scan(...any) error }) (*domain.AsyncJob, error) {
	var (
		job     domain.AsyncJob
		status  string
		payload []byte
	)
	err := row.Scan(
		&job.ID, &job.ActionID, &job.ActionName, &job.PrincipalID,
		&job.IdempotencyKey, &status, &job.Attempts, &job.MaxAttempts, &job.Confirmed,
		&job.InputHash, &payload, &job.InvocationID, &job.LeaseOwner,
		&job.LeaseExpiresAt, &job.AvailableAt, &job.LastError, &job.InputTokens, &job.OutputTokens,
		&job.CreatedAt, &job.UpdatedAt, &job.StartedAt, &job.FinishedAt,
	)
	if err != nil {
		return nil, err
	}
	job.Status = domain.JobStatus(status)
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &job.Input); err != nil {
			return nil, fmt.Errorf("decode ai async job input: %w", err)
		}
	}
	return &job, nil
}

// CreateJob 持久化异步任务；非空幂等键在同一动作内唯一。
func (r *Repository) CreateJob(ctx context.Context, job *domain.AsyncJob) error {
	var payload any
	if job.Input != nil {
		encoded, err := json.Marshal(job.Input)
		if err != nil {
			return fmt.Errorf("marshal ai async job input: %w", err)
		}
		payload = encoded
	}
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_ai_async_job (
			id, action_id, action_name, principal_id, idempotency_key, status,
			attempts, max_attempts, confirmed, input_hash, input_payload,
			available_at, created_at, updated_at
		) VALUES ($1::uuid,$2::uuid,$3,$4,nullif($5,''),$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		job.ID, job.ActionID, job.ActionName, job.PrincipalID, job.IdempotencyKey,
		string(job.Status), job.Attempts, job.MaxAttempts, job.Confirmed,
		job.InputHash, payload, job.AvailableAt, job.CreatedAt, job.UpdatedAt,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "mw_ai_async_job_idempotency_idx") {
			return domain.ErrIdempotencyConflict
		}
		return fmt.Errorf("create ai async job: %w", err)
	}
	return nil
}

// GetJobByID 返回指定任务；不存在返回 (nil, nil)。
func (r *Repository) GetJobByID(ctx context.Context, id string) (*domain.AsyncJob, error) {
	job, err := scanAsyncJob(dbtx.From(ctx, r.pool).QueryRow(ctx, asyncJobSelect+` WHERE id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ai async job: %w", err)
	}
	return job, nil
}

// GetJobByKey 返回同一动作下幂等键对应的任务；不存在返回 (nil, nil)。
func (r *Repository) GetJobByKey(ctx context.Context, actionID, idempotencyKey string) (*domain.AsyncJob, error) {
	job, err := scanAsyncJob(dbtx.From(ctx, r.pool).QueryRow(ctx,
		asyncJobSelect+` WHERE action_id=$1::uuid AND idempotency_key=$2`, actionID, idempotencyKey))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ai async job by key: %w", err)
	}
	return job, nil
}

// ListJobs 按过滤条件返回最近的任务，不含输入负载。
func (r *Repository) ListJobs(ctx context.Context, filter domain.JobFilter) ([]domain.AsyncJob, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		asyncJobSelect+` WHERE ($1='' OR status=$1) AND ($2='' OR action_name=$2)
		ORDER BY created_at DESC LIMIT $3`,
		string(filter.Status), filter.ActionName, limit)
	if err != nil {
		return nil, fmt.Errorf("list ai async jobs: %w", err)
	}
	defer rows.Close()
	jobs := make([]domain.AsyncJob, 0, limit)
	for rows.Next() {
		job, scanErr := scanAsyncJob(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan ai async job: %w", scanErr)
		}
		jobs = append(jobs, *job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ai async jobs: %w", err)
	}
	return jobs, nil
}

// ClaimJob 原子领取一个可执行任务：排队到期任务或租约过期的运行中任务。
//
// 租约过期且已达重试上限的任务先置为 failed 并擦除负载；领取时
// attempts 加一并写入新的租约持有者与到期时间。
func (r *Repository) ClaimJob(ctx context.Context, workerID string, lease time.Duration, now time.Time) (*domain.AsyncJob, error) {
	var claimed *domain.AsyncJob
	err := dbtx.RunInTx(ctx, r.pool, func(txCtx context.Context) error {
		q := dbtx.From(txCtx, r.pool)
		if _, err := q.Exec(txCtx,
			`UPDATE mw_ai_async_job
			 SET status='failed', lease_owner='', lease_expires_at=NULL, input_payload=NULL,
			     last_error=CASE WHEN last_error='' THEN 'lease expired and retries exhausted' ELSE last_error END,
			     finished_at=$1, updated_at=$1
			 WHERE status='running' AND lease_expires_at IS NOT NULL
			   AND lease_expires_at <= $1 AND attempts >= max_attempts`, now); err != nil {
			return fmt.Errorf("expire ai async jobs: %w", err)
		}
		row := q.QueryRow(txCtx,
			`WITH candidate AS (
				SELECT id FROM mw_ai_async_job
				WHERE attempts < max_attempts
				  AND ((status='queued' AND available_at <= $3)
				    OR (status='running' AND lease_expires_at IS NOT NULL AND lease_expires_at <= $3))
				ORDER BY available_at ASC, created_at ASC
				FOR UPDATE SKIP LOCKED
				LIMIT 1
			)
			UPDATE mw_ai_async_job j
			SET status='running', attempts=j.attempts+1, lease_owner=$1,
			    lease_expires_at=$2, started_at=COALESCE(j.started_at,$3), updated_at=$3
			FROM candidate c WHERE j.id=c.id
			RETURNING j.id::text, j.action_id::text, j.action_name, j.principal_id,
				COALESCE(j.idempotency_key,''), j.status, j.attempts, j.max_attempts, j.confirmed,
				j.input_hash, j.input_payload, COALESCE(j.invocation_id::text,''), j.lease_owner,
				j.lease_expires_at, j.available_at, j.last_error, j.input_tokens, j.output_tokens,
				j.created_at, j.updated_at, j.started_at, j.finished_at`,
			workerID, now.Add(lease), now)
		job, scanErr := scanAsyncJob(row)
		if errors.Is(scanErr, pgx.ErrNoRows) {
			return nil
		}
		if scanErr != nil {
			return fmt.Errorf("claim ai async job: %w", scanErr)
		}
		claimed = job
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// RetryJob 在租约仍属于当前执行者且为本次领取的尝试时写入重试结果。
// attempts 由领取时递增，重试本身不再递增。
func (r *Repository) RetryJob(ctx context.Context, id, workerID string, attempts int, invocationID, errMsg string, inputTokens, outputTokens int, availableAt, now time.Time) error {
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_ai_async_job
		 SET status='queued', lease_owner='', lease_expires_at=NULL,
		     invocation_id=nullif($4,'')::uuid, last_error=$5, input_tokens=$6, output_tokens=$7,
		     available_at=$8, updated_at=$9
		 WHERE id=$1::uuid AND status='running' AND lease_owner=$2 AND attempts=$3
		   AND attempts < max_attempts`,
		id, workerID, attempts, invocationID, errMsg, inputTokens, outputTokens, availableAt, now)
	if err != nil {
		return fmt.Errorf("retry ai async job: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrJobLeaseLost
	}
	return nil
}

// CompleteJob 写入任务的终态结果并擦除输入负载。
// attempts 用于防止旧租约执行者覆盖已被重新领取的任务。
func (r *Repository) CompleteJob(ctx context.Context, id, workerID string, attempts int, status domain.JobStatus, invocationID, errMsg string, inputTokens, outputTokens int, now time.Time) error {
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_ai_async_job
		 SET status=$4, lease_owner='', lease_expires_at=NULL, input_payload=NULL,
		     invocation_id=nullif($5,'')::uuid, last_error=$6, input_tokens=$7, output_tokens=$8,
		     finished_at=$9, updated_at=$9
		 WHERE id=$1::uuid AND status='running' AND lease_owner=$2 AND attempts=$3`,
		id, workerID, attempts, string(status), invocationID, errMsg, inputTokens, outputTokens, now)
	if err != nil {
		return fmt.Errorf("complete ai async job: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrJobLeaseLost
	}
	return nil
}

// CountJobsByStatus 返回各状态任务数量，供积压指标使用。
func (r *Repository) CountJobsByStatus(ctx context.Context) (map[domain.JobStatus]int, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT status, count(*) FROM mw_ai_async_job
		 WHERE status IN ('queued','running','succeeded','failed') GROUP BY status`)
	if err != nil {
		return nil, fmt.Errorf("count ai async jobs: %w", err)
	}
	defer rows.Close()
	counts := map[domain.JobStatus]int{}
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, fmt.Errorf("scan ai async job count: %w", err)
		}
		counts[domain.JobStatus(status)] = count
	}
	return counts, rows.Err()
}

// CreateEvalRun 持久化一次离线评测留存。
func (r *Repository) CreateEvalRun(ctx context.Context, run *domain.EvalRun) error {
	report := run.Report
	if len(report) == 0 {
		report = json.RawMessage(`{}`)
	}
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO mw_ai_eval_run (
			id, suite, capability, version, provider, model, started_at,
			total, passed, failed, pass_rate, avg_latency_ms,
			input_tokens, output_tokens, cost_micro_usd, report, created_at
		) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		run.ID, run.Suite, run.Capability, run.Version, run.Provider, run.Model, run.StartedAt,
		run.Total, run.Passed, run.Failed, run.PassRate, run.AvgLatencyMs,
		run.InputTokens, run.OutputTokens, run.CostMicroUSD, string(report), run.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("create ai eval run: %w", err)
	}
	return nil
}

// ListEvalRuns 返回符合条件的评测留存，按开始时间倒序。
func (r *Repository) ListEvalRuns(ctx context.Context, filter domain.EvalRunFilter) ([]domain.EvalRun, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 5000 {
		limit = 2000
	}
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id::text, suite, capability, version, provider, model, started_at,
			total, passed, failed, pass_rate, avg_latency_ms,
			input_tokens, output_tokens, cost_micro_usd, report, created_at
		 FROM mw_ai_eval_run
		 WHERE ($1='' OR suite=$1) AND ($2='' OR version=$2)
		   AND ($3='' OR capability=$3) AND started_at >= $4
		 ORDER BY started_at DESC LIMIT $5`,
		filter.Suite, filter.Version, filter.Capability, filter.Since, limit)
	if err != nil {
		return nil, fmt.Errorf("list ai eval runs: %w", err)
	}
	defer rows.Close()
	runs := make([]domain.EvalRun, 0, 32)
	for rows.Next() {
		var (
			run    domain.EvalRun
			report []byte
		)
		if err := rows.Scan(
			&run.ID, &run.Suite, &run.Capability, &run.Version, &run.Provider, &run.Model, &run.StartedAt,
			&run.Total, &run.Passed, &run.Failed, &run.PassRate, &run.AvgLatencyMs,
			&run.InputTokens, &run.OutputTokens, &run.CostMicroUSD, &report, &run.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan ai eval run: %w", err)
		}
		if len(report) > 0 {
			run.Report = json.RawMessage(report)
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ai eval runs: %w", err)
	}
	return runs, nil
}
