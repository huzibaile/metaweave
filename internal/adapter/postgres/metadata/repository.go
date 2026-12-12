// Package metadata 提供元数据仓储的 PostgreSQL 实现。
package metadata

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/pgerr"
)

const (
	packageColumns  = "id, namespace, name, kind, description, version, disabled_at, created_at, updated_at"
	resourceColumns = "id, package_id, logical_id, name, kind, description, label, plural_label, deprecated, created_at, updated_at"
	fieldColumns    = "id, resource_id, logical_id, name, label, field_type, required, unique_constraint, indexed, default_value, formula, reference_resource_id, read_permission, write_permission, sort_order, deprecated, created_at, updated_at"
	relationColumns = "id, package_id, name, source_resource_id, target_resource_id, kind, owner_field, created_at, updated_at"
	installColumns  = "id, package_id, operation, from_version, to_version, revision_id, outcome, message, created_at"
)

// Repository 是基于 PostgreSQL 的元数据仓储。
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository 创建由 pgx 连接池支撑的元数据仓储。
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

var _ domain.Repository = (*Repository)(nil)

// CreatePackage 插入一个包；命名空间重复时返回 domain.ErrAlreadyExists。
func (r *Repository) CreatePackage(ctx context.Context, p *domain.Package) error {
	query := `INSERT INTO mw_package (id, namespace, name, kind, description, version, created_at, updated_at)
			  VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, p.ID, p.Namespace, p.Name, p.Kind, p.Description, p.Version, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "mw_package_namespace_key") {
			return domain.ErrAlreadyExists
		}
		return fmt.Errorf("create package: %w", err)
	}
	return nil
}

// GetPackageByNamespace 按命名空间加载包，不存在时返回 domain.ErrNotFound。
func (r *Repository) GetPackageByNamespace(ctx context.Context, namespace string) (*domain.Package, error) {
	query := `SELECT ` + packageColumns + ` FROM mw_package WHERE namespace = $1`
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, namespace)
	p := &domain.Package{}
	err := row.Scan(&p.ID, &p.Namespace, &p.Name, &p.Kind, &p.Description, &p.Version, &p.DisabledAt, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get package by namespace: %w", err)
	}
	return p, nil
}

// ListPackages 按命名空间顺序返回所有包。
func (r *Repository) ListPackages(ctx context.Context) ([]domain.Package, error) {
	query := `SELECT ` + packageColumns + ` FROM mw_package ORDER BY namespace`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list packages: %w", err)
	}
	defer rows.Close()
	return scanPackages(rows)
}

// CreateResource 插入一个资源；包内逻辑 ID 重复时返回 domain.ErrAlreadyExists。
func (r *Repository) CreateResource(ctx context.Context, res *domain.Resource) error {
	query := `INSERT INTO mw_resource (id, package_id, logical_id, name, kind, description, label, plural_label, deprecated, created_at, updated_at)
			  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, res.ID, res.PackageID, res.LogicalID, res.Name, res.Kind, res.Description, res.Label, res.PluralLabel, res.Deprecated, res.CreatedAt, res.UpdatedAt)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "mw_resource_package_id_logical_id_key") {
			return domain.ErrAlreadyExists
		}
		return fmt.Errorf("create resource: %w", err)
	}
	return nil
}

// GetResourceByLogicalID 按包和逻辑 ID 加载资源。
func (r *Repository) GetResourceByLogicalID(ctx context.Context, packageID, logicalID string) (*domain.Resource, error) {
	query := `SELECT ` + resourceColumns + `
			  FROM mw_resource WHERE package_id = $1 AND logical_id = $2`
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, packageID, logicalID)
	res := &domain.Resource{}
	err := row.Scan(&res.ID, &res.PackageID, &res.LogicalID, &res.Name, &res.Kind, &res.Description, &res.Label, &res.PluralLabel, &res.Deprecated, &res.CreatedAt, &res.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get resource by logical id: %w", err)
	}
	return res, nil
}

// ListResourcesByPackage 按名称顺序返回某个包的资源。
func (r *Repository) ListResourcesByPackage(ctx context.Context, packageID string) ([]domain.Resource, error) {
	query := `SELECT ` + resourceColumns + `
			  FROM mw_resource WHERE package_id = $1 ORDER BY name`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, packageID)
	if err != nil {
		return nil, fmt.Errorf("list resources by package: %w", err)
	}
	defer rows.Close()
	return scanResources(rows)
}

