package ai

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/ai"
	"github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// OperationsStore 是 AI 异步任务与评测留存的持久化接口（DEF-049）。
// 由 PostgreSQL 仓储实现；测试可用内存假实现替换。
type OperationsStore interface {
	CreateJob(ctx context.Context, job *domain.AsyncJob) error
	GetJobByID(ctx context.Context, id string) (*domain.AsyncJob, error)
	GetJobByKey(ctx context.Context, actionID, idempotencyKey string) (*domain.AsyncJob, error)
	ListJobs(ctx context.Context, filter domain.JobFilter) ([]domain.AsyncJob, error)
	ClaimJob(ctx context.Context, workerID string, lease time.Duration, now time.Time) (*domain.AsyncJob, error)
	RetryJob(ctx context.Context, id, workerID string, attempts int, invocationID, errMsg string, inputTokens, outputTokens int, availableAt, now time.Time) error
	CompleteJob(ctx context.Context, id, workerID string, attempts int, status domain.JobStatus, invocationID, errMsg string, inputTokens, outputTokens int, now time.Time) error
	CountJobsByStatus(ctx context.Context) (map[domain.JobStatus]int, error)
	CreateEvalRun(ctx context.Context, run *domain.EvalRun) error
	ListEvalRuns(ctx context.Context, filter domain.EvalRunFilter) ([]domain.EvalRun, error)
}

// WithOperations 注入异步任务与评测留存存储；为空时相关端点返回不可用。
func WithOperations(store OperationsStore) Option {
	return func(s *Service) {
		if store != nil {
			s.ops = store
		}
	}
}

// metricObserver 是可选的直方图指标能力。
type metricObserver interface {
	Observe(name, help string, v float64, labels map[string]string)
}

// metricGauge 是可选的 gauge 指标能力。
type metricGauge interface {
	Set(name, help string, v float64, labels map[string]string)
}

// WorkerOptions 配置异步任务执行者。
type WorkerOptions struct {
	WorkerID  string
	Lease     time.Duration
	Poll      time.Duration
	RetryBase time.Duration
	RetryCap  time.Duration
}

const (
	defaultJobLease  = 90 * time.Second
	defaultJobPoll   = 2 * time.Second
	defaultRetryBase = time.Second
	defaultRetryCap  = 30 * time.Second
	maxJobIDBytes    = 128
	maxJobErrorBytes = 512
)

func normalizeWorkerOptions(opts WorkerOptions) WorkerOptions {
	if strings.TrimSpace(opts.WorkerID) == "" {
		opts.WorkerID = "worker-" + id.New()
	}
	if opts.Lease <= 0 {
		opts.Lease = defaultJobLease
	}
	if opts.Poll <= 0 {
		opts.Poll = defaultJobPoll
	}
	if opts.RetryBase <= 0 {
		opts.RetryBase = defaultRetryBase
	}
	if opts.RetryCap <= 0 {
		opts.RetryCap = defaultRetryCap
	}
	return opts
}

