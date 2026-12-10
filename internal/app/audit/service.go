// Package audit 提供审计应用服务。
package audit

import (
	"context"
	"log/slog"
	"time"

	domain "metaweave/internal/domain/audit"
	"metaweave/internal/platform/id"
)

// Service 编排审计记录的创建。
type Service struct {
	repo domain.Repository
	now  func() time.Time
}

// NewService 创建一个审计服务。
func NewService(repo domain.Repository) *Service {
	return &Service{
		repo: repo,
		now:  time.Now,
	}
}

// Write 记录一条审计事件。失败仅记录日志，不阻塞调用方。
func (s *Service) Write(ctx context.Context, record domain.Record) error {
	if record.ID == "" {
		record.ID = id.New()
	}
	if record.Timestamp.IsZero() {
		record.Timestamp = s.now()
	}
	if err := s.repo.Create(ctx, &record); err != nil {
		slog.ErrorContext(ctx, "audit write failed", "error", err, "action", record.Action, "resource_id", record.ResourceID)
		return err
	}
	return nil
}
