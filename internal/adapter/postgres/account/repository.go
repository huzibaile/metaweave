// Package account 是本地账号（DEF-053）的 PostgreSQL 持久化。
package account

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/account"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

const accountColumns = `principal_id::text, username, password_hash, failed_attempts,
	locked_until, disabled_at, password_changed_at, last_login_at, created_at, updated_at`

// Repository 实现账号与会话持久化。
type Repository struct{ pool *pgxpool.Pool }

// NewRepository 创建仓储。
func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

func (r *Repository) q(ctx context.Context) dbtx.Querier { return dbtx.From(ctx, r.pool) }

func scanAccount(row pgx.Row) (*domain.Account, error) {
	var a domain.Account
	err := row.Scan(&a.PrincipalID, &a.Username, &a.PasswordHash, &a.FailedAttempts,
		&a.LockedUntil, &a.DisabledAt, &a.PasswordChangedAt, &a.LastLoginAt, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// Create 插入账号。
func (r *Repository) Create(ctx context.Context, a *domain.Account) error {
	_, err := r.q(ctx).Exec(ctx, `INSERT INTO mw_local_account
		(principal_id, username, password_hash, failed_attempts, locked_until, disabled_at,
		 password_changed_at, last_login_at, created_at, updated_at)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		a.PrincipalID, a.Username, a.PasswordHash, a.FailedAttempts, a.LockedUntil, a.DisabledAt,
		a.PasswordChangedAt, a.LastLoginAt, a.CreatedAt, a.UpdatedAt)
	return err
}

// GetByUsername 按小写用户名查账号；不存在返回 (nil, nil)。
func (r *Repository) GetByUsername(ctx context.Context, username string) (*domain.Account, error) {
	row := r.q(ctx).QueryRow(ctx, `SELECT `+accountColumns+` FROM mw_local_account WHERE lower(username) = lower($1)`, username)
	return scanAccount(row)
}

// GetByPrincipalID 按主体查账号；不存在返回 (nil, nil)。
func (r *Repository) GetByPrincipalID(ctx context.Context, principalID string) (*domain.Account, error) {
	row := r.q(ctx).QueryRow(ctx, `SELECT `+accountColumns+` FROM mw_local_account WHERE principal_id::text = $1`, principalID)
	return scanAccount(row)
}

// SetPasswordHash 更新口令散列并清空失败计数与锁定。
func (r *Repository) SetPasswordHash(ctx context.Context, principalID, hash string, at time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `UPDATE mw_local_account
		SET password_hash = $2, password_changed_at = $3, updated_at = $3, failed_attempts = 0, locked_until = NULL
		WHERE principal_id::text = $1`, principalID, hash, at)
	return err
}

// RecordLoginFailure 写入一次失败计数与可选的锁定截止时间。
func (r *Repository) RecordLoginFailure(ctx context.Context, principalID string, failed int, lockedUntil *time.Time, at time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `UPDATE mw_local_account
		SET failed_attempts = $2, locked_until = $3, updated_at = $4
		WHERE principal_id::text = $1`, principalID, failed, lockedUntil, at)
	return err
}

// RecordLoginSuccess 清空失败计数并记录最后登录时间。
func (r *Repository) RecordLoginSuccess(ctx context.Context, principalID string, at time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `UPDATE mw_local_account
		SET failed_attempts = 0, locked_until = NULL, last_login_at = $2, updated_at = $2
		WHERE principal_id::text = $1`, principalID, at)
	return err
}

// SetDisabledAt 设置或清除禁用时间。
func (r *Repository) SetDisabledAt(ctx context.Context, principalID string, disabledAt *time.Time, at time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `UPDATE mw_local_account SET disabled_at = $2, updated_at = $3
		WHERE principal_id::text = $1`, principalID, disabledAt, at)
	return err
}

// Unlock 清除失败计数与锁定窗口。
func (r *Repository) Unlock(ctx context.Context, principalID string, at time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `UPDATE mw_local_account
		SET failed_attempts = 0, locked_until = NULL, updated_at = $2
		WHERE principal_id::text = $1`, principalID, at)
	return err
}

// CreateSession 插入登录会话。
func (r *Repository) CreateSession(ctx context.Context, s *domain.Session) error {
	_, err := r.q(ctx).Exec(ctx, `INSERT INTO mw_auth_session (id, principal_id, created_at, expires_at, revoked_at, user_agent)
		VALUES ($1, $2::uuid, $3, $4, $5, $6)`, s.ID, s.PrincipalID, s.CreatedAt, s.ExpiresAt, s.RevokedAt, s.UserAgent)
	return err
}

// RevokeSession 吊销一个会话（幂等）。
func (r *Repository) RevokeSession(ctx context.Context, sessionID string, at time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `UPDATE mw_auth_session SET revoked_at = $2 WHERE id = $1 AND revoked_at IS NULL`, sessionID, at)
	return err
}

// RevokeAllSessions 吊销某主体的全部未吊销会话。
func (r *Repository) RevokeAllSessions(ctx context.Context, principalID string, at time.Time) (int64, error) {
	tag, err := r.q(ctx).Exec(ctx, `UPDATE mw_auth_session SET revoked_at = $2
		WHERE principal_id::text = $1 AND revoked_at IS NULL`, principalID, at)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// SessionValid 报告会话是否有效：未吊销、未过期、账号未禁用，且主体 active。
func (r *Repository) SessionValid(ctx context.Context, sessionID, principalID string, now time.Time) (bool, error) {
	var valid bool
	err := r.q(ctx).QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM mw_auth_session s
		JOIN mw_local_account a ON a.principal_id = s.principal_id
		JOIN mw_principal p ON p.id = s.principal_id
		WHERE s.id = $1 AND s.principal_id::text = $2
		  AND s.revoked_at IS NULL AND s.expires_at > $3
		  AND a.disabled_at IS NULL AND p.active
	)`, sessionID, principalID, now).Scan(&valid)
	return valid, err
}

// PrincipalUsable 报告无会话预签发令牌的主体是否仍可用。
// 主体不在 mw_principal 中（旧预签发令牌常见）返回 true 以保持兼容；
// 主体被停用或其本地账号被禁用时返回 false。
func (r *Repository) PrincipalUsable(ctx context.Context, principalID string) (bool, error) {
	var active bool
	err := r.q(ctx).QueryRow(ctx, `SELECT active FROM mw_principal WHERE id::text = $1`, principalID).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !active {
		return false, nil
	}
	var disabled bool
	err = r.q(ctx).QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM mw_local_account WHERE principal_id::text = $1 AND disabled_at IS NOT NULL
	)`, principalID).Scan(&disabled)
	if err != nil {
		return false, err
	}
	return !disabled, nil
}
