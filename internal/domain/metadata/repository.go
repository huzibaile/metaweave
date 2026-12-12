package metadata

import "context"

// Repository 为元数据对象提供持久化。
type Repository interface {
	CreatePackage(ctx context.Context, p *Package) error
	GetPackageByNamespace(ctx context.Context, namespace string) (*Package, error)
	ListPackages(ctx context.Context) ([]Package, error)
	// UpdatePackage 为按 ID 标识的现有包写入可变包属性
	// （name、description、version、disabled_at 字段）。
	UpdatePackage(ctx context.Context, p *Package) error

	CreateResource(ctx context.Context, r *Resource) error
	GetResourceByLogicalID(ctx context.Context, packageID, logicalID string) (*Resource, error)
	ListResourcesByPackage(ctx context.Context, packageID string) ([]Resource, error)
	UpdateResource(ctx context.Context, r *Resource) error
	DeleteResource(ctx context.Context, resourceID string) error

	CreateField(ctx context.Context, f *Field) error
	ListFieldsByResource(ctx context.Context, resourceID string) ([]Field, error)
	UpdateField(ctx context.Context, f *Field) error
	DeleteField(ctx context.Context, fieldID string) error

	CreateRelation(ctx context.Context, r *Relation) error
	ListRelationsByPackage(ctx context.Context, packageID string) ([]Relation, error)
	DeleteRelation(ctx context.Context, relationID string) error

	CreateRevision(ctx context.Context, rev *Revision) error
	GetRevision(ctx context.Context, revisionID string) (*Revision, error)

	CreatePublishRecord(ctx context.Context, pr *PublishRecord) error
	GetPublishedRevision(ctx context.Context, packageID string) (*PublishRecord, error)

	LoadPublishedPackage(ctx context.Context, packageID string) (*PublishedPackage, error)

	CreateInstallRecord(ctx context.Context, r *InstallRecord) error
	ListInstallRecords(ctx context.Context, packageID string) ([]InstallRecord, error)

	// ReplacePackageAssets 用给定资产整体替换某版本的资产集合；
	// 空切片表示该版本没有资产。
	ReplacePackageAssets(ctx context.Context, revisionID string, assets []PackageAsset) error
	// GetPackageAsset 读取某版本下指定路径的资产。
	GetPackageAsset(ctx context.Context, revisionID, path string) (*PackageAsset, error)
}