// CreateField 插入一个字段；资源内逻辑 ID 重复时返回 domain.ErrAlreadyExists。
func (r *Repository) CreateField(ctx context.Context, f *domain.Field) error {
	query := `INSERT INTO mw_field (id, resource_id, logical_id, name, label, field_type, required, unique_constraint, indexed, default_value, formula, reference_resource_id, read_permission, write_permission, sort_order, deprecated, created_at, updated_at)
			  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query,
		f.ID, f.ResourceID, f.LogicalID, f.Name, f.Label, f.FieldType,
		f.Required, f.Unique, f.Indexed, f.DefaultValue, f.Formula,
		nullString(f.ReferenceResourceID), f.ReadPermission, f.WritePermission, f.SortOrder, f.Deprecated, f.CreatedAt, f.UpdatedAt)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "mw_field_resource_id_logical_id_key") {
			return domain.ErrAlreadyExists
		}
		return fmt.Errorf("create field: %w", err)
	}
	return nil
}

// ListFieldsByResource 按展示顺序返回某个资源的字段。
func (r *Repository) ListFieldsByResource(ctx context.Context, resourceID string) ([]domain.Field, error) {
	query := `SELECT ` + fieldColumns + `
			  FROM mw_field WHERE resource_id = $1 ORDER BY sort_order, name`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, resourceID)
	if err != nil {
		return nil, fmt.Errorf("list fields by resource: %w", err)
	}
	defer rows.Close()
	return scanFields(rows)
}

// CreateRelation 插入两个资源之间的关系。
func (r *Repository) CreateRelation(ctx context.Context, rel *domain.Relation) error {
	query := `INSERT INTO mw_relation (id, package_id, name, source_resource_id, target_resource_id, kind, owner_field, created_at, updated_at)
			  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, rel.ID, rel.PackageID, rel.Name, rel.SourceResourceID, rel.TargetResourceID, rel.Kind, rel.OwnerField, rel.CreatedAt, rel.UpdatedAt)
	if err != nil {
		return fmt.Errorf("create relation: %w", err)
	}
	return nil
}

