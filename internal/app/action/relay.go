package action

import (
	"context"
	"log/slog"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/action"
	"github.com/huzibaile/metaweave/internal/platform/id"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

const deadLetteredMetric = "metaweave_outbox_dead_lettered_total"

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
//
// 多个实例可以并行运行：每条事件在投递前通过数据库租约抢占，
// 租约有效期内其他实例不会重复投递；租约过期后允许重新抢占，
// 因此投递语义仍是“至少一次”，消费者仍需幂等。
type Relay struct {
	repo        domain.Repository
	handler     EventHandler
	batch       int
	interval    time.Duration
	maxAttempts int
	lease       time.Duration
	worker      string
	now         func() time.Time
	registry    *metrics.Registry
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
		lease:       30 * time.Second,
		worker:      "relay-" + id.New(),
		now:         time.Now,
	}
}

// WithLease 覆盖事件租约时长，主要用于测试或长耗时消费者。
func (r *Relay) WithLease(lease time.Duration) *Relay {
	if lease > 0 {
		r.lease = lease
	}
	return r
}

// WithBatch 覆盖单批抢占数量。
func (r *Relay) WithBatch(batch int) *Relay {
	if batch > 0 {
		r.batch = batch
	}
	return r
}

// WithWorker 覆盖租约持有者标识，便于运维定位实例。
func (r *Relay) WithWorker(worker string) *Relay {
	if worker != "" {
		r.worker = worker
	}
	return r
}

// WithRegistry 注入指标登记表，用于统计新增死信。
func (r *Relay) WithRegistry(registry *metrics.Registry) *Relay {
	r.registry = registry
	return r
}

// WithMaxAttempts 覆盖单条事件的最大投递次数。
func (r *Relay) WithMaxAttempts(maxAttempts int) *Relay {
	if maxAttempts > 0 {
		r.maxAttempts = maxAttempts
	}
	return r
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
	swept, err := r.repo.SweepDeadLettered(ctx, r.maxAttempts)
	if err != nil {
		return 0, err
	}
	if swept > 0 {
		if r.registry != nil {
			r.registry.Add(deadLetteredMetric, "Total outbox events moved to dead letter.", float64(swept), nil)
		}
		slog.WarnContext(ctx, "outbox events moved to dead letter", "count", swept)
	}
	events, err := r.repo.ClaimUnpublished(ctx, r.batch, r.worker, r.lease, r.maxAttempts)
	if err != nil {
		return 0, err
	}
	published := 0
	for _, event := range events {
		if err := r.handler.Handle(ctx, event); err != nil {
			if markErr := r.repo.MarkAttempt(ctx, event.ID, r.worker); markErr != nil {
				slog.ErrorContext(ctx, "outbox mark attempt failed", "event_id", event.ID, "error", markErr)
			}
			slog.WarnContext(ctx, "outbox event delivery failed", "event_id", event.ID, "error", err)
			continue
		}
		if err := r.repo.MarkPublished(ctx, event.ID, r.worker, r.now()); err != nil {
			return published, err
		}
		published++
	}
	return published, nil
}
