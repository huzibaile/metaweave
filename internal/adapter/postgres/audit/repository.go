// Package audit 提供审计仓储的 PostgreSQL 实现。
package audit

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

// Repository 是基于 PostgreSQL 的审计仓储。
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository 创建由 pgx 连接池支撑的审计仓储。
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

var _ domain.Repository = (*Repository)(nil)

// Create 插入一条审计记录。
func (r *Repository) Create(ctx context.Context, record *domain.Record) error {
	query := `INSERT INTO mw_audit (id, timestamp, principal_id, action, resource_kind, resource_id, effect, before, after, request_id, ip, severity, outcome, message)
			  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query,
		record.ID, record.Timestamp, record.PrincipalID, record.Action, record.ResourceKind,
		record.ResourceID, record.Effect, record.Before, record.After, record.RequestID,
		record.IP, record.Severity, record.Outcome, record.Message)
	if err != nil {
		return fmt.Errorf("create audit record: %w", err)
	}
	return nil
}
