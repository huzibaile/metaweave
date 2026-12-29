// Package dms 使用 PostgreSQL 实现文档多版本管理仓储。
package dms

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/dms"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/pgerr"
)

const (
	// nodeNameConstraint 是节点同级名称唯一索引名。
	nodeNameConstraint = "dms_node_parent_name_key"
	// documentTitleConstraint 是节点内文档标题唯一索引名。
	documentTitleConstraint = "dms_document_node_title_key"
)

// Repository 使用 PostgreSQL 实现 domain.Repository。
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository 返回文档管理仓储。
func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

// RunInTx 在事务中执行 fn。
func (r *Repository) RunInTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return dbtx.RunInTx(ctx, r.pool, fn)
}

// CreateNode 插入节点。
func (r *Repository) CreateNode(ctx context.Context, node *domain.Node) error {
	var parent any
	if node.ParentID != "" {
		parent = node.ParentID
	}
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO dms_node (id, parent_id, node_type, name, sequence, created_by, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		node.ID, parent, string(node.Type), node.Name, node.Sequence, node.CreatedBy, node.CreatedAt,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, nodeNameConstraint) {
			return domain.ErrConflict
		}
		return fmt.Errorf("create dms node: %w", err)
	}
	return nil
}

// GetNode 读取节点。
func (r *Repository) GetNode(ctx context.Context, id string) (*domain.Node, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT id, COALESCE(parent_id, ''), node_type, name, sequence, created_by, created_at
		 FROM dms_node WHERE id=$1`, id)
	var node domain.Node
	if err := row.Scan(&node.ID, &node.ParentID, &node.Type, &node.Name, &node.Sequence, &node.CreatedBy, &node.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("get dms node: %w", err)
	}
	return &node, nil
}

// ListNodes 列出全部节点。
func (r *Repository) ListNodes(ctx context.Context) ([]domain.Node, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, COALESCE(parent_id, ''), node_type, name, sequence, created_by, created_at
		 FROM dms_node ORDER BY sequence, name`)
	if err != nil {
		return nil, fmt.Errorf("list dms nodes: %w", err)
	}
	defer rows.Close()
	nodes := make([]domain.Node, 0)
	for rows.Next() {
		var node domain.Node
		if err := rows.Scan(&node.ID, &node.ParentID, &node.Type, &node.Name, &node.Sequence, &node.CreatedBy, &node.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan dms node: %w", err)
		}
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}

// NodeChildCount 统计子节点数量。
func (r *Repository) NodeChildCount(ctx context.Context, id string) (int, error) {
	var count int
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT count(*) FROM dms_node WHERE parent_id=$1`, id).Scan(&count); err != nil {
		return 0, fmt.Errorf("count dms child nodes: %w", err)
	}
	return count, nil
}

// DeleteNode 删除节点。
func (r *Repository) DeleteNode(ctx context.Context, id string) error {
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx, `DELETE FROM dms_node WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("delete dms node: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// CreateDocument 插入文档。
func (r *Repository) CreateDocument(ctx context.Context, doc *domain.Document) error {
	var templateID any
	if doc.TemplateID != "" {
		templateID = doc.TemplateID
	}
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO dms_document (id, node_id, doc_type, title, template_id, current_version_no, state,
		   locked_by, locked_at, lock_expires_at, created_by, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		doc.ID, doc.NodeID, doc.DocType, doc.Title, templateID, doc.CurrentVersion, string(doc.State),
		doc.LockedBy, doc.LockedAt, doc.LockExpiresAt, doc.CreatedBy, doc.CreatedAt, doc.UpdatedAt,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, documentTitleConstraint) {
			return domain.ErrConflict
		}
		return fmt.Errorf("create dms document: %w", err)
	}
	return nil
}

// GetDocument 读取文档。
func (r *Repository) GetDocument(ctx context.Context, id string) (*domain.Document, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT id, node_id, doc_type, title, COALESCE(template_id, ''), current_version_no, state,
		   locked_by, locked_at, lock_expires_at, created_by, created_at, updated_at,
		   finalized_by, finalized_at, status_reason
		 FROM dms_document WHERE id=$1`, id)
	doc, err := scanDocument(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("get dms document: %w", err)
	}
	return doc, nil
}

// ListDocuments 按节点列出文档。
func (r *Repository) ListDocuments(ctx context.Context, nodeID string) ([]domain.Document, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, node_id, doc_type, title, COALESCE(template_id, ''), current_version_no, state,
		   locked_by, locked_at, lock_expires_at, created_by, created_at, updated_at,
		   finalized_by, finalized_at, status_reason
		 FROM dms_document WHERE node_id=$1 ORDER BY created_at, title`, nodeID)
	if err != nil {
		return nil, fmt.Errorf("list dms documents: %w", err)
	}
	defer rows.Close()
	docs := make([]domain.Document, 0)
	for rows.Next() {
		doc, err := scanDocument(rows)
		if err != nil {
			return nil, fmt.Errorf("scan dms document: %w", err)
		}
		docs = append(docs, *doc)
	}
	return docs, rows.Err()
}

