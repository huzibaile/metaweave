// Package metadatatest provides an in-memory fake metadata repository for unit tests.
package metadatatest

import (
	"context"
	"fmt"

	domain "metaweave/internal/domain/metadata"
)

// Repository is a fake metadata repository.
type Repository struct {
	Packages            map[string]*domain.Package
	PackagesByID        map[string]*domain.Package
	Resources           map[string]*domain.Resource
	Fields              map[string]*domain.Field
	Relations           map[string]*domain.Relation
	Revisions           map[string]*domain.Revision
	PublishRecords      map[string]*domain.PublishRecord
	ResourceByLogicalID map[string]*domain.Resource
}

// NewRepository returns a new fake repository.
func NewRepository() *Repository {
	return &Repository{
		Packages:            make(map[string]*domain.Package),
		PackagesByID:        make(map[string]*domain.Package),
		Resources:           make(map[string]*domain.Resource),
		Fields:              make(map[string]*domain.Field),
		Relations:           make(map[string]*domain.Relation),
		Revisions:           make(map[string]*domain.Revision),
		PublishRecords:      make(map[string]*domain.PublishRecord),
		ResourceByLogicalID: make(map[string]*domain.Resource),
	}
}

func key(a, b string) string { return a + ":" + b }

// CreatePackage stores p.
func (r *Repository) CreatePackage(ctx context.Context, p *domain.Package) error {
	if _, exists := r.Packages[p.Namespace]; exists {
		return fmt.Errorf("package %q already exists", p.Namespace)
	}
	r.Packages[p.Namespace] = p
	r.PackagesByID[p.ID] = p
	return nil
}

// GetPackageByNamespace returns the package with the namespace.
func (r *Repository) GetPackageByNamespace(ctx context.Context, namespace string) (*domain.Package, error) {
	if p, ok := r.Packages[namespace]; ok {
		return p, nil
	}
	return nil, nil
}

// ListPackages returns all stored packages.
func (r *Repository) ListPackages(ctx context.Context) ([]domain.Package, error) {
	var list []domain.Package
	for _, p := range r.Packages {
		list = append(list, *p)
	}
	return list, nil
}

// CreateResource stores res.
func (r *Repository) CreateResource(ctx context.Context, res *domain.Resource) error {
	if _, exists := r.Resources[res.ID]; exists {
		return fmt.Errorf("resource %q already exists", res.ID)
	}
	r.Resources[res.ID] = res
	r.ResourceByLogicalID[key(res.PackageID, res.LogicalID)] = res
	return nil
}

// GetResourceByLogicalID returns the resource with the logical ID.
func (r *Repository) GetResourceByLogicalID(ctx context.Context, packageID, logicalID string) (*domain.Resource, error) {
	if res, ok := r.ResourceByLogicalID[key(packageID, logicalID)]; ok {
		return res, nil
	}
	return nil, nil
}

// ListResourcesByPackage returns the resources of pkgID.
func (r *Repository) ListResourcesByPackage(ctx context.Context, packageID string) ([]domain.Resource, error) {
	var list []domain.Resource
	for _, res := range r.Resources {
		if res.PackageID == packageID {
			list = append(list, *res)
		}
	}
	return list, nil
}

// CreateField stores f.
func (r *Repository) CreateField(ctx context.Context, f *domain.Field) error {
	if _, exists := r.Fields[f.ID]; exists {
		return fmt.Errorf("field %q already exists", f.ID)
	}
	r.Fields[f.ID] = f
	return nil
}

// ListFieldsByResource returns the fields of resID.
func (r *Repository) ListFieldsByResource(ctx context.Context, resourceID string) ([]domain.Field, error) {
	var list []domain.Field
	for _, f := range r.Fields {
		if f.ResourceID == resourceID {
			list = append(list, *f)
		}
	}
	return list, nil
}

// CreateRelation stores rel.
func (r *Repository) CreateRelation(ctx context.Context, rel *domain.Relation) error {
	r.Relations[rel.ID] = rel
	return nil
}

// CreateRevision stores rev.
func (r *Repository) CreateRevision(ctx context.Context, rev *domain.Revision) error {
	r.Revisions[rev.ID] = rev
	return nil
}

// GetRevision returns the revision with the ID.
func (r *Repository) GetRevision(ctx context.Context, revisionID string) (*domain.Revision, error) {
	if rev, ok := r.Revisions[revisionID]; ok {
		return rev, nil
	}
	return nil, nil
}

// CreatePublishRecord stores pr.
func (r *Repository) CreatePublishRecord(ctx context.Context, pr *domain.PublishRecord) error {
	r.PublishRecords[pr.PackageID] = pr
	return nil
}

// GetPublishedRevision returns the publish record of pkgID.
func (r *Repository) GetPublishedRevision(ctx context.Context, packageID string) (*domain.PublishRecord, error) {
	if pr, ok := r.PublishRecords[packageID]; ok {
		return pr, nil
	}
	return nil, nil
}

// LoadPublishedPackage assembles the in-memory published package.
func (r *Repository) LoadPublishedPackage(ctx context.Context, packageID string) (*domain.PublishedPackage, error) {
	pkg, ok := r.PackagesByID[packageID]
	if !ok {
		return nil, nil
	}
	resources, _ := r.ListResourcesByPackage(ctx, packageID)
	fields := []domain.Field{}
	for _, res := range resources {
		resFields, _ := r.ListFieldsByResource(ctx, res.ID)
		fields = append(fields, resFields...)
	}
	return &domain.PublishedPackage{
		Package:   *pkg,
		Resources: resources,
		Fields:    fields,
	}, nil
}
