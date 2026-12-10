// Package audit provides the PostgreSQL implementation of the audit repository.
package audit

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	domain "metaweave/internal/domain/audit"
	"metaweave/internal/platform/dbtx"
)

// Repository is a PostgreSQL-backed audit repository.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository creates an audit repository backed by a pgx pool.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

var _ domain.Repository = (*Repository)(nil)

// Create inserts an audit record.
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