// ListLinkedDocuments 列出通过引用挂在节点上的文档；主归属仍由文档的 node_id 决定。
func (r *Repository) ListLinkedDocuments(ctx context.Context, nodeID string) ([]domain.Document, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT d.id, d.node_id, d.doc_type, d.title, COALESCE(d.template_id, ''), d.current_version_no, d.state,
		   d.locked_by, d.locked_at, d.lock_expires_at, d.created_by, d.created_at, d.updated_at,
		   d.finalized_by, d.finalized_at, d.status_reason
		 FROM dms_document_link l
		 JOIN dms_document d ON d.id = l.document_id
		 WHERE l.node_id=$1 ORDER BY l.linked_at, d.title`, nodeID)
	if err != nil {
		return nil, fmt.Errorf("list linked dms documents: %w", err)
	}
	defer rows.Close()
	docs := make([]domain.Document, 0)
	for rows.Next() {
		doc, err := scanDocument(rows)
		if err != nil {
			return nil, fmt.Errorf("scan linked dms document: %w", err)
		}
		doc.Linked = true
		docs = append(docs, *doc)
	}
	return docs, rows.Err()
}

// CreateDocumentLink 新增文档到目标节点的引用。
func (r *Repository) CreateDocumentLink(ctx context.Context, link *domain.DocumentLink) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO dms_document_link (document_id, node_id, linked_by, linked_at)
		 VALUES ($1, $2, $3, $4)`,
		link.DocumentID, link.NodeID, link.LinkedBy, link.LinkedAt)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "dms_document_link_pkey") {
			return domain.ErrConflict
		}
		return fmt.Errorf("create dms document link: %w", err)
	}
	return nil
}

// DeleteDocumentLink 移除文档引用。
func (r *Repository) DeleteDocumentLink(ctx context.Context, documentID, nodeID string) error {
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`DELETE FROM dms_document_link WHERE document_id=$1 AND node_id=$2`, documentID, nodeID)
	if err != nil {
		return fmt.Errorf("delete dms document link: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ListDocumentLinks 列出文档的全部引用节点。
func (r *Repository) ListDocumentLinks(ctx context.Context, documentID string) ([]domain.DocumentLink, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT document_id, node_id, linked_by, linked_at
		 FROM dms_document_link WHERE document_id=$1 ORDER BY linked_at, node_id`, documentID)
	if err != nil {
		return nil, fmt.Errorf("list dms document links: %w", err)
	}
	defer rows.Close()
	links := make([]domain.DocumentLink, 0)
	for rows.Next() {
		var link domain.DocumentLink
		if err := rows.Scan(&link.DocumentID, &link.NodeID, &link.LinkedBy, &link.LinkedAt); err != nil {
			return nil, fmt.Errorf("scan dms document link: %w", err)
		}
		links = append(links, link)
	}
	return links, rows.Err()
}

// CountDocumentLinksByNode 统计指向该节点的引用数量。
func (r *Repository) CountDocumentLinksByNode(ctx context.Context, nodeID string) (int, error) {
	var count int
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT count(*) FROM dms_document_link WHERE node_id=$1`, nodeID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count dms document links: %w", err)
	}
	return count, nil
}

// SaveDocument 更新文档可变字段。
func (r *Repository) SaveDocument(ctx context.Context, doc *domain.Document) error {
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE dms_document SET title=$2, current_version_no=$3, state=$4, locked_by=$5, locked_at=$6,
		   lock_expires_at=$7, updated_at=$8, finalized_by=$9, finalized_at=$10, status_reason=$11
		 WHERE id=$1`,
		doc.ID, doc.Title, doc.CurrentVersion, string(doc.State), doc.LockedBy, doc.LockedAt,
		doc.LockExpiresAt, doc.UpdatedAt, doc.FinalizedBy, doc.FinalizedAt, doc.StatusReason,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err, documentTitleConstraint) {
			return domain.ErrConflict
		}
		return fmt.Errorf("save dms document: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DocumentCount 统计节点下文档数量。
func (r *Repository) DocumentCount(ctx context.Context, nodeID string) (int, error) {
	var count int
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT count(*) FROM dms_document WHERE node_id=$1`, nodeID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count dms documents: %w", err)
	}
	return count, nil
}

