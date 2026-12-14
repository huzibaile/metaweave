package retention

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/huzibaile/metaweave/internal/domain/retention"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

const (
	defaultBatchSize  = 1000
	maxBatchSize      = 10000
	defaultMaxBatches = 10
	maxMaxBatches     = 1000
	deletedMetric     = "metaweave_retention_deleted_total"
)

// ErrDisabled 表示策略未启用任何数据集清理。
var ErrDisabled = errors.New("retention policy is disabled")

// Store 是按时间窗口批量删除数据的持久化接口。
type Store interface {
	DeleteAuditBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error)
	DeleteExecutionsBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error)
	DeleteOutboxBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error)
	DeleteDocumentsBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error)
}

// Service 按策略执行一轮有界清理。
type Service struct {
	store    Store
	policy   retention.Policy
	now      func() time.Time
	registry *metrics.Registry
}

// Option 调整清理服务。
type Option func(*Service)

// WithClock 替换时钟，供测试使用。
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithMetrics 注入指标登记表。
func WithMetrics(registry *metrics.Registry) Option {
	return func(s *Service) { s.registry = registry }
}

// NewService 创建清理服务并规范化批量参数。
func NewService(store Store, policy retention.Policy, opts ...Option) *Service {
	if policy.BatchSize <= 0 {
		policy.BatchSize = defaultBatchSize
	}
	if policy.BatchSize > maxBatchSize {
		policy.BatchSize = maxBatchSize
	}
	if policy.MaxBatches <= 0 {
		policy.MaxBatches = defaultMaxBatches
	}
	if policy.MaxBatches > maxMaxBatches {
		policy.MaxBatches = maxMaxBatches
	}
	s := &Service{store: store, policy: policy, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Policy 返回规范化后的当前策略。
func (s *Service) Policy() retention.Policy { return s.policy }

// Enabled 报告是否存在任何已配置的保留期。
func (s *Service) Enabled() bool {
	return s.policy.AuditDays > 0 || s.policy.ExecutionDays > 0 || s.policy.OutboxDays > 0 || s.policy.DocumentDays > 0
}

// Run 执行一轮清理。每类最多删除 BatchSize*MaxBatches 条，
// 因而单次运行时间有界；未配置保留期的数据集不会被触碰。
func (s *Service) Run(ctx context.Context) (retention.Report, error) {
	var report retention.Report
	if !s.Enabled() {
		return report, ErrDisabled
	}
	now := s.now().UTC()

	if s.policy.AuditDays > 0 {
		report.AuditCutoff = now.Add(-time.Duration(s.policy.AuditDays) * 24 * time.Hour)
		deleted, err := s.purge(ctx, "audit", func(cutoff time.Time, limit int) (int64, error) {
			return s.store.DeleteAuditBefore(ctx, cutoff, limit)
		}, report.AuditCutoff)
		report.AuditDeleted = deleted
		if err != nil {
			return report, fmt.Errorf("purge audit: %w", err)
		}
	}
	if s.policy.ExecutionDays > 0 {
		report.ExecutionCutoff = now.Add(-time.Duration(s.policy.ExecutionDays) * 24 * time.Hour)
		deleted, err := s.purge(ctx, "execution", func(cutoff time.Time, limit int) (int64, error) {
			return s.store.DeleteExecutionsBefore(ctx, cutoff, limit)
		}, report.ExecutionCutoff)
		report.ExecutionDeleted = deleted
		if err != nil {
			return report, fmt.Errorf("purge executions: %w", err)
		}
	}
	if s.policy.OutboxDays > 0 {
		report.OutboxCutoff = now.Add(-time.Duration(s.policy.OutboxDays) * 24 * time.Hour)
		deleted, err := s.purge(ctx, "outbox", func(cutoff time.Time, limit int) (int64, error) {
			return s.store.DeleteOutboxBefore(ctx, cutoff, limit)
		}, report.OutboxCutoff)
		report.OutboxDeleted = deleted
		if err != nil {
			return report, fmt.Errorf("purge outbox: %w", err)
		}
	}
	if s.policy.DocumentDays > 0 {
		report.DocumentCutoff = now.Add(-time.Duration(s.policy.DocumentDays) * 24 * time.Hour)
		deleted, err := s.purge(ctx, "document", func(cutoff time.Time, limit int) (int64, error) {
			return s.store.DeleteDocumentsBefore(ctx, cutoff, limit)
		}, report.DocumentCutoff)
		report.DocumentDeleted = deleted
		if err != nil {
			return report, fmt.Errorf("purge documents: %w", err)
		}
	}

	slog.InfoContext(ctx, "retention run completed",
		"audit_deleted", report.AuditDeleted,
		"execution_deleted", report.ExecutionDeleted,
		"outbox_deleted", report.OutboxDeleted,
		"document_deleted", report.DocumentDeleted,
	)
	return report, nil
}

func (s *Service) purge(ctx context.Context, dataset string, purge func(cutoff time.Time, limit int) (int64, error), cutoff time.Time) (int64, error) {
	var total int64
	for batch := 0; batch < s.policy.MaxBatches; batch++ {
		deleted, err := purge(cutoff, s.policy.BatchSize)
		if err != nil {
			return total, err
		}
		total += deleted
		if deleted < int64(s.policy.BatchSize) {
			break
		}
	}
	if total > 0 && s.registry != nil {
		s.registry.Add(deletedMetric, "Total records removed by retention runs.", float64(total), map[string]string{"dataset": dataset})
	}
	return total, nil
}
