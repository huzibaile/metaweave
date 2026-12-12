package retention

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

// maxDocumentTables 限制单轮扫描的物理表数量，使运行时间有界。
const maxDocumentTables = 200

// DeleteDocumentsBefore 删除截止时间之前软删除的文档行。
// 表名来自受控元数据注册表，并再次过滤为存在 deleted_at 的物理表；
// 每张表单批最多 limit 行，避免单表长事务。
func (s *Store) DeleteDocumentsBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.table_name
		FROM mw_resource_table t
		WHERE EXISTS (
			SELECT 1 FROM information_schema.columns c
			WHERE c.table_schema = current_schema()
			  AND c.table_name = t.table_name
			  AND c.column_name = 'deleted_at'
		)
		ORDER BY t.table_name
		LIMIT $1`, maxDocumentTables)
	if err != nil {
		return 0, fmt.Errorf("list document tables: %w", err)
	}
	tables := make([]string, 0, maxDocumentTables)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan document table: %w", err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("list document tables: %w", err)
	}

	var total int64
	for _, table := range tables {
		identifier := pgx.Identifier{table}.Sanitize()
		query := fmt.Sprintf(`DELETE FROM %s WHERE id IN (
			SELECT id FROM %s
			WHERE deleted_at IS NOT NULL AND deleted_at < $1
			ORDER BY deleted_at LIMIT $2
		)`, identifier, identifier)
		tag, err := s.pool.Exec(ctx, query, cutoff, limit)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
				// 表在扫描后被删除：跳过而不是让整轮失败。
				continue
			}
			return total, fmt.Errorf("delete documents from %s before %s: %w", table, cutoff.Format(time.RFC3339), err)
		}
		total += tag.RowsAffected()
	}
	return total, nil
}