// NextVersionNo 返回文档下一个版本号。
func (r *Repository) NextVersionNo(ctx context.Context, documentID string) (int, error) {
	var next int
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT COALESCE(MAX(version_no), 0) + 1 FROM dms_version WHERE document_id=$1`,
		documentID).Scan(&next); err != nil {
		return 0, fmt.Errorf("next dms version: %w", err)
	}
	return next, nil
}

// CreateVersion 插入版本记录。
func (r *Repository) CreateVersion(ctx context.Context, version *domain.Version) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO dms_version (id, document_id, version_no, sha256, storage_key, size, filename,
		   content_type, label, comment, base_version_no, uploader, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		version.ID, version.DocumentID, version.VersionNo, version.SHA256, version.StorageKey,
		version.Size, version.Filename, version.ContentType, version.Label, version.Comment,
		version.BaseVersionNo, version.Uploader, version.CreatedAt,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err) {
			return domain.ErrConflict
		}
		return fmt.Errorf("create dms version: %w", err)
	}
	return nil
}

// GetVersion 读取文档版本。
func (r *Repository) GetVersion(ctx context.Context, documentID string, versionNo int) (*domain.Version, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT id, document_id, version_no, sha256, storage_key, size, filename, content_type,
		   label, comment, base_version_no, uploader, created_at
		 FROM dms_version WHERE document_id=$1 AND version_no=$2`, documentID, versionNo)
	version, err := scanVersion(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("get dms version: %w", err)
	}
	return version, nil
}

// ListVersions 列出文档版本。
func (r *Repository) ListVersions(ctx context.Context, documentID string) ([]domain.Version, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, document_id, version_no, sha256, storage_key, size, filename, content_type,
		   label, comment, base_version_no, uploader, created_at
		 FROM dms_version WHERE document_id=$1 ORDER BY version_no DESC`, documentID)
	if err != nil {
		return nil, fmt.Errorf("list dms versions: %w", err)
	}
	defer rows.Close()
	versions := make([]domain.Version, 0)
	for rows.Next() {
		version, err := scanVersion(rows)
		if err != nil {
			return nil, fmt.Errorf("scan dms version: %w", err)
		}
		versions = append(versions, *version)
	}
	return versions, rows.Err()
}

// CreateTemplate 插入模板。
func (r *Repository) CreateTemplate(ctx context.Context, template *domain.Template) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO dms_template (id, doc_type, name, current_version_no, created_by, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6)`,
		template.ID, template.DocType, template.Name, template.CurrentVersion, template.CreatedBy, template.CreatedAt)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "dms_template_doc_type_name_key") {
			return domain.ErrConflict
		}
		return fmt.Errorf("create dms template: %w", err)
	}
	return nil
}

// GetTemplate 读取模板。
func (r *Repository) GetTemplate(ctx context.Context, id string) (*domain.Template, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT id, doc_type, name, current_version_no, created_by, created_at FROM dms_template WHERE id=$1`, id)
	var template domain.Template
	if err := row.Scan(&template.ID, &template.DocType, &template.Name, &template.CurrentVersion,
		&template.CreatedBy, &template.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("get dms template: %w", err)
	}
	return &template, nil
}

// ListTemplates 列出模板。
func (r *Repository) ListTemplates(ctx context.Context) ([]domain.Template, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, doc_type, name, current_version_no, created_by, created_at FROM dms_template ORDER BY doc_type, name`)
	if err != nil {
		return nil, fmt.Errorf("list dms templates: %w", err)
	}
	defer rows.Close()
	templates := make([]domain.Template, 0)
	for rows.Next() {
		var template domain.Template
		if err := rows.Scan(&template.ID, &template.DocType, &template.Name, &template.CurrentVersion,
			&template.CreatedBy, &template.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan dms template: %w", err)
		}
		templates = append(templates, template)
	}
	return templates, rows.Err()
}