// CreateRevision 插入一个不可变修订版本；包版本重复时返回 domain.ErrAlreadyExists。
func (r *Repository) CreateRevision(ctx context.Context, rev *domain.Revision) error {
	query := `INSERT INTO mw_metadata_revision (id, package_id, version, snapshot, manifest_digest, created_at, created_by)
			  VALUES ($1, $2, $3, $4, $5, $6, $7)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, rev.ID, rev.PackageID, rev.Version, rev.Snapshot, rev.ManifestDigest, rev.CreatedAt, rev.CreatedBy)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "mw_metadata_revision_package_id_version_key") {
			return domain.ErrAlreadyExists
		}
		return fmt.Errorf("create revision: %w", err)
	}
	return nil
}

// GetRevision 按 ID 加载修订版本。
func (r *Repository) GetRevision(ctx context.Context, revisionID string) (*domain.Revision, error) {
	query := `SELECT id, package_id, version, snapshot, manifest_digest, created_at, created_by FROM mw_metadata_revision WHERE id = $1`
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, revisionID)
	rev := &domain.Revision{}
	err := row.Scan(&rev.ID, &rev.PackageID, &rev.Version, &rev.Snapshot, &rev.ManifestDigest, &rev.CreatedAt, &rev.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get revision: %w", err)
	}
	return rev, nil
}

// CreatePublishRecord 存储某个包当前已发布的修订版本指针。
func (r *Repository) CreatePublishRecord(ctx context.Context, pr *domain.PublishRecord) error {
	query := `INSERT INTO mw_metadata_publish (id, package_id, revision_id, version, published_at, published_by)
			  VALUES ($1, $2, $3, $4, $5, $6)
			  ON CONFLICT (package_id) DO UPDATE SET
			      revision_id = EXCLUDED.revision_id,
			      version = EXCLUDED.version,
			      published_at = EXCLUDED.published_at,
			      published_by = EXCLUDED.published_by`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, pr.ID, pr.PackageID, pr.RevisionID, pr.Version, pr.PublishedAt, pr.PublishedBy)
	if err != nil {
		return fmt.Errorf("create publish record: %w", err)
	}
	return nil
}

// GetPublishedRevision 返回某个包当前的发布记录。
func (r *Repository) GetPublishedRevision(ctx context.Context, packageID string) (*domain.PublishRecord, error) {
	query := `SELECT id, package_id, revision_id, version, published_at, published_by FROM mw_metadata_publish WHERE package_id = $1`
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, packageID)
	pr := &domain.PublishRecord{}
	err := row.Scan(&pr.ID, &pr.PackageID, &pr.RevisionID, &pr.Version, &pr.PublishedAt, &pr.PublishedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get published revision: %w", err)
	}
	return pr, nil
}

// LoadPublishedPackage 从其已发布的修订版本组装包、资源、字段和关系。
func (r *Repository) LoadPublishedPackage(ctx context.Context, packageID string) (*domain.PublishedPackage, error) {
	pkg, err := r.loadPackage(ctx, packageID)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, nil
	}
	resources, err := r.ListResourcesByPackage(ctx, packageID)
	if err != nil {
		return nil, err
	}
	fields := make([]domain.Field, 0)
	for _, res := range resources {
		resFields, err := r.ListFieldsByResource(ctx, res.ID)
		if err != nil {
			return nil, err
		}
		fields = append(fields, resFields...)
	}
	relations, err := r.ListRelationsByPackage(ctx, packageID)
	if err != nil {
		return nil, err
	}
	return &domain.PublishedPackage{
		Package:   *pkg,
		Resources: resources,
		Fields:    fields,
		Relations: relations,
	}, nil
}

func (r *Repository) loadPackage(ctx context.Context, packageID string) (*domain.Package, error) {
	query := `SELECT ` + packageColumns + ` FROM mw_package WHERE id = $1`
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, packageID)
	p := &domain.Package{}
	err := row.Scan(&p.ID, &p.Namespace, &p.Name, &p.Kind, &p.Description, &p.Version, &p.DisabledAt, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load package: %w", err)
	}
	return p, nil
}

func scanPackages(rows pgx.Rows) ([]domain.Package, error) {
	return collectRows(rows, "package", "packages", func(p *domain.Package) error {
		return rows.Scan(&p.ID, &p.Namespace, &p.Name, &p.Kind, &p.Description, &p.Version, &p.DisabledAt, &p.CreatedAt, &p.UpdatedAt)
	})
}

func scanResources(rows pgx.Rows) ([]domain.Resource, error) {
	return collectRows(rows, "resource", "resources", func(res *domain.Resource) error {
		return rows.Scan(&res.ID, &res.PackageID, &res.LogicalID, &res.Name, &res.Kind, &res.Description, &res.Label, &res.PluralLabel, &res.Deprecated, &res.CreatedAt, &res.UpdatedAt)
	})
}

func scanFields(rows pgx.Rows) ([]domain.Field, error) {
	return collectRows(rows, "field", "fields", func(f *domain.Field) error {
		var refID *string
		if err := rows.Scan(&f.ID, &f.ResourceID, &f.LogicalID, &f.Name, &f.Label, &f.FieldType, &f.Required, &f.Unique, &f.Indexed, &f.DefaultValue, &f.Formula, &refID, &f.ReadPermission, &f.WritePermission, &f.SortOrder, &f.Deprecated, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return err
		}
		if refID != nil {
			f.ReferenceResourceID = *refID
		}
		return nil
	})
}

// collectRows 统一迭代、扫描、错误包装与资源收尾。
// 空结果保持 nil 切片，与历史行为一致。
func collectRows[T any](rows pgx.Rows, entity, plural string, scan func(*T) error) ([]T, error) {
	var items []T
	for rows.Next() {
		var item T
		if err := scan(&item); err != nil {
			return nil, fmt.Errorf("scan %s: %w", entity, err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s: %w", plural, err)
	}
	return items, nil
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// UpdatePackage 写入现有包的可变属性。
func (r *Repository) UpdatePackage(ctx context.Context, p *domain.Package) error {
	query := `UPDATE mw_package SET name = $2, description = $3, kind = $4, version = $5, disabled_at = $6, updated_at = $7
			  WHERE id = $1`
	ct, err := dbtx.From(ctx, r.pool).Exec(ctx, query, p.ID, p.Name, p.Description, p.Kind, p.Version, p.DisabledAt, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update package: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// UpdateResource 写入现有资源的可变属性。
func (r *Repository) UpdateResource(ctx context.Context, res *domain.Resource) error {
	query := `UPDATE mw_resource SET name = $2, kind = $3, description = $4, label = $5, plural_label = $6, deprecated = $7, updated_at = $8
			  WHERE id = $1`
	ct, err := dbtx.From(ctx, r.pool).Exec(ctx, query, res.ID, res.Name, res.Kind, res.Description, res.Label, res.PluralLabel, res.Deprecated, res.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update resource: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteResource 删除资源，并通过级联删除其字段。
func (r *Repository) DeleteResource(ctx context.Context, resourceID string) error {
	query := `DELETE FROM mw_resource WHERE id = $1`
	if _, err := dbtx.From(ctx, r.pool).Exec(ctx, query, resourceID); err != nil {
		return fmt.Errorf("delete resource: %w", err)
	}
	return nil
}

// UpdateField 写入现有字段的可变属性。
func (r *Repository) UpdateField(ctx context.Context, f *domain.Field) error {
	query := `UPDATE mw_field SET name = $2, label = $3, field_type = $4, required = $5, unique_constraint = $6,
			      indexed = $7, default_value = $8, formula = $9, reference_resource_id = $10, sort_order = $11,
			      deprecated = $12, updated_at = $13
			  WHERE id = $1`
	ct, err := dbtx.From(ctx, r.pool).Exec(ctx, query,
		f.ID, f.Name, f.Label, f.FieldType, f.Required, f.Unique, f.Indexed,
		f.DefaultValue, f.Formula, nullString(f.ReferenceResourceID), f.SortOrder, f.Deprecated, f.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update field: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteField 按 ID 删除字段。
func (r *Repository) DeleteField(ctx context.Context, fieldID string) error {
	query := `DELETE FROM mw_field WHERE id = $1`
	if _, err := dbtx.From(ctx, r.pool).Exec(ctx, query, fieldID); err != nil {
		return fmt.Errorf("delete field: %w", err)
	}
	return nil
}

// ListRelationsByPackage 按名称顺序返回某个包的关系。
func (r *Repository) ListRelationsByPackage(ctx context.Context, packageID string) ([]domain.Relation, error) {
	query := `SELECT ` + relationColumns + ` FROM mw_relation WHERE package_id = $1 ORDER BY name`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, packageID)
	if err != nil {
		return nil, fmt.Errorf("list relations by package: %w", err)
	}
	defer rows.Close()
	var relations []domain.Relation
	for rows.Next() {
		rel := domain.Relation{}
		if err := rows.Scan(&rel.ID, &rel.PackageID, &rel.Name, &rel.SourceResourceID, &rel.TargetResourceID, &rel.Kind, &rel.OwnerField, &rel.CreatedAt, &rel.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan relation: %w", err)
		}
		relations = append(relations, rel)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate relations: %w", err)
	}
	return relations, nil
}

// DeleteRelation 按 ID 删除关系。
func (r *Repository) DeleteRelation(ctx context.Context, relationID string) error {
	query := `DELETE FROM mw_relation WHERE id = $1`
	if _, err := dbtx.From(ctx, r.pool).Exec(ctx, query, relationID); err != nil {
		return fmt.Errorf("delete relation: %w", err)
	}
	return nil
}

// CreateInstallRecord 向包安装日志追加一条记录。
func (r *Repository) CreateInstallRecord(ctx context.Context, rec *domain.InstallRecord) error {
	query := `INSERT INTO mw_package_install (id, package_id, operation, from_version, to_version, revision_id, outcome, message, created_at)
			  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query,
		rec.ID, rec.PackageID, rec.Operation, rec.FromVersion, rec.ToVersion,
		nullString(rec.RevisionID), rec.Outcome, rec.Message, rec.CreatedAt)
	if err != nil {
		return fmt.Errorf("create install record: %w", err)
	}
	return nil
}

