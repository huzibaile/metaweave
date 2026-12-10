// Package metadata provides the PostgreSQL implementation of the metadata repository.
package metadata

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "metaweave/internal/domain/metadata"
	"metaweave/internal/platform/dbtx"
	"metaweave/internal/platform/pgerr"
)

const (
	packageColumns  = "id, namespace, name, kind, description, version, disabled_at, created_at, updated_at"
	resourceColumns = "id, package_id, logical_id, name, kind, description, label, plural_label, created_at, updated_at"
	fieldColumns    = "id, resource_id, logical_id, name, label, field_type, required, unique_constraint, indexed, default_value, formula, reference_resource_id, sort_order, created_at, updated_at"
	relationColumns = "id, package_id, name, source_resource_id, target_resource_id, kind, owner_field, created_at, updated_at"
	installColumns  = "id, package_id, operation, from_version, to_version, revision_id, outcome, message, created_at"
)

// Repository is a PostgreSQL-backed metadata repository.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository creates a metadata repository backed by a pgx pool.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

var _ domain.Repository = (*Repository)(nil)

// CreatePackage inserts a package; a duplicate namespace returns domain.ErrAlreadyExists.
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

// GetPackageByNamespace loads a package by namespace, returning domain.ErrNotFound when absent.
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

// ListPackages returns every package ordered by namespace.
func (r *Repository) ListPackages(ctx context.Context) ([]domain.Package, error) {
	query := `SELECT ` + packageColumns + ` FROM mw_package ORDER BY namespace`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list packages: %w", err)
	}
	defer rows.Close()
	return scanPackages(rows)
}

// CreateResource inserts a resource; a duplicate logical ID in the package returns domain.ErrAlreadyExists.
func (r *Repository) CreateResource(ctx context.Context, res *domain.Resource) error {
	query := `INSERT INTO mw_resource (id, package_id, logical_id, name, kind, description, label, plural_label, created_at, updated_at)
			  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, res.ID, res.PackageID, res.LogicalID, res.Name, res.Kind, res.Description, res.Label, res.PluralLabel, res.CreatedAt, res.UpdatedAt)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "mw_resource_package_id_logical_id_key") {
			return domain.ErrAlreadyExists
		}
		return fmt.Errorf("create resource: %w", err)
	}
	return nil
}

// GetResourceByLogicalID loads a resource by package and logical ID.
func (r *Repository) GetResourceByLogicalID(ctx context.Context, packageID, logicalID string) (*domain.Resource, error) {
	query := `SELECT ` + resourceColumns + `
			  FROM mw_resource WHERE package_id = $1 AND logical_id = $2`
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, packageID, logicalID)
	res := &domain.Resource{}
	err := row.Scan(&res.ID, &res.PackageID, &res.LogicalID, &res.Name, &res.Kind, &res.Description, &res.Label, &res.PluralLabel, &res.CreatedAt, &res.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get resource by logical id: %w", err)
	}
	return res, nil
}

// ListResourcesByPackage returns a package's resources ordered by name.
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

// CreateField inserts a field; a duplicate logical ID in the resource returns domain.ErrAlreadyExists.
func (r *Repository) CreateField(ctx context.Context, f *domain.Field) error {
	query := `INSERT INTO mw_field (id, resource_id, logical_id, name, label, field_type, required, unique_constraint, indexed, default_value, formula, reference_resource_id, sort_order, created_at, updated_at)
			  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query,
		f.ID, f.ResourceID, f.LogicalID, f.Name, f.Label, f.FieldType,
		f.Required, f.Unique, f.Indexed, f.DefaultValue, f.Formula,
		nullString(f.ReferenceResourceID), f.SortOrder, f.CreatedAt, f.UpdatedAt)
	if err != nil {
		if pgerr.IsUniqueViolation(err, "mw_field_resource_id_logical_id_key") {
			return domain.ErrAlreadyExists
		}
		return fmt.Errorf("create field: %w", err)
	}
	return nil
}

// ListFieldsByResource returns a resource's fields in display order.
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