// NextTemplateVersionNo 返回模板下一个版本号。
func (r *Repository) NextTemplateVersionNo(ctx context.Context, templateID string) (int, error) {
	var next int
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT COALESCE(MAX(version_no), 0) + 1 FROM dms_template_version WHERE template_id=$1`,
		templateID).Scan(&next); err != nil {
		return 0, fmt.Errorf("next dms template version: %w", err)
	}
	return next, nil
}

// CreateTemplateVersion 插入模板版本。
func (r *Repository) CreateTemplateVersion(ctx context.Context, version *domain.TemplateVersion) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO dms_template_version (id, template_id, version_no, sha256, storage_key, size,
		   filename, content_type, uploader, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		version.ID, version.TemplateID, version.VersionNo, version.SHA256, version.StorageKey,
		version.Size, version.Filename, version.ContentType, version.Uploader, version.CreatedAt)
	if err != nil {
		if pgerr.IsUniqueViolation(err) {
			return domain.ErrConflict
		}
		return fmt.Errorf("create dms template version: %w", err)
	}
	return nil
}

// GetTemplateVersion 读取模板版本。
func (r *Repository) GetTemplateVersion(ctx context.Context, templateID string, versionNo int) (*domain.TemplateVersion, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT id, template_id, version_no, sha256, storage_key, size, filename, content_type, uploader, created_at
		 FROM dms_template_version WHERE template_id=$1 AND version_no=$2`, templateID, versionNo)
	var version domain.TemplateVersion
	if err := row.Scan(&version.ID, &version.TemplateID, &version.VersionNo, &version.SHA256,
		&version.StorageKey, &version.Size, &version.Filename, &version.ContentType,
		&version.Uploader, &version.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("get dms template version: %w", err)
	}
	return &version, nil
}

// ListTemplateVersions 列出模板版本。
func (r *Repository) ListTemplateVersions(ctx context.Context, templateID string) ([]domain.TemplateVersion, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, template_id, version_no, sha256, storage_key, size, filename, content_type, uploader, created_at
		 FROM dms_template_version WHERE template_id=$1 ORDER BY version_no DESC`, templateID)
	if err != nil {
		return nil, fmt.Errorf("list dms template versions: %w", err)
	}
	defer rows.Close()
	versions := make([]domain.TemplateVersion, 0)
	for rows.Next() {
		var version domain.TemplateVersion
		if err := rows.Scan(&version.ID, &version.TemplateID, &version.VersionNo, &version.SHA256,
			&version.StorageKey, &version.Size, &version.Filename, &version.ContentType,
			&version.Uploader, &version.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan dms template version: %w", err)
		}
		versions = append(versions, version)
	}
	return versions, rows.Err()
}

// SetTemplateCurrent 更新模板当前版本。
func (r *Repository) SetTemplateCurrent(ctx context.Context, templateID string, versionNo int) error {
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE dms_template SET current_version_no=$2 WHERE id=$1`, templateID, versionNo)
	if err != nil {
		return fmt.Errorf("update dms template current: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ListAllDocuments 列出全部文档，供管理员重建检索索引。
func (r *Repository) ListAllDocuments(ctx context.Context) ([]domain.Document, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT id, node_id, doc_type, title, COALESCE(template_id, ''), current_version_no, state,
		   locked_by, locked_at, lock_expires_at, created_by, created_at, updated_at,
		   finalized_by, finalized_at, status_reason
		 FROM dms_document ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list all dms documents: %w", err)
	}
	defer rows.Close()
	docs := make([]domain.Document, 0)
	for rows.Next() {
		doc, err := scanDocument(rows)
		if err != nil {
			return nil, fmt.Errorf("scan dms document: %w", err)
		}
		docs = append(docs, *doc)
	}
	return docs, rows.Err()
}

// UpsertSearchIndex 写入或替换文档当前版本的检索索引。
// search_vector 由应用层切词后的空格分隔词元经 to_tsvector('simple', …) 生成，
// 因此中文二元组与拉丁词元都以完整词位入库，可被 GIN 索引直接命中。
func (r *Repository) UpsertSearchIndex(ctx context.Context, index *domain.DocumentIndex) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`INSERT INTO dms_search_index (document_id, version_no, sha256, index_status, content_text, search_vector, indexed_at)
		 VALUES ($1, $2, $3, $4, $5, to_tsvector('simple', $6), $7)
		 ON CONFLICT (document_id) DO UPDATE SET
		   version_no = EXCLUDED.version_no,
		   sha256 = EXCLUDED.sha256,
		   index_status = EXCLUDED.index_status,
		   content_text = EXCLUDED.content_text,
		   search_vector = EXCLUDED.search_vector,
		   indexed_at = EXCLUDED.indexed_at`,
		index.DocumentID, index.VersionNo, index.SHA256, string(index.Status), index.ContentText,
		strings.Join(index.Tokens, " "), index.IndexedAt,
	)
	if err != nil {
		return fmt.Errorf("upsert dms search index: %w", err)
	}
	return nil
}