// ListInstallRecords 按最新优先返回某个包的安装日志。
func (r *Repository) ListInstallRecords(ctx context.Context, packageID string) ([]domain.InstallRecord, error) {
	query := `SELECT ` + installColumns + ` FROM mw_package_install WHERE package_id = $1 ORDER BY created_at DESC`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, packageID)
	if err != nil {
		return nil, fmt.Errorf("list install records: %w", err)
	}
	defer rows.Close()
	var records []domain.InstallRecord
	for rows.Next() {
		rec := domain.InstallRecord{}
		var revisionID *string
		if err := rows.Scan(&rec.ID, &rec.PackageID, &rec.Operation, &rec.FromVersion, &rec.ToVersion, &revisionID, &rec.Outcome, &rec.Message, &rec.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan install record: %w", err)
		}
		if revisionID != nil {
			rec.RevisionID = *revisionID
		}
		records = append(records, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate install records: %w", err)
	}
	return records, nil
}

// RunInTx 在一个事务中运行 fn，该事务由传入的 context 携带，
// 因此使用该 context 发起的每次仓储调用都会加入该事务。
func (r *Repository) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTx(ctx, r.pool, fn)
}

var _ interface {
	CountResourceDocuments(ctx context.Context, table string) (int64, error)
	CountResourceActions(ctx context.Context, resourceID string) (int64, error)
	CountFieldValues(ctx context.Context, table, field string) (int64, error)
	ClearFieldValues(ctx context.Context, table, field string) (int64, error)
} = (*Repository)(nil)