// Enqueue 校验权限与输入后创建一个持久化异步 AI 任务。
//
// 幂等键在同一动作内唯一；重复提交返回已存在的任务（无论其状态）。
func (s *Service) Enqueue(ctx context.Context, name, idempotencyKey, principalID string, input map[string]any, confirmed bool) (*domain.AsyncJob, error) {
	if s.ops == nil {
		return nil, ErrOperationsUnavailable
	}
	if len(idempotencyKey) > maxJobIDBytes {
		return nil, fmt.Errorf("%w: 幂等键长度不能超过 128", domain.ErrInvalidInput)
	}
	definition, err := s.repo.GetActionByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if definition == nil {
		return nil, domain.ErrNotFound
	}
	if !definition.Enabled {
		return nil, domain.ErrDisabled
	}
	decision, err := s.permission.Decide(ctx, principalID, definition.ResourceID, definition.Permission)
	if err != nil {
		return nil, fmt.Errorf("判定 AI 动作权限: %w", err)
	}
	if !decision.Allowed {
		_ = s.writeAudit(ctx, principalID, "ai.job.enqueue", definition.ID, audit.EffectDeny, "warning", "ai async job not permitted", nil)
		return nil, domain.ErrForbidden
	}
	if definition.RequiresConfirmation && !confirmed {
		_ = s.writeAudit(ctx, principalID, "ai.job.enqueue", definition.ID, audit.EffectDeny, "warning", "ai async job requires human confirmation", nil)
		return nil, domain.ErrConfirmationRequired
	}
	if err := validateSchema(definition.InputSchema, input); err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrInvalidInput, err)
	}
	if idempotencyKey != "" {
		existing, err := s.ops.GetJobByKey(ctx, definition.ID, idempotencyKey)
		if err != nil {
			return nil, err
		}
		if existing != nil {
			return existing, nil
		}
	}
	maxAttempts := definition.MaxRetries + 1
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if maxAttempts > 4 {
		maxAttempts = 4
	}
	now := s.now()
	job := &domain.AsyncJob{
		ID:             id.New(),
		ActionID:       definition.ID,
		ActionName:     definition.Name,
		PrincipalID:    principalID,
		IdempotencyKey: idempotencyKey,
		Status:         domain.JobQueued,
		MaxAttempts:    maxAttempts,
		Confirmed:      confirmed,
		Input:          input,
		InputHash:      hashInput(input),
		AvailableAt:    now,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	err = dbtx.RunInTxOn(ctx, s.ops, func(ctx context.Context) error {
		if err := s.ops.CreateJob(ctx, job); err != nil {
			return err
		}
		return s.writeAudit(ctx, principalID, "ai.job.enqueue", definition.ID, audit.EffectAllow, "info",
			"ai async job enqueued", map[string]any{
				"job_id":       job.ID,
				"action":       job.ActionName,
				"max_attempts": job.MaxAttempts,
				"input_hash":   job.InputHash,
			})
	})
	if err != nil {
		if errors.Is(err, domain.ErrIdempotencyConflict) && idempotencyKey != "" {
			existing, getErr := s.ops.GetJobByKey(ctx, definition.ID, idempotencyKey)
			if getErr == nil && existing != nil {
				return existing, nil
			}
		}
		return nil, err
	}
	s.refreshQueueGauges(ctx)
	return job, nil
}

// ErrOperationsUnavailable 表示未配置 AI 异步任务存储。
var ErrOperationsUnavailable = errors.New("ai operations storage unavailable")

