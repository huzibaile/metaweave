// Package registry 是 DEF-046 私有包仓库的 PostgreSQL 适配器。
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/registry"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

const artifactMetaColumns = `namespace, name, version, kind, sha256, size, manifest_digest,
	signature_key_id, status, published_by, published_at, yanked_at, yank_reason`

const artifactColumns = `namespace, name, version, kind, sha256, size, manifest_digest,
	signature_key_id, manifest, status, published_by, published_at, yanked_at, yank_reason`

// Store 实现 app/registry.Store，并在事务上下文中自动复用 dbtx 事务。
type Store struct {
	pool *pgxpool.Pool
}

// NewStore 创建 PostgreSQL 注册表仓储。
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// RunInTx 使 Store 实现 dbtx.TxRunner，供服务在同一事务中完成发布/状态变更与审计。
func (s *Store) RunInTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return dbtx.RunInTx(ctx, s.pool, fn)
}

func (s *Store) q(ctx context.Context) dbtx.Querier {
	return dbtx.From(ctx, s.pool)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanArtifactMeta(row rowScanner) (*domain.Artifact, error) {
	var (
		artifact domain.Artifact
		status   string
		yankedAt *time.Time
	)
	if err := row.Scan(
		&artifact.Namespace, &artifact.Name, &artifact.Version, &artifact.Kind,
		&artifact.SHA256, &artifact.Size, &artifact.ManifestDigest, &artifact.SignatureKeyID,
		&status, &artifact.PublishedBy, &artifact.PublishedAt, &yankedAt, &artifact.YankReason,
	); err != nil {
		return nil, err
	}
	artifact.Status = domain.Status(status)
	artifact.YankedAt = yankedAt
	return &artifact, nil
}

func scanArtifact(row rowScanner) (*domain.Artifact, error) {
	var (
		artifact domain.Artifact
		manifest []byte
		status   string
		yankedAt *time.Time
	)
	if err := row.Scan(
		&artifact.Namespace, &artifact.Name, &artifact.Version, &artifact.Kind,
		&artifact.SHA256, &artifact.Size, &artifact.ManifestDigest, &artifact.SignatureKeyID,
		&manifest, &status, &artifact.PublishedBy, &artifact.PublishedAt, &yankedAt, &artifact.YankReason,
	); err != nil {
		return nil, err
	}
	artifact.Manifest = append([]byte(nil), manifest...)
	artifact.Status = domain.Status(status)
	artifact.YankedAt = yankedAt
	return &artifact, nil
}

// GetArtifact 读取制品元数据与已存储的完整 manifest JSON（不读取 archive 字节）。
func (s *Store) GetArtifact(ctx context.Context, namespace, name, version string) (*domain.Artifact, error) {
	row := s.q(ctx).QueryRow(ctx,
		`SELECT `+artifactColumns+` FROM mw_package_artifact
		 WHERE namespace = $1 AND name = $2 AND version = $3`,
		namespace, name, version)
	artifact, err := scanArtifact(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get package artifact: %w", err)
	}
	return artifact, nil
}

// GetArchive 读取 archive 原始字节。
func (s *Store) GetArchive(ctx context.Context, namespace, name, version string) ([]byte, error) {
	var archive []byte
	err := s.q(ctx).QueryRow(ctx,
		`SELECT archive FROM mw_package_artifact
		 WHERE namespace = $1 AND name = $2 AND version = $3`,
		namespace, name, version).Scan(&archive)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get package archive: %w", err)
	}
	return append([]byte(nil), archive...), nil
}