// SearchDocuments 执行检索。TSQuery 非空时走 GIN 全文索引并可按标题子串命中；
// TSQuery 为空时退化为标题与正文的大小写不敏感子串匹配。
// 索引行通过 version_no = current_version_no 关联，旧版本正文永远不会被检出。
func (r *Repository) SearchDocuments(ctx context.Context, query domain.SearchQuery) ([]domain.SearchHit, error) {
	limit := query.Limit
	if limit <= 0 {
		limit = 20
	}
	if query.TSQuery == "" {
		return r.searchDocumentsSubstring(ctx, query.Normalized, limit)
	}
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT d.id, d.node_id, COALESCE(n.name, ''), d.title, d.doc_type, d.state,
		   d.current_version_no, d.updated_at, COALESCE(i.content_text, ''), COALESCE(i.index_status, '')
		 FROM dms_document d
		 LEFT JOIN dms_node n ON n.id = d.node_id
		 LEFT JOIN dms_search_index i ON i.document_id = d.id AND i.version_no = d.current_version_no
		 WHERE (i.search_vector IS NOT NULL AND i.search_vector @@ to_tsquery('simple', $1))
		    OR strpos(lower(d.title), $2) > 0
		 ORDER BY
		   CASE WHEN strpos(lower(d.title), $2) > 0 THEN 0 ELSE 1 END,
		   COALESCE(ts_rank_cd(i.search_vector, to_tsquery('simple', $1)), 0) DESC,
		   d.updated_at DESC, d.id
		 LIMIT $3`, query.TSQuery, query.Normalized, limit)
	if err != nil {
		return nil, fmt.Errorf("search dms documents: %w", err)
	}
	defer rows.Close()
	return scanSearchHits(rows)
}

func (r *Repository) searchDocumentsSubstring(ctx context.Context, needle string, limit int) ([]domain.SearchHit, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT d.id, d.node_id, COALESCE(n.name, ''), d.title, d.doc_type, d.state,
		   d.current_version_no, d.updated_at, COALESCE(i.content_text, ''), COALESCE(i.index_status, '')
		 FROM dms_document d
		 LEFT JOIN dms_node n ON n.id = d.node_id
		 LEFT JOIN dms_search_index i ON i.document_id = d.id AND i.version_no = d.current_version_no
		 WHERE strpos(lower(d.title), $1) > 0
		    OR (i.document_id IS NOT NULL AND strpos(lower(i.content_text), $1) > 0)
		 ORDER BY CASE WHEN strpos(lower(d.title), $1) > 0 THEN 0 ELSE 1 END,
		   d.updated_at DESC, d.id
		 LIMIT $2`, needle, limit)
	if err != nil {
		return nil, fmt.Errorf("search dms documents by substring: %w", err)
	}
	defer rows.Close()
	return scanSearchHits(rows)
}

func scanSearchHits(rows pgx.Rows) ([]domain.SearchHit, error) {
	hits := make([]domain.SearchHit, 0)
	for rows.Next() {
		var hit domain.SearchHit
		var state, status string
		if err := rows.Scan(&hit.DocumentID, &hit.NodeID, &hit.NodeName, &hit.Title, &hit.DocType,
			&state, &hit.CurrentVersion, &hit.UpdatedAt, &hit.ContentText, &status); err != nil {
			return nil, fmt.Errorf("scan dms search hit: %w", err)
		}
		hit.State = domain.State(state)
		hit.IndexStatus = domain.IndexStatus(status)
		hits = append(hits, hit)
	}
	return hits, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanDocument(row rowScanner) (*domain.Document, error) {
	var doc domain.Document
	var lockedAt, expiresAt, finalizedAt *time.Time
	var state string
	if err := row.Scan(&doc.ID, &doc.NodeID, &doc.DocType, &doc.Title, &doc.TemplateID,
		&doc.CurrentVersion, &state, &doc.LockedBy, &lockedAt, &expiresAt, &doc.CreatedBy,
		&doc.CreatedAt, &doc.UpdatedAt, &doc.FinalizedBy, &finalizedAt, &doc.StatusReason); err != nil {
		return nil, err
	}
	doc.State = domain.State(state)
	doc.LockedAt = lockedAt
	doc.LockExpiresAt = expiresAt
	doc.FinalizedAt = finalizedAt
	return &doc, nil
}

func scanVersion(row rowScanner) (*domain.Version, error) {
	var version domain.Version
	if err := row.Scan(&version.ID, &version.DocumentID, &version.VersionNo, &version.SHA256,
		&version.StorageKey, &version.Size, &version.Filename, &version.ContentType,
		&version.Label, &version.Comment, &version.BaseVersionNo, &version.Uploader,
		&version.CreatedAt); err != nil {
		return nil, err
	}
	return &version, nil
}