// GetJob 返回任务状态；普通主体只能读取自己提交的任务。
func (s *Service) GetJob(ctx context.Context, jobID, principalID string) (*domain.AsyncJob, error) {
	if s.ops == nil {
		return nil, ErrOperationsUnavailable
	}
	job, err := s.ops.GetJobByID(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if job == nil {
		return nil, domain.ErrJobNotFound
	}
	if job.PrincipalID != principalID {
		return nil, domain.ErrForbidden
	}
	return job, nil
}

// ListJobs 返回运维视角下的异步任务列表，不包含输入负载。
func (s *Service) ListJobs(ctx context.Context, filter domain.JobFilter) ([]domain.AsyncJob, error) {
	if s.ops == nil {
		return nil, ErrOperationsUnavailable
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}
	jobs, err := s.ops.ListJobs(ctx, filter)
	if err != nil {
		return nil, err
	}
	for i := range jobs {
		jobs[i].Input = nil
	}
	return jobs, nil
}

// JobCounts 返回各状态任务数量。
func (s *Service) JobCounts(ctx context.Context) (map[domain.JobStatus]int, error) {
	if s.ops == nil {
		return nil, ErrOperationsUnavailable
	}
	return s.ops.CountJobsByStatus(ctx)
}

// RunWorker 持续领取并执行异步任务，直到 ctx 取消。
func (s *Service) RunWorker(ctx context.Context, opts WorkerOptions) error {
	if s.ops == nil {
		return ErrOperationsUnavailable
	}
	opts = normalizeWorkerOptions(opts)
	s.refreshQueueGauges(ctx)
	for {
		if ctx.Err() != nil {
			return nil
		}
		processed, err := s.RunWorkerOnce(ctx, opts)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if processed > 0 {
			continue
		}
		timer := time.NewTimer(opts.Poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

// RunWorkerOnce 连续领取可执行任务直到队列为空，返回处理数量。
// 单个任务失败不终止循环；存储故障会返回错误。
func (s *Service) RunWorkerOnce(ctx context.Context, opts WorkerOptions) (int, error) {
	if s.ops == nil {
		return 0, ErrOperationsUnavailable
	}
	opts = normalizeWorkerOptions(opts)
	processed := 0
	for {
		if ctx.Err() != nil {
			return processed, ctx.Err()
		}
		job, err := s.ops.ClaimJob(ctx, opts.WorkerID, opts.Lease, s.now())
		if err != nil {
			return processed, err
		}
		if job == nil {
			return processed, nil
		}
		processed++
		if err := s.processJob(ctx, job, opts); err != nil {
			if ctx.Err() != nil {
				return processed, ctx.Err()
			}
			return processed, err
		}
		s.refreshQueueGauges(ctx)
	}
}

// processJob 执行一次领取到的任务并写入有界重试或终态结果。
func (s *Service) processJob(ctx context.Context, job *domain.AsyncJob, opts WorkerOptions) error {
	started := s.now()
	definition, err := s.repo.GetActionByName(ctx, job.ActionName)
	if err != nil {
		// 查询故障按临时错误处理，仍受最大尝试次数约束。
		return s.retryOrFail(ctx, job, nil, "", err, opts, started)
	}
	if definition == nil {
		return s.completeJob(ctx, job, domain.JobFailed, nil, "ai action not found", opts, started)
	}
	idempotencyKey := fmt.Sprintf("async:%s:%d", job.ID, job.Attempts)
	invocation, invokeErr := s.Invoke(ctx, job.ActionName, idempotencyKey, job.PrincipalID, job.Input, job.Confirmed)
	if ctx.Err() != nil {
		// 进程退出/取消时保留租约让任务过期后由其他执行者重领，不写半成品终态。
		return ctx.Err()
	}
	if invokeErr != nil && errors.Is(invokeErr, context.Canceled) {
		return invokeErr
	}
	if invocation != nil && invocation.Status == domain.StatusSucceeded && invokeErr == nil {
		return s.completeJob(ctx, job, domain.JobSucceeded, invocation, "", opts, started)
	}
	transient := isTransientJobFailure(invocation, invokeErr)
	if transient {
		errText := "ai async job failed transiently"
		if invokeErr != nil {
			errText = invokeErr.Error()
		} else if invocation != nil && invocation.Error != "" {
			errText = invocation.Error
		}
		return s.retryOrFail(ctx, job, invocation, "", errors.New(errText), opts, started)
	}
	errText := "ai async job failed"
	if invokeErr != nil {
		errText = invokeErr.Error()
	} else if invocation != nil && invocation.Error != "" {
		errText = invocation.Error
	}
	return s.completeJob(ctx, job, domain.JobFailed, invocation, errText, opts, started)
}

func isTransientJobFailure(invocation *domain.Invocation, err error) bool {
	if err == nil {
		return invocation != nil && invocation.Status == domain.StatusDegraded
	}
	return errors.Is(err, domain.ErrTimeout) || errors.Is(err, domain.ErrRateLimited) ||
		errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrNoRoute) ||
		errors.Is(err, domain.ErrQuotaExceeded) || errors.Is(err, context.DeadlineExceeded)
}

// retryOrFail 在还有尝试次数时按指数退避重新排队，否则写入终态失败。
func (s *Service) retryOrFail(ctx context.Context, job *domain.AsyncJob, invocation *domain.Invocation, errMsg string, cause error, opts WorkerOptions, started time.Time) error {
	if cause != nil {
		errMsg = cause.Error()
	}
	if invocation == nil || errMsg == "" {
		if invocation != nil && invocation.Error != "" {
			errMsg = invocation.Error
		}
	}
	if job.Attempts < job.MaxAttempts {
		now := s.now()
		backoff := retryBackoff(job.Attempts, opts.RetryBase, opts.RetryCap)
		invocationID := ""
		inputTokens, outputTokens := 0, 0
		if invocation != nil {
			invocationID = invocation.ID
			inputTokens, outputTokens = invocation.InputTokens, invocation.OutputTokens
		}
		availableAt := now.Add(backoff)
		err := s.ops.RetryJob(ctx, job.ID, opts.WorkerID, job.Attempts, invocationID, truncateJobError(errMsg), inputTokens, outputTokens, availableAt, now)
		if errors.Is(err, domain.ErrJobLeaseLost) {
			s.incJobMetric(job.ActionName, "lease_lost")
			return nil
		}
		if err != nil {
			return err
		}
		s.incJobMetric(job.ActionName, "retried")
		_ = s.writeAudit(ctx, job.PrincipalID, "ai.job.retry", job.ActionID, audit.EffectError, "warning",
			"ai async job scheduled for retry", map[string]any{
				"job_id": job.ID, "action": job.ActionName, "attempt": job.Attempts,
				"max_attempts": job.MaxAttempts, "available_at": availableAt.UTC().Format(time.RFC3339),
			})
		return nil
	}
	return s.completeJob(ctx, job, domain.JobFailed, invocation, errMsg, opts, started)
}

func retryBackoff(attempt int, base, capBound time.Duration) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 20 {
		return capBound
	}
	backoff := base * time.Duration(math.Pow(2, float64(attempt-1)))
	if backoff > capBound {
		return capBound
	}
	return backoff
}

func truncateJobError(message string) string {
	if len(message) <= maxJobErrorBytes {
		return message
	}
	return message[:maxJobErrorBytes]
}

func (s *Service) completeJob(ctx context.Context, job *domain.AsyncJob, status domain.JobStatus, invocation *domain.Invocation, errMsg string, opts WorkerOptions, started time.Time) error {
	now := s.now()
	invocationID := ""
	inputTokens, outputTokens := 0, 0
	if invocation != nil {
		invocationID = invocation.ID
		inputTokens, outputTokens = invocation.InputTokens, invocation.OutputTokens
	}
	err := s.ops.CompleteJob(ctx, job.ID, opts.WorkerID, job.Attempts, status, invocationID, truncateJobError(errMsg), inputTokens, outputTokens, now)
	if errors.Is(err, domain.ErrJobLeaseLost) {
		s.incJobMetric(job.ActionName, "lease_lost")
		return nil
	}
	if err != nil {
		return err
	}
	outcome := "succeeded"
	effect := audit.EffectAllow
	severity := audit.SeverityInfo
	message := "ai async job succeeded"
	if status == domain.JobFailed {
		outcome = "failed"
		effect = audit.EffectError
		severity = audit.SeverityError
		message = "ai async job failed"
	}
	s.incJobMetric(job.ActionName, outcome)
	s.observeJobDuration(job.ActionName, now.Sub(started))
	_ = s.writeAudit(ctx, job.PrincipalID, "ai.job."+outcome, job.ActionID, effect, severity, message, map[string]any{
		"job_id": job.ID, "action": job.ActionName, "attempt": job.Attempts,
		"invocation_id": invocationID, "error": truncateJobError(errMsg),
	})
	return nil
}

func (s *Service) incJobMetric(action, status string) {
	if s.metrics == nil {
		return
	}
	s.metrics.Inc("metaweave_ai_async_job_total", "AI 异步任务处理次数",
		map[string]string{"action": action, "status": status})
}

func (s *Service) observeJobDuration(action string, duration time.Duration) {
	observer, ok := s.metrics.(metricObserver)
	if !ok {
		return
	}
	observer.Observe("metaweave_ai_async_job_duration_seconds", "AI 异步任务执行耗时（秒）",
		duration.Seconds(), map[string]string{"action": action})
}

func (s *Service) refreshQueueGauges(ctx context.Context) {
	gauge, ok := s.metrics.(metricGauge)
	if !ok || s.ops == nil {
		return
	}
	counts, err := s.ops.CountJobsByStatus(ctx)
	if err != nil {
		return
	}
	for _, status := range []domain.JobStatus{domain.JobQueued, domain.JobRunning, domain.JobSucceeded, domain.JobFailed} {
		gauge.Set("metaweave_ai_async_jobs", "AI 异步任务当前数量", float64(counts[status]),
			map[string]string{"status": string(status)})
	}
}

// RecordEvalRun 持久化一次评测留存并刷新成本/通过率/延迟指标。
func (s *Service) RecordEvalRun(ctx context.Context, run *domain.EvalRun) (*domain.EvalRun, error) {
	if s.ops == nil {
		return nil, ErrOperationsUnavailable
	}
	if strings.TrimSpace(run.Suite) == "" || strings.TrimSpace(run.Version) == "" || strings.TrimSpace(run.Capability) == "" {
		return nil, fmt.Errorf("%w: suite、version 与 capability 均不能为空", domain.ErrInvalidInput)
	}
	if run.Total < 0 || run.Passed < 0 || run.Failed < 0 || run.Passed+run.Failed != run.Total {
		return nil, fmt.Errorf("%w: 评测计数不一致", domain.ErrInvalidInput)
	}
	if run.InputTokens < 0 || run.OutputTokens < 0 || run.CostMicroUSD < 0 || run.AvgLatencyMs < 0 {
		return nil, fmt.Errorf("%w: 评测指标不能为负", domain.ErrInvalidInput)
	}
	now := s.now()
	if run.ID == "" {
		run.ID = id.New()
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = now
	}
	run.CreatedAt = now
	if run.Total == 0 {
		run.PassRate = 0
	} else {
		run.PassRate = float64(run.Passed) / float64(run.Total)
	}
	if len(run.Report) == 0 {
		run.Report = []byte("{}")
	}
	if err := s.ops.CreateEvalRun(ctx, run); err != nil {
		return nil, err
	}
	s.setEvalGauges(run)
	return run, nil
}

func (s *Service) setEvalGauges(run *domain.EvalRun) {
	gauge, ok := s.metrics.(metricGauge)
	if !ok {
		return
	}
	labels := map[string]string{"suite": run.Suite, "version": run.Version}
	gauge.Set("metaweave_ai_eval_pass_rate", "AI 评测最新通过率", run.PassRate, labels)
	gauge.Set("metaweave_ai_eval_cost_micro_usd", "AI 评测最新成本（微美元）", float64(run.CostMicroUSD), labels)
	gauge.Set("metaweave_ai_eval_avg_latency_ms", "AI 评测最新平均延迟（毫秒）", float64(run.AvgLatencyMs), labels)
}

// ListEvalRuns 返回不含完整报告的评测留存。
func (s *Service) ListEvalRuns(ctx context.Context, filter domain.EvalRunFilter) ([]domain.EvalRun, error) {
	if s.ops == nil {
		return nil, ErrOperationsUnavailable
	}
	runs, err := s.ops.ListEvalRuns(ctx, filter)
	if err != nil {
		return nil, err
	}
	for i := range runs {
		runs[i].Report = nil
	}
	return runs, nil
}

// EvalDashboard 是评测趋势与版本对比的聚合结果。
type EvalDashboard struct {
	Suite    string                      `json:"suite,omitempty"`
	Points   []domain.EvalTrendPoint     `json:"points"`
	Versions []domain.EvalVersionSummary `json:"versions"`
}

// EvalDashboard 按日与版本聚合评测留存；days 缺省 30，范围 1..365。
func (s *Service) EvalDashboard(ctx context.Context, suite string, days int) (*EvalDashboard, error) {
	if s.ops == nil {
		return nil, ErrOperationsUnavailable
	}
	if days <= 0 {
		days = 30
	}
	if days > 365 {
		days = 365
	}
	now := s.now()
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	runs, err := s.ops.ListEvalRuns(ctx, domain.EvalRunFilter{Suite: suite, Since: since, Limit: 5000})
	if err != nil {
		return nil, err
	}
	points := make([]domain.EvalTrendPoint, 0)
	byDay := map[string]*domain.EvalTrendPoint{}
	versionOrder := make([]string, 0)
	byVersion := map[string]*domain.EvalVersionSummary{}
	latencySum := map[string]float64{}
	for i := range runs {
		run := runs[i]
		day := run.StartedAt.UTC().Format("2006-01-02")
		point, ok := byDay[day]
		if !ok {
			point = &domain.EvalTrendPoint{Day: day}
			byDay[day] = point
		}
		point.Runs++
		point.Passed += run.Passed
		point.Total += run.Total
		point.InputTokens += run.InputTokens
		point.OutputTokens += run.OutputTokens
		point.CostMicroUSD += run.CostMicroUSD
		latencySum[day] += float64(run.AvgLatencyMs)

		summary, ok := byVersion[run.Version]
		if !ok {
			summary = &domain.EvalVersionSummary{Version: run.Version}
			byVersion[run.Version] = summary
			versionOrder = append(versionOrder, run.Version)
		}
		summary.Runs++
		summary.Passed += run.Passed
		summary.Total += run.Total
		summary.InputTokens += run.InputTokens
		summary.OutputTokens += run.OutputTokens
		summary.CostMicroUSD += run.CostMicroUSD
		summary.AvgLatencyMs += run.AvgLatencyMs
		if run.StartedAt.After(summary.LatestAt) {
			summary.LatestAt = run.StartedAt
			summary.Capability = run.Capability
			summary.Provider = run.Provider
			summary.Model = run.Model
		}
	}
	for day, point := range byDay {
		if point.Total > 0 {
			point.PassRate = float64(point.Passed) / float64(point.Total)
		}
		if point.Runs > 0 {
			point.AvgLatencyMs = int64(latencySum[day] / float64(point.Runs))
		}
		points = append(points, *point)
	}
	sort.Slice(points, func(i, j int) bool { return points[i].Day < points[j].Day })
	versions := make([]domain.EvalVersionSummary, 0, len(versionOrder))
	for _, version := range versionOrder {
		summary := byVersion[version]
		if summary.Total > 0 {
			summary.PassRate = float64(summary.Passed) / float64(summary.Total)
		}
		if summary.Runs > 0 {
			summary.AvgLatencyMs /= int64(summary.Runs)
		}
		versions = append(versions, *summary)
	}
	sort.Slice(versions, func(i, j int) bool {
		if versions[i].LatestAt.Equal(versions[j].LatestAt) {
			return versions[i].Version < versions[j].Version
		}
		return versions[i].LatestAt.After(versions[j].LatestAt)
	})
	if points == nil {
		points = []domain.EvalTrendPoint{}
	}
	if versions == nil {
		versions = []domain.EvalVersionSummary{}
	}
	return &EvalDashboard{Suite: suite, Points: points, Versions: versions}, nil
}
