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

// WorkerOptions bounds one worker. Every field has a safe default when zero:
// a fresh worker id, concurrency 1 (maximum 16), the service lease, a 500ms
// idle poll, 10ms cancel polling, exponential retry backoff from 250ms to
// 30s, and a 50-job recovery batch (maximum 500).
//
// A worker claims and executes at most Concurrency jobs per RunWorkerOnce
// call, sequentially. RunWorker repeatedly calls it; it is intended to run in
// one bounded goroutine per worker process. Concurrency caps in-flight work,
// it is not a promise of parallel throughput.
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

// RunWorker runs the bounded polling worker loop until ctx is canceled. It
// returns nil on shutdown. Transition errors are reported through
// WorkerOptions.OnError (falling back to Service Options.OnError); the loop
// keeps running so one bad claim or write does not kill the worker.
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

// RunWorkerOnce recovers expired leases, then claims and executes up to
// WorkerOptions.Concurrency eligible jobs. It returns the number of jobs it
// attempted. A nil error with zero processed means the queue is idle.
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

		// A cancel that raced with the claim wins before any step starts.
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

// applyOutcome performs the single terminal/retry transition for an
// execution outcome and emits exactly one terminal/retry audit event.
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
		// The process is shutting down or the worker context was canceled.
		// Deliberately leave the job running: its lease expires and
		// RecoverExpired requeues (or fails) it on a healthy worker.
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

// handleStateError converts ErrLeaseLost to an audited no-op (another worker
// or recovery owns the job now). Context cancellation is returned so the
// worker loop stops; any other store failure is returned for OnError.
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
	// A concurrent cancellation may have forced the stored status to
	// canceled even though this worker was finishing succeeded/failed.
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

// workerAudit is the executor-facing name for the worker audit helper.
func (s *Service) workerAudit(ctx context.Context, job domain.Job, action, effect string, severity audit.Severity, message string, after map[string]any, opts WorkerOptions) {
	s.auditWorker(ctx, job, action, effect, severity, message, after, opts)
}

// retryDelay gives 250ms, 500ms, ... capped at RetryCap for the regular
// defaults. failedAttempt is the 1-based attempt that just timed out.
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
