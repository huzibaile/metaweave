// Package design 是设计工作台草稿（DEF-034）的 PostgreSQL 持久化。
package design

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/design"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

const draftColumns = `id, kind, name, definition, revision,
	created_by, updated_by, created_at, updated_at`

// Repository 实现设计草稿持久化；条件更新保证修订号的原子性，在线状态按人存储。
type Repository struct{ pool *pgxpool.Pool }

// NewRepository 创建仓储。
func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

func (r *Repository) q(ctx context.Context) dbtx.Querier { return dbtx.From(ctx, r.pool) }

func scanDraft(row pgx.Row) (domain.Draft, error) {
	var d domain.Draft
	var kind string
	var raw []byte
	err := row.Scan(&d.ID, &kind, &d.Name, &raw, &d.Revision,
		&d.CreatedBy, &d.UpdatedBy, &d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		return domain.Draft{}, err
	}
	d.Kind = domain.Kind(kind)
	var definition map[string]any
	if err := json.Unmarshal(raw, &definition); err != nil {
		return domain.Draft{}, err
	}
	d.Definition = definition
	return d, nil
}

// Create 插入草稿。
func (r *Repository) Create(ctx context.Context, d domain.Draft) error {
	raw, err := json.Marshal(d.Definition)
	if err != nil {
		return err
	}
	_, err = r.q(ctx).Exec(ctx, `INSERT INTO mw_design_draft
		(id, kind, name, definition, revision, created_by, updated_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7, $8, $9)`,
		d.ID, string(d.Kind), d.Name, string(raw), d.Revision, d.CreatedBy, d.UpdatedBy, d.CreatedAt, d.UpdatedAt)
	return err
}

// Get 按 id 读取草稿；不存在返回 (nil, nil)。
func (r *Repository) Get(ctx context.Context, id string) (*domain.Draft, error) {
	row := r.q(ctx).QueryRow(ctx, `SELECT `+draftColumns+` FROM mw_design_draft WHERE id = $1`, id)
	d, err := scanDraft(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// List 按类型列出草稿（kind 为空表示全部），最近更新的在前。
func (r *Repository) List(ctx context.Context, kind domain.Kind) ([]domain.Draft, error) {
	query := `SELECT ` + draftColumns + ` FROM mw_design_draft`
	args := []any{}
	if kind != "" {
		query += ` WHERE kind = $1`
		args = append(args, string(kind))
	}
	query += ` ORDER BY updated_at DESC, id ASC`
	rows, err := r.q(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Draft, 0)
	for rows.Next() {
		d, err := scanDraft(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Save 条件更新：仅当修订号匹配才写入；不检查排他租约（多人协作，冲突由调用方处理）。
func (r *Repository) Save(ctx context.Context, id, name string, definition []byte, baseRevision int, actor string, now time.Time) (domain.Draft, error) {
	row := r.q(ctx).QueryRow(ctx, `UPDATE mw_design_draft
		SET name = $2, definition = $3::jsonb, revision = revision + 1, updated_by = $4, updated_at = $5
		WHERE id = $1 AND revision = $6
		RETURNING `+draftColumns,
		id, name, string(definition), actor, now, baseRevision)
	saved, err := scanDraft(row)
	if err == nil {
		return saved, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Draft{}, err
	}
	return domain.Draft{}, r.diagnose(ctx, id, baseRevision)
}

// diagnose 在条件更新未命中时区分不存在与修订冲突。
func (r *Repository) diagnose(ctx context.Context, id string, baseRevision int) error {
	current, err := r.Get(ctx, id)
	if err != nil {
		return err
	}
	if current == nil {
		return domain.ErrNotFound
	}
	if current.Revision != baseRevision {
		return domain.ErrRevisionConflict
	}
	return domain.ErrRevisionConflict
}

// Delete 删除草稿；不存在返回 ErrNotFound。在线状态随外键级联删除。
func (r *Repository) Delete(ctx context.Context, id, actor string, now time.Time) error {
	tag, err := r.q(ctx).Exec(ctx, `DELETE FROM mw_design_draft WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	return domain.ErrNotFound
}

// TouchPresence 写入/续期一人的在线状态（每用户一行），返回草稿当前内容。
func (r *Repository) TouchPresence(ctx context.Context, id, actor string, now, expiresAt time.Time) (domain.Draft, error) {
	current, err := r.Get(ctx, id)
	if err != nil {
		return domain.Draft{}, err
	}
	if current == nil {
		return domain.Draft{}, domain.ErrNotFound
	}
	_, err = r.q(ctx).Exec(ctx, `INSERT INTO mw_design_editor_presence
		(draft_id, principal_id, last_seen_at, expires_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (draft_id, principal_id) DO UPDATE
		SET last_seen_at = EXCLUDED.last_seen_at, expires_at = EXCLUDED.expires_at`,
		id, actor, now, expiresAt)
	if err != nil {
		return domain.Draft{}, err
	}
	return *current, nil
}

// ReleasePresence 删除本人的在线状态；幂等。
func (r *Repository) ReleasePresence(ctx context.Context, id, actor string) error {
	_, err := r.q(ctx).Exec(ctx, `DELETE FROM mw_design_editor_presence
		WHERE draft_id = $1 AND principal_id = $2`, id, actor)
	return err
}

// ListPresence 返回尚未过期的在线协作者，最近活跃的在前。
func (r *Repository) ListPresence(ctx context.Context, id string, now time.Time) ([]domain.Editor, error) {
	rows, err := r.q(ctx).Query(ctx, `SELECT principal_id, last_seen_at
		FROM mw_design_editor_presence
		WHERE draft_id = $1 AND expires_at > $2
		ORDER BY last_seen_at DESC, principal_id ASC`, id, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Editor, 0)
	for rows.Next() {
		var e domain.Editor
		if err := rows.Scan(&e.PrincipalID, &e.LastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
