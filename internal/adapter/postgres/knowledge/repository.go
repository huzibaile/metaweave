// Package knowledge 提供 AI 知识切片的 PostgreSQL 实现。
package knowledge

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/knowledge"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

// Repository 是基于 PostgreSQL 的知识切片仓储。
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository 创建知识切片仓储。
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

var _ domain.Store = (*Repository)(nil)

// ReplaceDocument 以事务方式替换一个文档的全部切片。
func (r *Repository) ReplaceDocument(ctx context.Context, resourceID, documentID string, chunks []domain.Chunk) error {
	return dbtx.RunInTx(ctx, r.pool, func(ctx context.Context) error {
		if _, err := dbtx.From(ctx, r.pool).Exec(ctx,
			`DELETE FROM mw_ai_knowledge_chunk WHERE resource_id=$1::uuid AND document_id=$2`,
			resourceID, documentID); err != nil {
			return fmt.Errorf("delete knowledge chunks: %w", err)
		}
		for _, chunk := range chunks {
			permissions := chunk.Permissions
			if permissions == nil {
				permissions = []string{}
			}
			if _, err := dbtx.From(ctx, r.pool).Exec(ctx,
				`INSERT INTO mw_ai_knowledge_chunk
				 (resource_id, document_id, table_name, chunk_index, content, permissions, embedding, org_unit_id, created_by, updated_at)
				 VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, NULLIF($8,'')::uuid, $9, now())`,
				chunk.ResourceID, chunk.DocumentID, chunk.TableName, chunk.ChunkIndex, chunk.Content, permissions, chunk.Embedding, chunk.OrgUnitID, chunk.CreatedBy); err != nil {
				return fmt.Errorf("insert knowledge chunk: %w", err)
			}
		}
		return nil
	})
}

// DeleteDocument 删除一个文档的全部切片。
func (r *Repository) DeleteDocument(ctx context.Context, resourceID, documentID string) error {
	if _, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`DELETE FROM mw_ai_knowledge_chunk WHERE resource_id=$1::uuid AND document_id=$2`,
		resourceID, documentID); err != nil {
		return fmt.Errorf("delete knowledge chunks: %w", err)
	}
	return nil
}

// Candidates 返回资源内符合范围过滤的候选切片，最多 limit 条。
// 相似度在应用层计算，避免依赖 pgvector 扩展。
func (r *Repository) Candidates(ctx context.Context, filter domain.Filter, limit int) ([]domain.Chunk, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	query := `SELECT id::text, resource_id::text, document_id, table_name, chunk_index, content, permissions, embedding,
	                 COALESCE(org_unit_id::text,''), created_by, updated_at
	          FROM mw_ai_knowledge_chunk WHERE resource_id=$1::uuid`
	args := []any{filter.ResourceID}
	if filter.SelfPrincipal != "" {
		args = append(args, filter.SelfPrincipal)
		query += fmt.Sprintf(" AND created_by=$%d", len(args))
	} else if len(filter.OrgIDs) > 0 {
		args = append(args, filter.OrgIDs)
		query += fmt.Sprintf(" AND org_unit_id = ANY($%d::uuid[])", len(args))
	}
	args = append(args, limit)
	query += fmt.Sprintf(" ORDER BY updated_at DESC, id LIMIT $%d", len(args))

	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query knowledge candidates: %w", err)
	}
	defer rows.Close()
	var chunks []domain.Chunk
	for rows.Next() {
		var chunk domain.Chunk
		if err := rows.Scan(&chunk.ID, &chunk.ResourceID, &chunk.DocumentID, &chunk.TableName, &chunk.ChunkIndex,
			&chunk.Content, &chunk.Permissions, &chunk.Embedding, &chunk.OrgUnitID, &chunk.CreatedBy, &chunk.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan knowledge chunk: %w", err)
		}
		chunks = append(chunks, chunk)
	}
	return chunks, rows.Err()
}
