// Package metadatatest 提供用于单元测试的内存版假元数据仓储。
package metadatatest

import (
	"context"
	"fmt"
	"sort"

	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
)

// Repository 是假的元数据仓储。
type Repository struct {
	Packages            map[string]*domain.Package
	PackagesByID        map[string]*domain.Package
	Resources           map[string]*domain.Resource
	Fields              map[string]*domain.Field
	Relations           map[string]*domain.Relation
	Revisions           map[string]*domain.Revision
	PublishRecords      map[string]*domain.PublishRecord
	ResourceByLogicalID map[string]*domain.Resource
	InstallRecords      []*domain.InstallRecord
	PackageAssets       map[string]*domain.PackageAsset

	// 删除校验使用的物理数据计数。
	DocumentCounts map[string]int64
	ActionCounts   map[string]int64
	FieldValues    map[string]map[string]int64
}

// NewRepository 返回一个新的假仓储。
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
		DocumentCounts:      make(map[string]int64),
		ActionCounts:        make(map[string]int64),
		FieldValues:         make(map[string]map[string]int64),
		PackageAssets:       make(map[string]*domain.PackageAsset),
	}
}

func key(a, b string) string { return a + ":" + b }

// CreatePackage 存储 p。
func (r *Repository) CreatePackage(ctx context.Context, p *domain.Package) error {
	if _, exists := r.Packages[p.Namespace]; exists {
		return fmt.Errorf("package %q already exists", p.Namespace)
	}
	r.Packages[p.Namespace] = p
	r.PackagesByID[p.ID] = p
	return nil
}

// GetPackageByNamespace 返回该命名空间的包。
func (r *Repository) GetPackageByNamespace(ctx context.Context, namespace string) (*domain.Package, error) {
	if p, ok := r.Packages[namespace]; ok {
		return p, nil
	}
	return nil, nil
}

// ListPackages 返回所有已存储的包。
func (r *Repository) ListPackages(ctx context.Context) ([]domain.Package, error) {
	var list []domain.Package
	for _, p := range r.Packages {
		list = append(list, *p)
	}
	return list, nil
}

// CreateResource 存储 res。
func (r *Repository) CreateResource(ctx context.Context, res *domain.Resource) error {
	if _, exists := r.Resources[res.ID]; exists {
		return fmt.Errorf("resource %q already exists", res.ID)
	}
	r.Resources[res.ID] = res
	r.ResourceByLogicalID[key(res.PackageID, res.LogicalID)] = res
	return nil
}

// GetResourceByLogicalID 返回该逻辑 ID 的资源。
func (r *Repository) GetResourceByLogicalID(ctx context.Context, packageID, logicalID string) (*domain.Resource, error) {
	if res, ok := r.ResourceByLogicalID[key(packageID, logicalID)]; ok {
		return res, nil
	}
	return nil, nil
}

// ListResourcesByPackage 返回 pkgID 的资源。
func (r *Repository) ListResourcesByPackage(ctx context.Context, packageID string) ([]domain.Resource, error) {
	var list []domain.Resource
	for _, res := range r.Resources {
		if res.PackageID == packageID {
			list = append(list, *res)
		}
	}
	return list, nil
}

// CreateField 存储 f。
func (r *Repository) CreateField(ctx context.Context, f *domain.Field) error {
	if _, exists := r.Fields[f.ID]; exists {
		return fmt.Errorf("field %q already exists", f.ID)
	}
	r.Fields[f.ID] = f
	return nil
}

// ListFieldsByResource 返回 resID 的字段。
func (r *Repository) ListFieldsByResource(ctx context.Context, resourceID string) ([]domain.Field, error) {
	var list []domain.Field
	for _, f := range r.Fields {
		if f.ResourceID == resourceID {
			list = append(list, *f)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].SortOrder != list[j].SortOrder {
			return list[i].SortOrder < list[j].SortOrder
		}
		return list[i].LogicalID < list[j].LogicalID
	})
	return list, nil
}

// CreateRelation 存储 rel。
func (r *Repository) CreateRelation(ctx context.Context, rel *domain.Relation) error {
	r.Relations[rel.ID] = rel
	return nil
}

// CreateRevision 存储 rev。
func (r *Repository) CreateRevision(ctx context.Context, rev *domain.Revision) error {
	r.Revisions[rev.ID] = rev
	return nil
}

// GetRevision 返回该 ID 的版本。
func (r *Repository) GetRevision(ctx context.Context, revisionID string) (*domain.Revision, error) {
	if rev, ok := r.Revisions[revisionID]; ok {
		return rev, nil
	}
	return nil, nil
}

// CreatePublishRecord 存储 pr。
func (r *Repository) CreatePublishRecord(ctx context.Context, pr *domain.PublishRecord) error {
	r.PublishRecords[pr.PackageID] = pr
	return nil
}

