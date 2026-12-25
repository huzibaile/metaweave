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

// AuditWriter 是自动化事件的可选审计接收端。它与共享审计应用服务的 Write
// 方法签名一致，接线时可以直接传入：appautomation.NewService(store, auditService, opts)。
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// Options 配置 Service。Now 为零值时使用 time.Now。MaxActiveJobs 默认取
// domain.MaxActivePerOwner，只统计排队中/运行中的任务，不含终态历史。
// Lease 既是授予 worker 的租约时长，也是统计活动任务时的回看窗口（租约已过期的
// 运行中任务不再占用自动化配额）。
type Options struct {
	Now           func() time.Time
	MaxActiveJobs int
	Lease         time.Duration
	OnError       func(error)
}

// Service 负责任务提交、归属校验、取消与审计。所有状态迁移都委托给 domain.Store，
// 其实现必须保证条件迁移是原子的。
type Service struct {
	store         domain.Store
	audit         AuditWriter
	nowFn         func() time.Time
	maxActiveJobs int
	lease         time.Duration
	onError       func(error)
}

// NewService 构造自动化 Service。audit writer 为 nil 时不投递审计；
// 生产接线应传入共享审计写入器。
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

// SubmitRequest 是任务提交中由调用方控制的字段部分。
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

// Submit 校验并入队一个任务。同一主体携带相同非空幂等键和相同请求的重复调用
// 会返回原任务（即使原任务已进入终态）。同一幂等键用于不同请求或输入时返回
// domain.ErrIdempotencyConflict。每个主体最多允许 MaxActiveJobs 个排队中/运行中任务。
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

// Get 仅在任务属于 principalID 时返回。访问他人任务会记录越权审计并返回 ErrForbidden。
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

// List 只返回 principalID 的任务，按时间倒序排列。列表响应省略 DSL、输入和结果载荷。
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

// Cancel 取消 principalID 的一个任务。排队中的任务立即取消；运行中的任务只置
// cancel_requested 标志，在 worker 下一个检查点停止。终态任务原样返回。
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

// writeAudit 填充调用方未设置的字段并把记录交给配置的写入器。审计只是观测通道，
// 绝不改变已提交的任务状态迁移；失败通过 Options.OnError 上报。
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