// CreateRelation inserts a relation between two resources.
func (r *Repository) CreateRelation(ctx context.Context, rel *domain.Relation) error {
	query := `INSERT INTO mw_relation (id, package_id, name, source_resource_id, target_resource_id, kind, owner_field, created_at, updated_at)
			  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, rel.ID, rel.PackageID, rel.Name, rel.SourceResourceID, rel.TargetResourceID, rel.Kind, rel.OwnerField, rel.CreatedAt, rel.UpdatedAt)
	if err != nil {
		return fmt.Errorf("create relation: %w", err)
	}
	return nil
}

// CreateRevision inserts an immutable revision; a duplicate package version returns domain.ErrAlreadyExists.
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

// GetRevision loads a revision by ID.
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

// CreatePublishRecord stores the published revision pointer for a package.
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

// GetPublishedRevision returns the package's current publish record.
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

// LoadPublishedPackage assembles the package, resources, fields and relations from its published revision.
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
	var packages []domain.Package
	for rows.Next() {
		p := domain.Package{}
		if err := rows.Scan(&p.ID, &p.Namespace, &p.Name, &p.Kind, &p.Description, &p.Version, &p.DisabledAt, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan package: %w", err)
		}
		packages = append(packages, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate packages: %w", err)
	}
	return packages, nil
}

func scanResources(rows pgx.Rows) ([]domain.Resource, error) {
	var resources []domain.Resource
	for rows.Next() {
		res := domain.Resource{}
		if err := rows.Scan(&res.ID, &res.PackageID, &res.LogicalID, &res.Name, &res.Kind, &res.Description, &res.Label, &res.PluralLabel, &res.CreatedAt, &res.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan resource: %w", err)
		}
		resources = append(resources, res)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate resources: %w", err)
	}
	return resources, nil
}

func scanFields(rows pgx.Rows) ([]domain.Field, error) {
	var fields []domain.Field
	for rows.Next() {
		f := domain.Field{}
		var refID *string
		if err := rows.Scan(&f.ID, &f.ResourceID, &f.LogicalID, &f.Name, &f.Label, &f.FieldType, &f.Required, &f.Unique, &f.Indexed, &f.DefaultValue, &f.Formula, &refID, &f.SortOrder, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan field: %w", err)
		}
		if refID != nil {
			f.ReferenceResourceID = *refID
		}
		fields = append(fields, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate fields: %w", err)
	}
	return fields, nil
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// UpdatePackage writes the mutable attributes of an existing package.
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

// UpdateResource writes the mutable attributes of an existing resource.
func (r *Repository) UpdateResource(ctx context.Context, res *domain.Resource) error {
	query := `UPDATE mw_resource SET name = $2, kind = $3, description = $4, label = $5, plural_label = $6, updated_at = $7
			  WHERE id = $1`
	ct, err := dbtx.From(ctx, r.pool).Exec(ctx, query, res.ID, res.Name, res.Kind, res.Description, res.Label, res.PluralLabel, res.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update resource: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteResource removes a resource and, via cascade, its fields.
func (r *Repository) DeleteResource(ctx context.Context, resourceID string) error {
	query := `DELETE FROM mw_resource WHERE id = $1`
	if _, err := dbtx.From(ctx, r.pool).Exec(ctx, query, resourceID); err != nil {
		return fmt.Errorf("delete resource: %w", err)
	}
	return nil
}

// UpdateField writes the mutable attributes of an existing field.
func (r *Repository) UpdateField(ctx context.Context, f *domain.Field) error {
	query := `UPDATE mw_field SET name = $2, label = $3, field_type = $4, required = $5, unique_constraint = $6,
			      indexed = $7, default_value = $8, formula = $9, reference_resource_id = $10, sort_order = $11, updated_at = $12
			  WHERE id = $1`
	ct, err := dbtx.From(ctx, r.pool).Exec(ctx, query,
		f.ID, f.Name, f.Label, f.FieldType, f.Required, f.Unique, f.Indexed,
		f.DefaultValue, f.Formula, nullString(f.ReferenceResourceID), f.SortOrder, f.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update field: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteField removes a field by ID.
func (r *Repository) DeleteField(ctx context.Context, fieldID string) error {
	query := `DELETE FROM mw_field WHERE id = $1`
	if _, err := dbtx.From(ctx, r.pool).Exec(ctx, query, fieldID); err != nil {
		return fmt.Errorf("delete field: %w", err)
	}
	return nil
}

// ListRelationsByPackage returns a package's relations ordered by name.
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

// DeleteRelation removes a relation by ID.
func (r *Repository) DeleteRelation(ctx context.Context, relationID string) error {
	query := `DELETE FROM mw_relation WHERE id = $1`
	if _, err := dbtx.From(ctx, r.pool).Exec(ctx, query, relationID); err != nil {
		return fmt.Errorf("delete relation: %w", err)
	}
	return nil
}

// CreateInstallRecord appends one entry to the package install journal.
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

// ListInstallRecords returns a package's install journal newest first.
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

// RunInTx runs fn inside a transaction whose context carries the transaction,
// so every repository call made with that context joins it.
func (r *Repository) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTx(ctx, r.pool, fn)
}
