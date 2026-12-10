package action

import (
	"context"
	"log/slog"
	"time"

	domain "metaweave/internal/domain/action"
)

// EventHandler 处理单个 outbox 事件。实现必须幂等，
// 因为中继至少投递一次。
type EventHandler interface {
	Handle(ctx context.Context, event domain.Event) error
}

// EventHandlerFunc 将函数适配为 EventHandler。
type EventHandlerFunc func(ctx context.Context, event domain.Event) error

// Handle 实现 EventHandler。
func (f EventHandlerFunc) Handle(ctx context.Context, event domain.Event) error {
	return f(ctx, event)
}

// Relay 轮询事务性 outbox，并至少投递一次事件。
type Relay struct {
	repo        domain.Repository
	handler     EventHandler
	batch       int
	interval    time.Duration
	maxAttempts int
	now         func() time.Time
}

// NewRelay 使用合理的默认值创建一个 outbox 中继。
func NewRelay(repo domain.Repository, handler EventHandler) *Relay {
	if handler == nil {
		handler = EventHandlerFunc(func(ctx context.Context, event domain.Event) error {
			slog.InfoContext(ctx, "outbox event", "event_type", event.EventType, "aggregate_id", event.AggregateID)
			return nil
		})
	}
	return &Relay{
		repo:        repo,
		handler:     handler,
		batch:       100,
		interval:    time.Second,
		maxAttempts: 10,
		now:         time.Now,
	}
}

// Run 轮询直到 ctx 被取消。
func (r *Relay) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := r.PollOnce(ctx); err != nil {
				slog.ErrorContext(ctx, "outbox poll failed", "error", err)
			}
		}
	}
}

// PollOnce 投递一批未发布的事件。它返回成功
// 投递的事件数量。
func (r *Relay) PollOnce(ctx context.Context) (int, error) {
	events, err := r.repo.ListUnpublished(ctx, r.batch)
	if err != nil {
		return 0, err
	}
	published := 0
	for _, event := range events {
		if event.Attempts >= r.maxAttempts {
			slog.ErrorContext(ctx, "outbox event exceeded max attempts", "event_id", event.ID, "attempts", event.Attempts)
			continue
		}
		if err := r.handler.Handle(ctx, event); err != nil {
			if markErr := r.repo.MarkAttempt(ctx, event.ID); markErr != nil {
				slog.ErrorContext(ctx, "outbox mark attempt failed", "event_id", event.ID, "error", markErr)
			}
			slog.WarnContext(ctx, "outbox event delivery failed", "event_id", event.ID, "error", err)
			continue
		}
		if err := r.repo.MarkPublished(ctx, event.ID, r.now()); err != nil {
			return published, err
		}
		published++
	}
	return published, nil
}
