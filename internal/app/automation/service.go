package automation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	audit "github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/automation"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

const (
	engineVersion = "automation-dsl-v1"

	defaultLease      = 2 * time.Minute
	defaultWorkerPoll = 500 * time.Millisecond
	defaultCancelPoll = 10 * time.Millisecond
	defaultRetryBase  = 250 * time.Millisecond
	defaultRetryCap   = 30 * time.Second

	resourceKindAutomationJob = "automation_job"
	auditActionSubmit         = "automation.job.submit"
	auditActionCancel         = "automation.job.cancel"
	auditActionStarted        = "automation.job.started"
	auditActionProgress       = "automation.job.progress"
	auditActionSucceeded      = "automation.job.succeeded"
	auditActionFailed         = "automation.job.failed"
	auditActionCanceled       = "automation.job.canceled"
	auditActionRetry          = "automation.job.retry"
	auditActionLeaseRecovered = "automation.job.lease_recovered"
	auditActionLeaseLost      = "automation.job.lease_lost"
	auditActionInterrupted    = "automation.job.interrupted"
)

// AuditWriter is the optional audit sink for automation events. It matches
// the Write method of the shared audit application service, so wiring can
// pass that service directly: appautomation.NewService(store, auditService, opts).
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// Options configures a Service. A zero Now uses time.Now. MaxActiveJobs
// defaults to domain.MaxActivePerOwner; it bounds only queued/running jobs,
// not terminal history. Lease is both the lease granted to workers and the
// lookback window used when counting active jobs (a running job whose lease
// has already expired no longer consumes automation quota).
type Options struct {
	Now           func() time.Time
	MaxActiveJobs int
	Lease         time.Duration
	OnError       func(error)
}

// Service owns submission, ownership checks, cancellation and job auditing.
// All state transitions are delegated to domain.Store; implementations must
// make the conditional transitions atomic.
type Service struct {
	store         domain.Store
	audit         AuditWriter
	nowFn         func() time.Time
	maxActiveJobs int
	lease         time.Duration
	onError       func(error)
}

// NewService builds an automation Service. A nil audit writer disables audit
// delivery; production wiring should pass the shared audit writer.
func NewService(store domain.Store, writer AuditWriter, options Options) *Service {
	nowFn := options.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	maxActive := options.MaxActiveJobs
	if maxActive <= 0 {
		maxActive = domain.MaxActivePerOwner
	}
	lease := options.Lease
	if lease <= 0 {
		lease = defaultLease
	}
	return &Service{
		store:         store,
		audit:         writer,
		nowFn:         nowFn,
		maxActiveJobs: maxActive,
		lease:         lease,
		onError:       options.OnError,
	}
}

// SubmitRequest is the caller-controlled portion of a job submission.
type SubmitRequest struct {
	Name        string                     `json:"name"`
	DSL         json.RawMessage            `json:"dsl"`
	Input       map[string]json.RawMessage `json:"input,omitempty"`
	MaxAttempts int                        `json:"maxAttempts,omitempty"`
	TimeoutMS   int64                      `json:"timeoutMs,omitempty"`
}

func (s *Service) now() time.Time {
	return s.nowFn()
}

