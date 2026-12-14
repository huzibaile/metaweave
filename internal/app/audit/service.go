// Package audit 提供审计应用服务。
package audit

import (
	"context"
	"log/slog"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/platform/id"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

// Service 编排审计记录的创建。
type Service struct {
	repo     domain.Repository
	now      func() time.Time
	registry *metrics.Registry
}

// Option 定制审计服务。
type Option func(*Service)

// WithMetrics 注入指标登记表，用于统计审计写入失败。
func WithMetrics(registry *metrics.Registry) Option {
	return func(s *Service) { s.registry = registry }
}

// NewService 创建一个审计服务。
func NewService(repo domain.Repository, opts ...Option) *Service {
	s := &Service{
		repo: repo,
		now:  time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// auditWriteFailures 是审计写入失败计数指标名。
const auditWriteFailures = "metaweave_audit_write_failures_total"

// Write 记录一条审计事件。失败时记录日志与指标并返回错误，
// 由调用方按 ADR-031 决定 fail-closed 或 best-effort。
func (s *Service) Write(ctx context.Context, record domain.Record) error {
	if record.ID == "" {
		record.ID = id.New()
	}
	if record.Timestamp.IsZero() {
		record.Timestamp = s.now()
	}
	if err := s.repo.Create(ctx, &record); err != nil {
		slog.ErrorContext(ctx, "audit write failed", "error", err, "action", record.Action, "resource_id", record.ResourceID)
		if s.registry != nil {
			s.registry.Inc(auditWriteFailures, "Total audit writes that failed.", map[string]string{"resource_kind": record.ResourceKind})
		}
		return err
	}
	return nil
}