// CountResourceDocuments 返回物理表中全部文档数（含软删除）。
// 资源被删除前必须没有任何文档，避免破坏引用完整性。
func (r *Repository) CountResourceDocuments(ctx context.Context, table string) (int64, error) {
	exists, err := r.tableExists(ctx, table)
	if err != nil || !exists {
		return 0, err
	}
	var count int64
	query := `SELECT count(*) FROM ` + pgx.Identifier{table}.Sanitize()
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx, query).Scan(&count); err != nil {
		return 0, fmt.Errorf("count documents: %w", err)
	}
	return count, nil
}

// CountResourceActions 返回资源下已注册的动作数；动作由独立 API 管理，
// 资源删除前必须显式清理，避免级联删除执行历史。
func (r *Repository) CountResourceActions(ctx context.Context, resourceID string) (int64, error) {
	var count int64
	err := dbtx.From(ctx, r.pool).QueryRow(ctx, `SELECT count(*) FROM mw_action WHERE resource_id = $1`, resourceID).Scan(&count)
	return count, err
}

// CountFieldValues 统计物理表 data 中包含指定字段键的文档数。
func (r *Repository) CountFieldValues(ctx context.Context, table, field string) (int64, error) {
	exists, err := r.tableExists(ctx, table)
	if err != nil || !exists {
		return 0, err
	}
	var count int64
	query := `SELECT count(*) FROM ` + pgx.Identifier{table}.Sanitize() + ` WHERE data ? $1`
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx, query, field).Scan(&count); err != nil {
		return 0, fmt.Errorf("count field values: %w", err)
	}
	return count, nil
}

// ClearFieldValues 从物理表 data 中移除指定字段键，返回受影响行数。
func (r *Repository) ClearFieldValues(ctx context.Context, table, field string) (int64, error) {
	exists, err := r.tableExists(ctx, table)
	if err != nil || !exists {
		return 0, err
	}
	query := `UPDATE ` + pgx.Identifier{table}.Sanitize() +
		` SET data = data - $1, updated_at = now() WHERE data ? $1`
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx, query, field)
	if err != nil {
		return 0, fmt.Errorf("clear field values: %w", err)
	}
	return tag.RowsAffected(), nil
}

// tableExists 判断物理表是否存在，避免对尚未物化的资源报错。
func (r *Repository) tableExists(ctx context.Context, table string) (bool, error) {
	var exists bool
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
		return false, fmt.Errorf("check table %q: %w", table, err)
	}
	return exists, nil
}

// ReplacePackageAssets 用给定资产整体替换某版本的资产集合。
func (r *Repository) ReplacePackageAssets(ctx context.Context, revisionID string, assets []domain.PackageAsset) error {
	db := dbtx.From(ctx, r.pool)
	if _, err := db.Exec(ctx, `DELETE FROM mw_package_asset WHERE revision_id = $1`, revisionID); err != nil {
		return fmt.Errorf("delete package assets: %w", err)
	}
	for _, asset := range assets {
		if _, err := db.Exec(ctx,
			`INSERT INTO mw_package_asset (revision_id, path, media_type, size, sha256, content) VALUES ($1::uuid,$2,$3,$4,$5,$6)`,
			revisionID, asset.Path, asset.MediaType, asset.Size, asset.SHA256, asset.Content); err != nil {
			return fmt.Errorf("insert package asset %s: %w", asset.Path, err)
		}
	}
	return nil
}

// GetPackageAsset 读取某版本下指定路径的资产。
func (r *Repository) GetPackageAsset(ctx context.Context, revisionID, path string) (*domain.PackageAsset, error) {
	asset := domain.PackageAsset{}
	err := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT path, media_type, size, sha256, content, created_at FROM mw_package_asset WHERE revision_id = $1::uuid AND path = $2`,
		revisionID, path).Scan(&asset.Path, &asset.MediaType, &asset.Size, &asset.SHA256, &asset.Content, &asset.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get package asset: %w", err)
	}
	return &asset, nil
}