// Submit validates and enqueues a job. A repeated call by the same principal
// with the same nonempty idempotency key and identical request returns the
// original job (even if it has already reached a terminal state). Reusing the
// key for a different request or input returns domain.ErrIdempotencyConflict.
// At most MaxActiveJobs queued/running jobs are allowed per principal.
func (s *Service) Submit(ctx context.Context, principalID, idempotencyKey string, request SubmitRequest) (*domain.Job, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	principalID = strings.TrimSpace(principalID)
	key := strings.TrimSpace(idempotencyKey)
	now := s.now()

	deny := func(err error) (*domain.Job, error) {
		s.auditBestEffort(ctx, audit.Record{
			PrincipalID:  principalID,
			Action:       auditActionSubmit,
			ResourceKind: resourceKindAutomationJob,
			Effect:       "deny",
			Severity:     audit.SeverityWarning,
			Outcome:      "deny",
			Message:      err.Error(),
			After: map[string]any{
				"idempotencyKey": key,
			},
		})
		return nil, err
	}

	if principalID == "" {
		return deny(fmt.Errorf("%w: principal is required", domain.ErrInvalidInput))
	}
	if key != "" && len(key) > domain.MaxIdempotencyKey {
		return deny(fmt.Errorf("%w: idempotency key exceeds %d bytes", domain.ErrInvalidInput, domain.MaxIdempotencyKey))
	}
	name := strings.TrimSpace(request.Name)
	if name == "" {
		return deny(fmt.Errorf("%w: name is required", domain.ErrInvalidInput))
	}
	if len(name) > domain.MaxNameBytes {
		return deny(fmt.Errorf("%w: name exceeds %d bytes", domain.ErrInvalidInput, domain.MaxNameBytes))
	}
	maxAttempts := request.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = domain.MinAttempts
	}
	if maxAttempts < domain.MinAttempts || maxAttempts > domain.MaxAttempts {
		return deny(fmt.Errorf("%w: maxAttempts must be between %d and %d", domain.ErrInvalidInput, domain.MinAttempts, domain.MaxAttempts))
	}
	timeoutMS := request.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = domain.DefaultTimeoutMS
	}
	if timeoutMS < 1 || timeoutMS > domain.MaxTimeoutMS {
		return deny(fmt.Errorf("%w: timeoutMs must be between 1 and %d", domain.ErrInvalidInput, domain.MaxTimeoutMS))
	}

	program, err := domain.ParseDSL(request.DSL)
	if err != nil {
		return deny(err)
	}
	if len(request.Input) > domain.MaxInputKeys {
		return deny(fmt.Errorf("%w: input has too many keys", domain.ErrInvalidInput))
	}
	inputs, err := domain.ParseInput(request.Input)
	if err != nil {
		return deny(err)
	}
	if err := program.ValidateInputs(inputs); err != nil {
		return deny(err)
	}
	canonicalDSL, err := program.Marshal()
	if err != nil {
		return deny(err)
	}
	requestHash, err := fingerprint(name, canonicalDSL, inputs, maxAttempts, timeoutMS)
	if err != nil {
		return deny(fmt.Errorf("automation: fingerprint request: %w", err))
	}

	job := domain.Job{
		ID:             id.New(),
		PrincipalID:    principalID,
		IdempotencyKey: key,
		Name:           name,
		DSL:            canonicalDSL,
		Input:          inputs,
		RequestHash:    requestHash,
		Status:         domain.StatusQueued,
		Attempt:        0,
		MaxAttempts:    maxAttempts,
		TimeoutMS:      timeoutMS,
		Progress:       0,
		AvailableAt:    now,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	created, err := s.store.CreateJob(ctx, job, domain.Quota{
		MaxActive: s.maxActiveJobs,
	})
	if err != nil {
		if errors.Is(err, domain.ErrInvalidInput) ||
			errors.Is(err, domain.ErrQuotaExceeded) ||
			errors.Is(err, domain.ErrIdempotencyConflict) {
			return deny(err)
		}
		return nil, err
	}

	action := auditActionSubmit
	message := "automation job queued"
	if created.ID != job.ID {
		action = auditActionSubmit + "_replay"
		message = "idempotent replay returned the existing automation job"
	}
	s.auditBestEffort(ctx, audit.Record{
		PrincipalID:  created.PrincipalID,
		Action:       action,
		ResourceKind: resourceKindAutomationJob,
		ResourceID:   created.ID,
		Effect:       audit.EffectAllow,
		Severity:     audit.SeverityInfo,
		Outcome:      "allow",
		Message:      message,
		After: map[string]any{
			"idempotencyKey":    key,
			"status":            string(created.Status),
			"attempt":           created.Attempt,
			"maxAttempts":       created.MaxAttempts,
			"timeoutMs":         created.TimeoutMS,
			"maxActivePerOwner": s.maxActiveJobs,
		},
	})
	return &created, nil
}

// Get returns a job only when it belongs to principalID. Access to another
// principal's job is reported as a forbidden audit event and ErrForbidden.
func (s *Service) Get(ctx context.Context, principalID, jobID string) (*domain.Job, error) {
	job, err := s.store.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if job.PrincipalID != principalID {
		s.auditBestEffort(ctx, audit.Record{
			PrincipalID:  principalID,
			Action:       "automation.job.get",
			ResourceKind: resourceKindAutomationJob,
			ResourceID:   jobID,
			Effect:       "deny",
			Severity:     audit.SeverityWarning,
			Outcome:      "deny",
			Message:      "automation job belongs to another principal",
		})
		return nil, domain.ErrForbidden
	}
	return &job, nil
}

