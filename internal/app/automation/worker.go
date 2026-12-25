package automation

import (
	"context"
	"errors"
	"fmt"
	"time"

	audit "github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/automation"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

const (
	maxWorkerConcurrency      = 16
	maxRecoveryBatch          = 500
	defaultRecoveryBatch      = 50
	auditEffectAllow          = audit.EffectAllow
	auditEffectError          = "error"
	auditSeverityInfo         = audit.SeverityInfo
	auditSeverityWarning      = audit.SeverityWarning
	auditSeverityError        = audit.SeverityError
	defaultCancelPollInterval = 10 * time.Millisecond
)

// WorkerOptions 约束单个 worker 的行为。所有字段为零值时都有安全默认值：
// 新生成的 worker id、并发度 1（上限 16）、沿用 Service 的租约、500ms 空闲轮询、
// 10ms 取消轮询、从 250ms 到 30s 的指数退避重试，以及每批 50 个恢复任务（上限 500）。
//
// worker 每次 RunWorkerOnce 最多顺序领取并执行 Concurrency 个任务，RunWorker 反复调用它；
// 设计上每个 worker 进程在有限数量的 goroutine 中运行它。Concurrency 只限制在途任务数，
// 不代表并行吞吐承诺。
type WorkerOptions struct {
	WorkerID           string
	Concurrency        int
	Lease              time.Duration
	PollInterval       time.Duration
	CancelPollInterval time.Duration
	RetryBase          time.Duration
	RetryCap           time.Duration
	RecoveryBatch      int
	OnError            func(error)
}

func (s *Service) normalizeWorkerOptions(opts WorkerOptions) WorkerOptions {
	if opts.WorkerID == "" {
		opts.WorkerID = id.New()
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = 1
	}
	if opts.Concurrency > maxWorkerConcurrency {
		opts.Concurrency = maxWorkerConcurrency
	}
	if opts.Lease <= 0 {
		opts.Lease = s.lease
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = defaultWorkerPoll
	}
	if opts.CancelPollInterval <= 0 {
		opts.CancelPollInterval = defaultCancelPollInterval
	}
	if opts.RetryBase <= 0 {
		opts.RetryBase = defaultRetryBase
	}
	if opts.RetryCap <= 0 {
		opts.RetryCap = defaultRetryCap
	}
	if opts.RetryCap < opts.RetryBase {
		opts.RetryCap = opts.RetryBase
	}
	if opts.RecoveryBatch <= 0 {
		opts.RecoveryBatch = defaultRecoveryBatch
	}
	if opts.RecoveryBatch > maxRecoveryBatch {
		opts.RecoveryBatch = maxRecoveryBatch
	}
	return opts
}

// RunWorker 运行有界的轮询 worker 循环，直到 ctx 被取消；正常关停时返回 nil。
// 状态迁移错误通过 WorkerOptions.OnError（缺省回退到 Service 的 Options.OnError）上报；
// 循环继续运行，单次领取或写入失败不会让 worker 退出。
func (s *Service) RunWorker(ctx context.Context, opts WorkerOptions) error {
	opts = s.normalizeWorkerOptions(opts)
	for {
		if ctx.Err() != nil {
			return nil
		}
		processed, err := s.RunWorkerOnce(ctx, opts)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			s.reportWorkerError(opts, err)
		}
		if processed > 0 && err == nil {
			continue
		}
		timer := time.NewTimer(opts.PollInterval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return nil
		case <-timer.C:
		}
	}
}

// RunWorkerOnce 先恢复过期租约，再领取并执行最多 WorkerOptions.Concurrency 个可执行
// 任务。返回值是本次尝试处理的任务数；返回 nil 错误且处理数为 0 表示队列空闲。
func (s *Service) RunWorkerOnce(ctx context.Context, opts WorkerOptions) (int, error) {
	opts = s.normalizeWorkerOptions(opts)
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	recovered, err := s.store.RecoverExpired(ctx, s.now(), opts.RecoveryBatch)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, fmt.Errorf("recover expired automation jobs: %w", err)
	}
	for _, item := range recovered {
		s.auditRecoveredJob(ctx, item, opts)
	}

	processed := 0
	for processed < opts.Concurrency {
		if ctx.Err() != nil {
			return processed, ctx.Err()
		}
		job, ok, err := s.store.ClaimJob(ctx, opts.WorkerID, opts.Lease, s.now())
		if err != nil {
			if ctx.Err() != nil {
				return processed, ctx.Err()
			}
			return processed, fmt.Errorf("claim automation job: %w", err)
		}
		if !ok {
			break
		}
		processed++
		s.auditWorker(ctx, job, auditActionStarted, auditEffectAllow, auditSeverityInfo,
			"automation job attempt started", map[string]any{
				"attempt":     job.Attempt,
				"maxAttempts": job.MaxAttempts,
				"workerId":    opts.WorkerID,
			}, opts)

		// 与领取竞争发生的取消优先，在任何步骤开始前生效。
		if job.CancelRequested {
			updated, err := s.store.FinishJob(ctx, job.ID, opts.WorkerID, job.Attempt,
				domain.StatusCanceled, 0, nil, "canceled by request", s.now())
			if err != nil {
				if handled := s.handleStateError(ctx, job, opts, "finish-canceled", err); handled != nil {
					return processed, handled
				}
				continue
			}
			s.auditWorker(ctx, updated, auditActionCanceled, auditEffectAllow, auditSeverityInfo,
				"automation job canceled", map[string]any{
					"attempt":  updated.Attempt,
					"progress": updated.Progress,
					"status":   string(updated.Status),
				}, opts)
			continue
		}

		outcome := s.executeJob(ctx, job, opts)
		if err := s.applyOutcome(ctx, job, opts, outcome); err != nil {
			return processed, err
		}
	}
	return processed, nil
}

