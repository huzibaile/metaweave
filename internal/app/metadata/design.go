package metadata

import (
	"context"
	"encoding/json"
	"fmt"

	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
)

// PackageExists 报告命名空间下是否已有包（含已停用包）。
func (s *Service) PackageExists(ctx context.Context, namespace string) (bool, error) {
	pkg, err := s.repo.GetPackageByNamespace(ctx, namespace)
	if err != nil {
		return false, fmt.Errorf("load package by namespace: %w", err)
	}
	return pkg != nil, nil
}

// CurrentManifest 从当前发布快照重建安装清单，供设计态 AI 的
// 差异预览和提示词上下文使用。包不存在时返回 nil。
func (s *Service) CurrentManifest(ctx context.Context, namespace string) ([]byte, error) {
	pkg, err := s.repo.GetPackageByNamespace(ctx, namespace)
	if err != nil {
		return nil, fmt.Errorf("load package by namespace: %w", err)
	}
	if pkg == nil {
		return nil, nil
	}
	published, err := s.repo.LoadPublishedPackage(ctx, pkg.ID)
	if err != nil {
		return nil, fmt.Errorf("load published package: %w", err)
	}
	if published == nil {
		return nil, nil
	}

	resourceLogical := make(map[string]string, len(published.Resources))
	for _, r := range published.Resources {
		resourceLogical[r.ID] = r.LogicalID
	}
	fieldsByResource := make(map[string][]domain.Field, len(published.Resources))
	for _, f := range published.Fields {
		fieldsByResource[f.ResourceID] = append(fieldsByResource[f.ResourceID], f)
	}

	manifest := domain.Manifest{
		APIVersion:  "metaweave/v1alpha1",
		Kind:        "Package",
		Namespace:   published.Package.Namespace,
		Name:        published.Package.Name,
		PackageKind: published.Package.Kind,
		Version:     published.Package.Version,
		Description: published.Package.Description,
	}
	for _, r := range published.Resources {
		mr := domain.ManifestResource{
			LogicalID:   r.LogicalID,
			Name:        r.Name,
			Kind:        r.Kind,
			Label:       r.Label,
			PluralLabel: r.PluralLabel,
			Description: r.Description,
		}
		for _, f := range fieldsByResource[r.ID] {
			mr.Fields = append(mr.Fields, domain.ManifestField{
				LogicalID:    f.LogicalID,
				Name:         f.Name,
				Label:        f.Label,
				Type:         f.FieldType,
				Required:     f.Required,
				Unique:       f.Unique,
				Indexed:      f.Indexed,
				DefaultValue: f.DefaultValue,
				Formula:      f.Formula,
				Reference:    resourceLogical[f.ReferenceResourceID],
				SortOrder:    f.SortOrder,
				Deprecated:   f.Deprecated,
			})
		}
		manifest.Resources = append(manifest.Resources, mr)
	}
	for _, rel := range published.Relations {
		manifest.Relations = append(manifest.Relations, domain.ManifestRelation{
			Name:       rel.Name,
			Source:     resourceLogical[rel.SourceResourceID],
			Target:     resourceLogical[rel.TargetResourceID],
			Kind:       rel.Kind,
			OwnerField: rel.OwnerField,
		})
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("marshal current manifest: %w", err)
	}
	return raw, nil
}

// InstallManifest 安装设计态 AI 已批准的清单，完成真实发布。
func (s *Service) InstallManifest(ctx context.Context, raw []byte, actor string) (*domain.InstallRecord, error) {
	return s.InstallPackage(ctx, raw, actor)
}