// CreateArtifact 原子插入新版本；主键已存在（包括并发插入）时不做任何修改并返回
// domain.ErrConflict，由服务层重读后裁决幂等或冲突。
func (s *Store) CreateArtifact(ctx context.Context, artifact *domain.Artifact) error {
	status := artifact.Status
	if status == "" {
		status = domain.StatusActive
	}
	tag, err := s.q(ctx).Exec(ctx, `
		INSERT INTO mw_package_artifact (
			namespace, name, version, kind, sha256, size, manifest_digest, signature_key_id,
			manifest, archive, status, published_by, published_at, yanked_at, yank_reason
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (namespace, name, version) DO NOTHING`,
		artifact.Namespace, artifact.Name, artifact.Version, artifact.Kind,
		artifact.SHA256, artifact.Size, artifact.ManifestDigest, artifact.SignatureKeyID,
		string(artifact.Manifest), artifact.Archive, string(status),
		artifact.PublishedBy, artifact.PublishedAt, artifact.YankedAt, artifact.YankReason,
	)
	if err != nil {
		return fmt.Errorf("insert package artifact: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrConflict
	}
	return nil
}

// UpdateStatus 仅在当前状态等于 from 时原子改成 to；返回是否更新了行。
func (s *Store) UpdateStatus(ctx context.Context, namespace, name, version string, from, to domain.Status, yankedAt *time.Time, yankReason string) (bool, error) {
	tag, err := s.q(ctx).Exec(ctx, `
		UPDATE mw_package_artifact
		SET status = $5, yanked_at = $6, yank_reason = $7
		WHERE namespace = $1 AND name = $2 AND version = $3 AND status = $4`,
		namespace, name, version, string(from), string(to), yankedAt, yankReason,
	)
	if err != nil {
		return false, fmt.Errorf("update package artifact status: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// ListArtifacts 返回符合前缀与状态过滤的全部版本元数据（不读取 manifest/archive）。
// LIKE 通配符不用于前缀匹配，避免用户输入 "_" / "%" 被解释为模式。
func (s *Store) ListArtifacts(ctx context.Context, filter domain.ListFilter) ([]domain.Artifact, error) {
	rows, err := s.q(ctx).Query(ctx, `
		SELECT `+artifactMetaColumns+` FROM mw_package_artifact
		WHERE ($1 = '' OR left(namespace, length($1)) = $1)
		  AND ($2 = '' OR left(name, length($2)) = $2)
		  AND ($3::boolean OR status = 'active')
		ORDER BY namespace, name, published_at DESC, version DESC`,
		filter.NamespacePrefix, filter.NamePrefix, filter.IncludeYanked,
	)
	if err != nil {
		return nil, fmt.Errorf("list package artifacts: %w", err)
	}
	defer rows.Close()
	artifacts := make([]domain.Artifact, 0)
	for rows.Next() {
		artifact, scanErr := scanArtifactMeta(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan package artifact: %w", scanErr)
		}
		artifacts = append(artifacts, *artifact)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate package artifacts: %w", err)
	}
	return artifacts, nil
}

// GetKey 读取注册表信任 key 元数据。
func (s *Store) GetKey(ctx context.Context, keyID string) (*domain.Key, error) {
	var (
		key       domain.Key
		status    string
		revokedAt *time.Time
	)
	err := s.q(ctx).QueryRow(ctx, `
		SELECT key_id, public_key_base64, status, created_at, revoked_at
		FROM mw_package_registry_key WHERE key_id = $1`, keyID,
	).Scan(&key.KeyID, &key.PublicKeyBase64, &status, &key.CreatedAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get registry key: %w", err)
	}
	key.Status = domain.KeyStatus(status)
	key.RevokedAt = revokedAt
	return &key, nil
}

// CreateKey 原子插入 key；key_id 已存在时返回 domain.ErrKeyConflict。
func (s *Store) CreateKey(ctx context.Context, key *domain.Key) error {
	status := key.Status
	if status == "" {
		status = domain.KeyActive
	}
	tag, err := s.q(ctx).Exec(ctx, `
		INSERT INTO mw_package_registry_key (key_id, public_key_base64, status, created_at, revoked_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (key_id) DO NOTHING`,
		key.KeyID, key.PublicKeyBase64, string(status), key.CreatedAt, key.RevokedAt,
	)
	if err != nil {
		return fmt.Errorf("insert registry key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrKeyConflict
	}
	return nil
}

// RevokeKey 仅在 key 为 active 时吊销；返回是否更新了行。
func (s *Store) RevokeKey(ctx context.Context, keyID string, revokedAt time.Time) (bool, error) {
	tag, err := s.q(ctx).Exec(ctx, `
		UPDATE mw_package_registry_key
		SET status = 'revoked', revoked_at = $2
		WHERE key_id = $1 AND status = 'active'`, keyID, revokedAt)
	if err != nil {
		return false, fmt.Errorf("revoke registry key: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// ListKeys 返回全部数据库 key 元数据（按创建时间、key_id 排序）。
func (s *Store) ListKeys(ctx context.Context) ([]domain.Key, error) {
	rows, err := s.q(ctx).Query(ctx, `
		SELECT key_id, public_key_base64, status, created_at, revoked_at
		FROM mw_package_registry_key ORDER BY created_at, key_id`)
	if err != nil {
		return nil, fmt.Errorf("list registry keys: %w", err)
	}
	defer rows.Close()
	keys := make([]domain.Key, 0)
	for rows.Next() {
		var (
			key       domain.Key
			status    string
			revokedAt *time.Time
		)
		if scanErr := rows.Scan(&key.KeyID, &key.PublicKeyBase64, &status, &key.CreatedAt, &revokedAt); scanErr != nil {
			return nil, fmt.Errorf("scan registry key: %w", scanErr)
		}
		key.Status = domain.KeyStatus(status)
		key.RevokedAt = revokedAt
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate registry keys: %w", err)
	}
	return keys, nil
}

// AppendAudit 写入注册表安全审计。
func (s *Store) AppendAudit(ctx context.Context, entry *domain.AuditEntry) error {
	detail := entry.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("encode registry audit detail: %w", err)
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO mw_package_registry_audit (
			namespace, name, version, action, actor, detail, created_at
		) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7)`,
		entry.Namespace, entry.Name, entry.Version, entry.Action, entry.Actor, string(raw), entry.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert registry audit: %w", err)
	}
	return nil
}
