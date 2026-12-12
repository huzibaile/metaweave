package retention

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Store 在 PostgreSQL 上执行有界删除。
type Store struct {
	pool *pgxpool.Pool
}

// NewStore 创建保留期仓储。
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// DeleteAuditBefore 删除截止时间之前的审计记录，单批最多 limit 条。
func (s *Store) DeleteAuditBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	const query = `DELETE FROM mw_audit WHERE id IN (
		SELECT id FROM mw_audit WHERE timestamp < $1 ORDER BY timestamp LIMIT $2
	)`
	return s.delete(ctx, "audit", query, cutoff, limit)
}

// DeleteExecutionsBefore 删除截止时间之前的已结束执行记录。
// 执行记录保存幂等键，因此去重窗口等于其保留期；
// 删除后同一幂等键在保留期外可以再次执行。
func (s *Store) DeleteExecutionsBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	const query = `DELETE FROM mw_action_execution WHERE id IN (
		SELECT id FROM mw_action_execution
		WHERE created_at < $1 AND status IN ('succeeded', 'failed')
		ORDER BY created_at LIMIT $2
	)`
	return s.delete(ctx, "execution", query, cutoff, limit)
}

// DeleteOutboxBefore 删除已成功投递且早于截止时间的事件；
// 未投递、死信和带租约的事件永远不会被清理。
func (s *Store) DeleteOutboxBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	const query = `DELETE FROM mw_outbox WHERE id IN (
		SELECT id FROM mw_outbox
		WHERE published_at IS NOT NULL AND published_at < $1
		ORDER BY published_at LIMIT $2
	)`
	return s.delete(ctx, "outbox", query, cutoff, limit)
}

func (s *Store) delete(ctx context.Context, dataset, query string, cutoff time.Time, limit int) (int64, error) {
	tag, err := s.pool.Exec(ctx, query, cutoff, limit)
	if err != nil {
		return 0, fmt.Errorf("delete %s before %s: %w", dataset, cutoff.Format(time.RFC3339), err)
	}
	return tag.RowsAffected(), nil
}