// applyOutcome 对一次执行结果执行唯一一次终态/重试迁移，并恰好发出一条终态/重试审计事件。
func (s *Service) applyOutcome(ctx context.Context, job domain.Job, opts WorkerOptions, outcome execOutcome) error {
	now := s.now()
	switch outcome.kind {
	case outcomeSucceeded:
		updated, err := s.store.FinishJob(ctx, job.ID, opts.WorkerID, job.Attempt,
			domain.StatusSucceeded, 100, outcome.result, "", now)
		if err != nil {
			return s.handleStateError(ctx, job, opts, "finish-succeeded", err)
		}
		s.auditFinished(ctx, updated, opts, auditActionSucceeded, auditEffectAllow, auditSeverityInfo,
			"automation job succeeded", "")
		return nil

	case outcomeFailed:
		message := outcome.message
		if message == "" {
			message = "automation job failed"
		}
		updated, err := s.store.FinishJob(ctx, job.ID, opts.WorkerID, job.Attempt,
			domain.StatusFailed, outcome.progress, nil, message, now)
		if err != nil {
			return s.handleStateError(ctx, job, opts, "finish-failed", err)
		}
		s.auditFinished(ctx, updated, opts, auditActionFailed, auditEffectError, auditSeverityError,
			message, message)
		return nil

	case outcomeCanceled:
		updated, err := s.store.FinishJob(ctx, job.ID, opts.WorkerID, job.Attempt,
			domain.StatusCanceled, outcome.progress, nil, "canceled by request", now)
		if err != nil {
			return s.handleStateError(ctx, job, opts, "finish-canceled", err)
		}
		s.auditFinished(ctx, updated, opts, auditActionCanceled, auditEffectAllow, auditSeverityInfo,
			"automation job canceled", "")
		return nil

	case outcomeTimeout:
		message := outcome.message
		if message == "" {
			message = fmt.Sprintf("timed out after %dms", job.TimeoutMS)
		}
		if job.Attempt < job.MaxAttempts {
			delay := retryDelay(opts, job.Attempt)
			availableAt := now.Add(delay)
			updated, err := s.store.RetryJob(ctx, job.ID, opts.WorkerID, job.Attempt,
				message, availableAt, now)
			if err != nil {
				return s.handleStateError(ctx, job, opts, "retry", err)
			}
			if updated.Status == domain.StatusCanceled {
				s.auditFinished(ctx, updated, opts, auditActionCanceled, auditEffectAllow, auditSeverityInfo,
					"automation job canceled", "")
				return nil
			}
			s.auditWorker(ctx, updated, auditActionRetry, auditEffectAllow, auditSeverityWarning,
				message, map[string]any{
					"attempt":     updated.Attempt,
					"maxAttempts": updated.MaxAttempts,
					"retryInMs":   delay.Milliseconds(),
					"availableAt": availableAt.UTC().Format(time.RFC3339Nano),
					"status":      string(updated.Status),
				}, opts)
			return nil
		}
		message += "; attempts exhausted"
		updated, err := s.store.FinishJob(ctx, job.ID, opts.WorkerID, job.Attempt,
			domain.StatusFailed, outcome.progress, nil, message, now)
		if err != nil {
			return s.handleStateError(ctx, job, opts, "finish-timeout-exhausted", err)
		}
		s.auditFinished(ctx, updated, opts, auditActionFailed, auditEffectError, auditSeverityError,
			message, message)
		return nil

	case outcomeAborted:
		// 进程正在关停或 worker 上下文已被取消。
		// 有意保留任务为运行中状态：租约到期后由健康 worker 的 RecoverExpired 重新入队（或判失败）。
		auditCtx := ctx
		if ctx.Err() != nil {
			auditCtx = context.WithoutCancel(ctx)
		}
		s.auditWorker(auditCtx, job, auditActionInterrupted, auditEffectError, auditSeverityWarning,
			"automation worker interrupted the attempt; lease recovery will resume it", map[string]any{
				"attempt":  job.Attempt,
				"progress": outcome.progress,
			}, opts)
		return nil

	case outcomeLeaseLost:
		s.auditWorker(ctx, job, auditActionLeaseLost, auditEffectError, auditSeverityWarning,
			"automation job lease is no longer held by this worker; updates stopped", map[string]any{
				"attempt":  job.Attempt,
				"progress": outcome.progress,
			}, opts)
		return nil

	case outcomeStoreError:
		if outcome.err == nil {
			outcome.err = errors.New("unknown automation store error")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("automation job %s state update failed: %w", job.ID, outcome.err)
	default:
		return fmt.Errorf("automation job %s produced an unknown execution outcome", job.ID)
	}
}

// handleStateError 把 ErrLeaseLost 转换为已记审计的空操作（任务现在归其他 worker 或
// 恢复流程所有）。上下文取消错误直接返回使循环停止；其他存储故障返回给 OnError。
func (s *Service) handleStateError(ctx context.Context, job domain.Job, opts WorkerOptions, operation string, err error) error {
	if errors.Is(err, domain.ErrLeaseLost) {
		s.auditWorker(ctx, job, auditActionLeaseLost, auditEffectError, auditSeverityWarning,
			"automation job lease is no longer held by this worker; update ignored", map[string]any{
				"attempt":   job.Attempt,
				"operation": operation,
			}, opts)
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("automation job %s %s: %w", job.ID, operation, err)
}

func (s *Service) auditFinished(ctx context.Context, updated domain.Job, opts WorkerOptions, action, effect string, severity audit.Severity, message, failure string) {
	// 即使当前 worker 正要写入成功/失败，并发取消也可能已把存储状态改为 canceled。
	if updated.Status == domain.StatusCanceled {
		action = auditActionCanceled
		effect = auditEffectAllow
		severity = auditSeverityInfo
		message = "automation job canceled"
		failure = ""
	}
	after := map[string]any{
		"status":      string(updated.Status),
		"attempt":     updated.Attempt,
		"maxAttempts": updated.MaxAttempts,
		"progress":    updated.Progress,
	}
	if failure != "" {
		after["error"] = failure
	}
	s.auditWorker(ctx, updated, action, effect, severity, message, after, opts)
}

func (s *Service) auditRecoveredJob(ctx context.Context, item domain.RecoveredJob, opts WorkerOptions) {
	action := auditActionLeaseRecovered
	effect := auditEffectAllow
	severity := auditSeverityWarning
	message := "expired automation job lease recovered"
	switch item.Action {
	case domain.RecoverRetry:
		message = "expired automation job lease requeued for another attempt"
	case domain.RecoverFail:
		effect = auditEffectError
		severity = auditSeverityError
		message = "expired automation job lease failed after attempts were exhausted"
	case domain.RecoverCancel:
		effect = auditEffectAllow
		severity = auditSeverityInfo
		message = "expired automation job lease completed cancellation requested by its owner"
	}
	s.auditWorker(ctx, domain.Job{ID: item.JobID, PrincipalID: item.PrincipalID}, action, effect, severity,
		message, map[string]any{
			"recoveryAction": string(item.Action),
			"previousStatus": string(item.PreviousStatus),
			"status":         string(item.Status),
			"attempt":        item.Attempt,
			"maxAttempts":    item.MaxAttempts,
		}, opts)
}

func (s *Service) reportWorkerError(opts WorkerOptions, err error) {
	if err == nil {
		return
	}
	if opts.OnError != nil {
		opts.OnError(err)
		return
	}
	s.reportError(err)
}

// workerAudit 是面向执行器的 worker 审计辅助方法别名。
func (s *Service) workerAudit(ctx context.Context, job domain.Job, action, effect string, severity audit.Severity, message string, after map[string]any, opts WorkerOptions) {
	s.auditWorker(ctx, job, action, effect, severity, message, after, opts)
}

// retryDelay 按常规默认配置给出 250ms、500ms……的退避时长，上限为 RetryCap。
// failedAttempt 是刚超时的那次尝试（从 1 开始计数）。
func retryDelay(opts WorkerOptions, failedAttempt int) time.Duration {
	delay := opts.RetryBase
	if delay <= 0 {
		delay = defaultRetryBase
	}
	capDelay := opts.RetryCap
	if capDelay <= 0 {
		capDelay = defaultRetryCap
	}
	if capDelay < delay {
		capDelay = delay
	}
	for i := 1; i < failedAttempt; i++ {
		if delay > capDelay/2 {
			delay = capDelay
			break
		}
		delay *= 2
	}
	if delay > capDelay {
		delay = capDelay
	}
	return delay
}
