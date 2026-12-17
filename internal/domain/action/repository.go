package action

import (
	"context"
	"errors"
	"time"
)

// ErrIdempotencyConflict 表示相同键的执行已存在。
var ErrIdempotencyConflict = errors.New("action execution idempotency conflict")

// Repository 持久化操作、执行与发件箱事件。
//
// 所有方法都遵循 ctx 携带的环境事务（见 platform/dbtx），
// 因而业务写入与发件箱追加可以原子提交。
type Repository interface {
	// CreateAction 持久化新的操作定义。
	CreateAction(ctx context.Context, a *Action) error
	// GetActionByName 返回指定名称的操作，不存在时返回 nil。
	GetActionByName(ctx context.Context, name string) (*Action, error)
	// ListActions 返回动作定义；resourceID 非空时只返回该资源的动作。
	ListActions(ctx context.Context, resourceID string) ([]Action, error)

	// CreateExecution 插入新的执行。当相同 (action_id, idempotency_key) 的执行
	// 已存在时，返回 ErrIdempotencyConflict。
	CreateExecution(ctx context.Context, e *Execution) error
	// GetExecutionByKey 返回该键对应的执行，不存在时返回 nil。
	GetExecutionByKey(ctx context.Context, actionID, idempotencyKey string) (*Execution, error)
	// CompleteExecution 更新执行的最终状态与结果。
	CompleteExecution(ctx context.Context, e *Execution) error

	// AppendEvent 在环境事务内追加一条发件箱事件。
	AppendEvent(ctx context.Context, e *Event) error
	// ListUnpublished 返回最多 limit 条待发布事件（只读，不抢占租约）。
	ListUnpublished(ctx context.Context, limit int) ([]Event, error)
	// ClaimUnpublished 抢占最多 limit 条待发布事件，并把租约延长到 lease。
	// 并发调用通过 FOR UPDATE SKIP LOCKED 协调；租约过期后可被其他实例重新抢占。
	// 已超过 maxAttempts 的事件不会被抢占。
	ClaimUnpublished(ctx context.Context, limit int, worker string, lease time.Duration, maxAttempts int) ([]Event, error)
	// MarkPublished 将事件标记为已发布；仅当事件仍由该 worker
	// 持有租约（或无人持有）时生效，避免过期 worker 覆盖新租约。
	MarkPublished(ctx context.Context, id, worker string, at time.Time) error
	// MarkAttempt 递增事件的尝试计数器；同样只允许租约持有者写回。
	MarkAttempt(ctx context.Context, id, worker string) error
	// SweepDeadLettered 将未发布且尝试次数达到上限的事件标记为死信，
	// 返回本次新标记的数量；已标记或已发布的事件不受影响。
	SweepDeadLettered(ctx context.Context, maxAttempts int) (int, error)
	// ListDeadLettered 返回最多 limit 条死信事件。
	ListDeadLettered(ctx context.Context, limit int) ([]Event, error)
	// ReplayDeadLettered 重置死信事件的尝试计数并清空死信与租约标记；
	// 事件不存在、未标记死信或已发布时返回 false。
	ReplayDeadLettered(ctx context.Context, id string) (bool, error)
}
