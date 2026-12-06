// Package audit provides the audit application service.
package audit

import (
	"context"
	"log/slog"
	"time"

	domain "metaweave/internal/domain/audit"
	"metaweave/internal/platform/id"
)

// Service orchestrates audit record creation.
type Service struct {
	repo domain.Repository
	now  func() time.Time
}

// NewService creates an audit service.
func NewService(repo domain.Repository) *Service {
	return &Service{
		repo: repo,
		now:  time.Now,
	}
}

// Write records an audit event. Failures are logged but do not block the caller.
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