// GetPublishedRevision 返回 pkgID 的发布记录。
func (r *Repository) GetPublishedRevision(ctx context.Context, packageID string) (*domain.PublishRecord, error) {
	if pr, ok := r.PublishRecords[packageID]; ok {
		return pr, nil
	}
	return nil, nil
}

// UpdatePackage 更新同一 ID 的已存储包。
func (r *Repository) UpdatePackage(ctx context.Context, p *domain.Package) error {
	if _, ok := r.PackagesByID[p.ID]; !ok {
		return domain.ErrNotFound
	}
	r.PackagesByID[p.ID] = p
	r.Packages[p.Namespace] = p
	return nil
}

// UpdateResource 更新同一 ID 的已存储资源。
func (r *Repository) UpdateResource(ctx context.Context, res *domain.Resource) error {
	if _, ok := r.Resources[res.ID]; !ok {
		return domain.ErrNotFound
	}
	r.Resources[res.ID] = res
	r.ResourceByLogicalID[key(res.PackageID, res.LogicalID)] = res
	return nil
}

// DeleteResource 删除该资源及其字段。
func (r *Repository) DeleteResource(ctx context.Context, resourceID string) error {
	res, ok := r.Resources[resourceID]
	if !ok {
		return nil
	}
	delete(r.Resources, resourceID)
	delete(r.ResourceByLogicalID, key(res.PackageID, res.LogicalID))
	for id, f := range r.Fields {
		if f.ResourceID == resourceID {
			delete(r.Fields, id)
		}
	}
	return nil
}

// UpdateField 更新同一 ID 的已存储字段。
func (r *Repository) UpdateField(ctx context.Context, f *domain.Field) error {
	if _, ok := r.Fields[f.ID]; !ok {
		return domain.ErrNotFound
	}
	r.Fields[f.ID] = f
	return nil
}

// DeleteField 删除该 ID 的字段。
func (r *Repository) DeleteField(ctx context.Context, fieldID string) error {
	delete(r.Fields, fieldID)
	return nil
}

// ListRelationsByPackage 返回 pkgID 的关系。
func (r *Repository) ListRelationsByPackage(ctx context.Context, packageID string) ([]domain.Relation, error) {
	var list []domain.Relation
	for _, rel := range r.Relations {
		if rel.PackageID == packageID {
			list = append(list, *rel)
		}
	}
	return list, nil
}

// DeleteRelation 删除该 ID 的关系。
func (r *Repository) DeleteRelation(ctx context.Context, relationID string) error {
	delete(r.Relations, relationID)
	return nil
}

// CreateInstallRecord 将 rec 追加到内存安装日志。
func (r *Repository) CreateInstallRecord(ctx context.Context, rec *domain.InstallRecord) error {
	r.InstallRecords = append(r.InstallRecords, rec)
	return nil
}

// ListInstallRecords 按最新优先返回 pkgID 的安装日志。
func (r *Repository) ListInstallRecords(ctx context.Context, packageID string) ([]domain.InstallRecord, error) {
	var list []domain.InstallRecord
	for i := len(r.InstallRecords) - 1; i >= 0; i-- {
		if r.InstallRecords[i].PackageID == packageID {
			list = append(list, *r.InstallRecords[i])
		}
	}
	return list, nil
}

// LoadPublishedPackage 组装内存中的已发布包。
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

// CountResourceDocuments 返回假物理表的文档计数。
func (r *Repository) CountResourceDocuments(ctx context.Context, table string) (int64, error) {
	return r.DocumentCounts[table], nil
}

// CountResourceActions 返回假动作计数。
func (r *Repository) CountResourceActions(ctx context.Context, resourceID string) (int64, error) {
	return r.ActionCounts[resourceID], nil
}

// CountFieldValues 返回假物理表中字段值计数。
func (r *Repository) CountFieldValues(ctx context.Context, table, field string) (int64, error) {
	return r.FieldValues[table][field], nil
}

// ClearFieldValues 清零假字段值并返回清理数。
func (r *Repository) ClearFieldValues(ctx context.Context, table, field string) (int64, error) {
	count := r.FieldValues[table][field]
	if count > 0 {
		r.FieldValues[table][field] = 0
	}
	return count, nil
}

// ReplacePackageAssets 用给定资产整体替换某版本的资产集合。
func (r *Repository) ReplacePackageAssets(ctx context.Context, revisionID string, assets []domain.PackageAsset) error {
	for key := range r.PackageAssets {
		if len(key) > len(revisionID) && key[:len(revisionID)+1] == revisionID+"\x00" {
			delete(r.PackageAssets, key)
		}
	}
	for i := range assets {
		asset := assets[i]
		r.PackageAssets[revisionID+"\x00"+asset.Path] = &asset
	}
	return nil
}

// GetPackageAsset 读取某版本下指定路径的资产。
func (r *Repository) GetPackageAsset(ctx context.Context, revisionID, path string) (*domain.PackageAsset, error) {
	if asset, ok := r.PackageAssets[revisionID+"\x00"+path]; ok {
		return asset, nil
	}
	return nil, domain.ErrNotFound
}