// List returns only principalID's jobs, newest first. DSL, input and result
// payloads are omitted from list responses.
func (s *Service) List(ctx context.Context, principalID string, filter domain.ListFilter) ([]domain.Job, error) {
	normalized, err := filter.Normalize()
	if err != nil {
		return nil, err
	}
	jobs, err := s.store.ListJobs(ctx, principalID, normalized)
	if err != nil {
		return nil, err
	}
	for i := range jobs {
		jobs[i].DSL = nil
		jobs[i].Input = nil
		jobs[i].Result = nil
	}
	if jobs == nil {
		jobs = make([]domain.Job, 0)
	}
	return jobs, nil
}

// Cancel cancels one of principalID's jobs. Queued jobs are canceled
// immediately; running jobs only get cancel_requested set and stop at the
// worker's next checkpoint. Terminal jobs are returned unchanged.
func (s *Service) Cancel(ctx context.Context, principalID, jobID string) (*domain.Job, error) {
	updated, err := s.store.CancelJob(ctx, principalID, jobID, s.now())
	if err != nil {
		if errors.Is(err, domain.ErrForbidden) {
			s.auditBestEffort(ctx, audit.Record{
				PrincipalID:  principalID,
				Action:       auditActionCancel,
				ResourceKind: resourceKindAutomationJob,
				ResourceID:   jobID,
				Effect:       "deny",
				Severity:     audit.SeverityWarning,
				Outcome:      "deny",
				Message:      "automation job belongs to another principal",
			})
		}
		return nil, err
	}
	action := auditActionCanceled
	message := "automation job canceled"
	switch {
	case updated.Status == domain.StatusRunning && updated.CancelRequested:
		action = auditActionCancel + "_requested"
		message = "automation job cancellation requested; worker will stop at its next checkpoint"
	case !updated.Status.Terminal():
		action = auditActionCancel + "_ignored"
		message = "automation job could not be canceled"
	case updated.Status != domain.StatusCanceled:
		action = auditActionCancel + "_ignored"
		message = "automation job already reached a terminal state; cancellation ignored"
	}
	s.auditBestEffort(ctx, audit.Record{
		PrincipalID:  principalID,
		Action:       action,
		ResourceKind: resourceKindAutomationJob,
		ResourceID:   updated.ID,
		Effect:       audit.EffectAllow,
		Severity:     audit.SeverityInfo,
		Outcome:      "allow",
		Message:      message,
		After: map[string]any{
			"status":          string(updated.Status),
			"cancelRequested": updated.CancelRequested,
		},
	})
	return &updated, nil
}

// writeAudit fills the fields the caller did not set and hands the record to
// the configured writer. Audit is an observation channel and never changes a
// committed job transition; failures are reported through Options.OnError.
func (s *Service) writeAudit(ctx context.Context, record audit.Record) error {
	if s.audit == nil {
		return nil
	}
	if record.ID == "" {
		record.ID = id.New()
	}
	if record.Timestamp.IsZero() {
		record.Timestamp = s.now()
	}
	return s.audit.Write(ctx, record)
}

func (s *Service) reportError(err error) {
	if err != nil && s.onError != nil {
		s.onError(err)
	}
}

func (s *Service) auditBestEffort(ctx context.Context, record audit.Record) {
	if err := s.writeAudit(ctx, record); err != nil {
		s.reportError(err)
	}
}

func (s *Service) auditWorker(ctx context.Context, job domain.Job, action, effect string, severity audit.Severity, message string, after map[string]any, opts WorkerOptions) {
	err := s.writeAudit(ctx, audit.Record{
		PrincipalID:  job.PrincipalID,
		Action:       action,
		ResourceKind: resourceKindAutomationJob,
		ResourceID:   job.ID,
		Effect:       effect,
		Severity:     severity,
		Outcome:      effect,
		Message:      message,
		After:        after,
	})
	if err != nil {
		if opts.OnError != nil {
			opts.OnError(err)
		} else {
			s.reportError(err)
		}
	}
}

func fingerprint(name string, canonicalDSL []byte, inputs map[string]domain.InputValue, maxAttempts int, timeoutMS int64) (string, error) {
	payload := struct {
		EngineVersion string                       `json:"engineVersion"`
		Name          string                       `json:"name"`
		DSL           json.RawMessage              `json:"dsl"`
		Input         map[string]domain.InputValue `json:"input,omitempty"`
		MaxAttempts   int                          `json:"maxAttempts"`
		TimeoutMS     int64                        `json:"timeoutMs"`
	}{
		EngineVersion: engineVersion,
		Name:          name,
		DSL:           canonicalDSL,
		Input:         inputs,
		MaxAttempts:   maxAttempts,
		TimeoutMS:     timeoutMS,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
