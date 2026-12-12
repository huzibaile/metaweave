package metadata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/id"
	"github.com/huzibaile/metaweave/internal/platform/semver"
)

// 安装生命周期错误。
var (
	// ErrPackageDisabled 表示对已停用包执行了操作。
	ErrPackageDisabled = errors.New("package is disabled")
	// ErrInstallConflict 表示违反包标识、版本或仅扩展
	// 规则的安装或升级。
	ErrInstallConflict = errors.New("package install conflict")
	// ErrDependencyNotSatisfied 表示包依赖缺失、已停用或
	// 超出允许范围。
	ErrDependencyNotSatisfied = errors.New("package dependency not satisfied")
)

// InstallPackage 根据清单文档安装或升级一个包
// （ADR-024）。校验清单、解析依赖，对于已安装的包，
// 还会针对当前已发布的版本强制执行仅扩展升级
// 规则。使用完全相同的清单重装同一版本
// 是幂等的空操作；同一版本但内容不同
// 则属于冲突。暂存行、新版本、发布指针、
// 物理 schema 和安装日志条目在同一个
// 事务中提交；日志会为每次被拒绝的尝试记录一条失败条目。
func (s *Service) InstallPackage(ctx context.Context, raw []byte, actor string) (*domain.InstallRecord, error) {
	var m domain.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%w: manifest is not valid JSON: %v", ErrInvalidInput, err)
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	digest, err := manifestDigest(&m)
	if err != nil {
		return nil, fmt.Errorf("digest manifest: %w", err)
	}

	// 预先确保包行存在，以便每次被拒绝的尝试都能
	// 针对它写入日志。
	pkg, existed, err := s.ensurePackageRow(ctx, &m)
	if err != nil {
		return nil, err
	}

	op := domain.InstallOpInstall
	fromVersion := ""
	if existed && pkg.Version != "" {
		op = domain.InstallOpUpgrade
		fromVersion = pkg.Version
	}
	fail := func(err error) (*domain.InstallRecord, error) {
		s.recordInstallFailure(ctx, pkg, op, fromVersion, m.Version, err)
		return nil, err
	}

	if err := s.checkDependencies(ctx, m.Dependencies); err != nil {
		return fail(err)
	}

	if existed && fromVersion != "" {
		// 标识与仅扩展规则只约束此前已发布过的包；
		// 首次安装失败留下的草稿行可以
		// 用修正后的清单重试。
		if pkg.Kind != m.PackageKind {
			return fail(fmt.Errorf("%w: package %q kind %q cannot change to %q",
				ErrInstallConflict, m.Namespace, pkg.Kind, m.PackageKind))
		}
		c, err := compareVersions(m.Version, fromVersion)
		if err != nil {
			return fail(fmt.Errorf("%w: %v", ErrInvalidInput, err))
		}
		if c < 0 {
			return fail(fmt.Errorf("%w: package %q cannot downgrade from %s to %s",
				ErrInstallConflict, m.Namespace, fromVersion, m.Version))
		}
		if c == 0 {
			return s.resolveSameVersion(ctx, pkg, &m, digest, op, actor)
		}
		if err := s.checkExpandOnly(ctx, pkg.ID, &m); err != nil {
			return fail(err)
		}
	}

	rec, err := s.applyManifest(ctx, &m, pkg, digest, op, fromVersion, actor)
	if err != nil {
		return fail(err)
	}
	return rec, nil
}

// ensurePackageRow 返回清单命名空间对应的包行，
// 首次安装时创建一个未发布的草稿行。布尔值表示
// 该行是否已存在。
func (s *Service) ensurePackageRow(ctx context.Context, m *domain.Manifest) (*domain.Package, bool, error) {
	pkg, err := s.repo.GetPackageByNamespace(ctx, m.Namespace)
	if err != nil {
		return nil, false, err
	}
	if pkg != nil {
		return pkg, true, nil
	}
	now := s.now()
	pkg = &domain.Package{
		ID:          id.New(),
		Namespace:   m.Namespace,
		Name:        m.Name,
		Kind:        m.PackageKind,
		Description: m.Description,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.CreatePackage(ctx, pkg); err != nil {
		if errors.Is(err, domain.ErrAlreadyExists) {
			// 在创建竞争中落败；重新读取。
			pkg, err = s.repo.GetPackageByNamespace(ctx, m.Namespace)
			if err == nil && pkg != nil {
				return pkg, true, nil
			}
		}
		return nil, false, err
	}
	return pkg, false, nil
}

// resolveSameVersion 处理清单版本与已安装版本相同的
// 情况：内容相同是幂等的空操作成功，内容不同
// 则是冲突。
func (s *Service) resolveSameVersion(ctx context.Context, pkg *domain.Package, m *domain.Manifest, digest string, op domain.InstallOperation, actor string) (*domain.InstallRecord, error) {
	pub, err := s.repo.GetPublishedRevision(ctx, pkg.ID)
	if err != nil {
		return nil, err
	}
	if pub != nil {
		rev, err := s.repo.GetRevision(ctx, pub.RevisionID)
		if err != nil {
			return nil, err
		}
		if rev != nil && rev.ManifestDigest != "" && rev.ManifestDigest == digest {
			rec := domain.InstallRecord{
				ID:          id.New(),
				PackageID:   pkg.ID,
				Operation:   op,
				FromVersion: pkg.Version,
				ToVersion:   m.Version,
				RevisionID:  pub.RevisionID,
				Outcome:     domain.InstallOutcomeSuccess,
				Message:     "manifest unchanged; no-op",
				CreatedAt:   s.now(),
			}
			if err := s.repo.CreateInstallRecord(ctx, &rec); err != nil {
				return nil, err
			}
			return &rec, nil
		}
	}
	conflict := fmt.Errorf("%w: package %q is already at version %s with different content",
		ErrInstallConflict, m.Namespace, pkg.Version)
	s.recordInstallFailure(ctx, pkg, op, pkg.Version, m.Version, conflict)
	return nil, conflict
}

// DeactivatePackage 停用包但不删除数据；在重新激活之前，
// 对其资源的运行时访问会安全失败（fail closed）。
func (s *Service) DeactivatePackage(ctx context.Context, namespace, actor string) (*domain.InstallRecord, error) {
	pkg, err := s.mustGetPackage(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if pkg.DisabledAt != nil {
		return nil, fmt.Errorf("%w: package %q is already disabled", ErrInstallConflict, namespace)
	}
	return s.setPackageDisabled(ctx, pkg, true, actor)
}

// ReactivatePackage 重新启用此前被停用的包。
func (s *Service) ReactivatePackage(ctx context.Context, namespace, actor string) (*domain.InstallRecord, error) {
	pkg, err := s.mustGetPackage(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if pkg.DisabledAt == nil {
		return nil, fmt.Errorf("%w: package %q is not disabled", ErrInstallConflict, namespace)
	}
	return s.setPackageDisabled(ctx, pkg, false, actor)
}

// RollbackPackage 重新发布包的较早版本。已前滚的
// 版本仍保留在历史中；再次回滚或安装
// 更新的清单可将其恢复。
func (s *Service) RollbackPackage(ctx context.Context, namespace, revisionID, actor string) (*domain.InstallRecord, error) {
	pkg, err := s.mustGetPackage(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(revisionID) == "" {
		return nil, fmt.Errorf("%w: revisionId is required", ErrInvalidInput)
	}
	rev, err := s.repo.GetRevision(ctx, revisionID)
	if err != nil {
		return nil, err
	}
	if rev == nil || rev.PackageID != pkg.ID {
		return nil, fmt.Errorf("%w: revision %q does not belong to package %q", ErrNotFound, revisionID, namespace)
	}
	if pub, err := s.repo.GetPublishedRevision(ctx, pkg.ID); err != nil {
		return nil, err
	} else if pub != nil && pub.RevisionID == revisionID {
		return nil, fmt.Errorf("%w: revision %q is already published", ErrInstallConflict, revisionID)
	}

	rec := domain.InstallRecord{
		ID:          id.New(),
		PackageID:   pkg.ID,
		Operation:   domain.InstallOpRollback,
		FromVersion: pkg.Version,
		ToVersion:   rev.Version,
		RevisionID:  rev.ID,
		Outcome:     domain.InstallOutcomeSuccess,
		CreatedAt:   s.now(),
	}
	err = dbtx.RunInTxOn(ctx, s.repo, func(ctx context.Context) error {
		pr := domain.PublishRecord{
			ID:          id.New(),
			PackageID:   pkg.ID,
			RevisionID:  rev.ID,
			Version:     rev.Version,
			PublishedAt: s.now(),
			PublishedBy: actor,
		}
		if err := s.repo.CreatePublishRecord(ctx, &pr); err != nil {
			return err
		}
		pkg.Version = rev.Version
		pkg.UpdatedAt = s.now()
		if err := s.repo.UpdatePackage(ctx, pkg); err != nil {
			return err
		}
		if err := s.syncSnapshotSeeds(ctx, rev, actor); err != nil {
			return err
		}
		if err := s.repo.CreateInstallRecord(ctx, &rec); err != nil {
			return err
		}
		return s.writeAudit(ctx, actor, "package.rollback", audit.ResourceKindPackage, pkg.ID, audit.EffectAllow, nil, map[string]any{
			"fromVersion": rec.FromVersion,
			"toVersion":   rec.ToVersion,
			"revisionId":  rev.ID,
		}, "")
	})
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ListInstallRecords 按最新优先返回包的安装日志。
func (s *Service) ListInstallRecords(ctx context.Context, namespace string) ([]domain.InstallRecord, error) {
	pkg, err := s.mustGetPackage(ctx, namespace)
	if err != nil {
		return nil, err
	}
	return s.repo.ListInstallRecords(ctx, pkg.ID)
}

// mustGetPackage 按命名空间加载包，否则返回 ErrNotFound。
func (s *Service) mustGetPackage(ctx context.Context, namespace string) (*domain.Package, error) {
	pkg, err := s.repo.GetPackageByNamespace(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, ErrNotFound
	}
	return pkg, nil
}

// checkDependencies 校验每个依赖均已安装、处于活动状态且位于
// 声明的版本范围内。
func (s *Service) checkDependencies(ctx context.Context, deps []domain.ManifestDependency) error {
	for _, d := range deps {
		rng, err := semver.ParseRange(d.Range) // 已校验；不会失败
		if err != nil {
			return fmt.Errorf("%w: dependency %q: %v", ErrInvalidInput, d.Namespace, err)
		}
		dep, err := s.repo.GetPackageByNamespace(ctx, d.Namespace)
		if err != nil {
			return err
		}
		if dep == nil {
			return fmt.Errorf("%w: dependency %q is not installed", ErrDependencyNotSatisfied, d.Namespace)
		}
		if dep.DisabledAt != nil {
			return fmt.Errorf("%w: dependency %q is disabled", ErrDependencyNotSatisfied, d.Namespace)
		}
		pub, err := s.repo.GetPublishedRevision(ctx, dep.ID)
		if err != nil {
			return err
		}
		if pub == nil {
			return fmt.Errorf("%w: dependency %q has no published revision", ErrDependencyNotSatisfied, d.Namespace)
		}
		v, err := semver.Parse(pub.Version)
		if err != nil {
			return fmt.Errorf("%w: dependency %q has unparseable version %q", ErrDependencyNotSatisfied, d.Namespace, pub.Version)
		}
		if !rng.Match(v) {
			return fmt.Errorf("%w: dependency %q version %s does not satisfy %q",
				ErrDependencyNotSatisfied, d.Namespace, pub.Version, d.Range)
		}
	}
	return nil
}

// checkExpandOnly 针对当前已发布的版本强制执行升级规则：
// 不得删除资源或字段，不得更改字段类型，也不得
// 收紧必填设置。其他任何变更都不得破坏现有数据。
func (s *Service) checkExpandOnly(ctx context.Context, packageID string, m *domain.Manifest) error {
	pub, err := s.repo.GetPublishedRevision(ctx, packageID)
	if err != nil {
		return err
	}
	if pub == nil {
		return nil // 已注册但从未发布：无需保护
	}
	rev, err := s.repo.GetRevision(ctx, pub.RevisionID)
	if err != nil {
		return err
	}
	if rev == nil {
		return nil
	}

	resourceNames := map[string]string{} // 资源行 id -> logicalId
	for _, r := range mapSlice(rev.Snapshot["resources"]) {
		idStr, _ := r["id"].(string)
		logical, _ := r["logicalId"].(string)
		resourceNames[idStr] = logical
	}
	manifestResources := make(map[string]domain.ManifestResource, len(m.Resources))
	for _, r := range m.Resources {
		manifestResources[r.LogicalID] = r
	}
	for _, logical := range resourceNames {
		if _, ok := manifestResources[logical]; !ok {
			return fmt.Errorf("%w: upgrade cannot remove resource %q", ErrInstallConflict, logical)
		}
	}
	for _, f := range mapSlice(rev.Snapshot["fields"]) {
		resLogical := resourceNames[stringField(f, "resourceId")]
		fieldLogical := stringField(f, "logicalId")
		res, ok := manifestResources[resLogical]
		if !ok {
			continue // 资源删除已报告
		}
		var mf *domain.ManifestField
		for i := range res.Fields {
			if res.Fields[i].LogicalID == fieldLogical {
				mf = &res.Fields[i]
				break
			}
		}
		if mf == nil {
			return fmt.Errorf("%w: upgrade cannot remove field %q of resource %q", ErrInstallConflict, fieldLogical, resLogical)
		}
		if typ := stringField(f, "fieldType"); typ != string(mf.Type) {
			return fmt.Errorf("%w: upgrade cannot change type of field %q from %q to %q",
				ErrInstallConflict, fieldLogical, typ, mf.Type)
		}
		if required, _ := f["required"].(bool); !required && mf.Required {
			return fmt.Errorf("%w: upgrade cannot make field %q of resource %q required",
				ErrInstallConflict, fieldLogical, resLogical)
		}
	}
	return nil
}

// applyManifest 更新插入包定义、发布新版本并
// 记录日志，全部在同一个事务中完成。
func (s *Service) applyManifest(ctx context.Context, m *domain.Manifest, existing *domain.Package, digest string, op domain.InstallOperation, fromVersion, actor string) (*domain.InstallRecord, error) {
	now := s.now()
	pkg := *existing
	pkg.Name = m.Name
	pkg.Kind = m.PackageKind
	pkg.Description = m.Description
	pkg.Version = m.Version
	pkg.UpdatedAt = now

	rec := domain.InstallRecord{
		ID:          id.New(),
		PackageID:   pkg.ID,
		Operation:   op,
		FromVersion: fromVersion,
		ToVersion:   m.Version,
		Outcome:     domain.InstallOutcomeSuccess,
		CreatedAt:   now,
	}

	err := dbtx.RunInTxOn(ctx, s.repo, func(ctx context.Context) error {
		if err := s.repo.UpdatePackage(ctx, &pkg); err != nil {
			return err
		}

		resourceIDs, err := s.syncResources(ctx, pkg.ID, m.Resources, now)
		if err != nil {
			return err
		}
		if err := s.syncFields(ctx, pkg, m.Resources, resourceIDs, now); err != nil {
			return err
		}
		if err := s.syncRelations(ctx, pkg.ID, m.Relations, resourceIDs, now); err != nil {
			return err
		}

		loaded, err := s.repo.LoadPublishedPackage(ctx, pkg.ID)
		if err != nil {
			return err
		}
		if err := validateForPublish(loaded); err != nil {
			return err
		}
		rev := domain.Revision{
			ID:             id.New(),
			PackageID:      pkg.ID,
			Version:        m.Version,
			Snapshot:       buildSnapshot(loaded, m.Seeds),
			ManifestDigest: digest,
			CreatedAt:      now,
			CreatedBy:      actor,
		}
		if err := s.repo.CreateRevision(ctx, &rev); err != nil {
			return err
		}
		pr := domain.PublishRecord{
			ID:          id.New(),
			PackageID:   pkg.ID,
			RevisionID:  rev.ID,
			Version:     m.Version,
			PublishedAt: now,
			PublishedBy: actor,
		}
		if err := s.repo.CreatePublishRecord(ctx, &pr); err != nil {
			return err
		}
		if s.schemaApplier != nil {
			for _, res := range loaded.Resources {
				if err := s.schemaApplier.Apply(ctx, pkg, res, rev); err != nil {
					return fmt.Errorf("apply schema for resource %s: %w", res.LogicalID, err)
				}
			}
		}
		if err := s.syncSeeds(ctx, m.Seeds, resourceIDs, actor); err != nil {
			return err
		}
		rec.RevisionID = rev.ID
		if err := s.repo.CreateInstallRecord(ctx, &rec); err != nil {
			return err
		}
		roles, grants, workflows := seedCounts(m.Seeds)
		return s.writeAudit(ctx, actor, "package."+string(op), audit.ResourceKindPackage, pkg.ID, audit.EffectAllow,
			nil, map[string]any{
				"version":    m.Version,
				"revisionId": rec.RevisionID,
				"seedRoles":  roles, "seedGrants": grants, "seedWorkflows": workflows,
			}, "")
	})
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// syncResources 按逻辑 ID 更新插入清单资源，并删除清单
// 已不再声明的暂存资源。返回 logicalID → 行 ID。
func (s *Service) syncResources(ctx context.Context, packageID string, manifest []domain.ManifestResource, now time.Time) (map[string]string, error) {
	existing, err := s.repo.ListResourcesByPackage(ctx, packageID)
	if err != nil {
		return nil, err
	}
	byLogical := make(map[string]*domain.Resource, len(existing))
	for i := range existing {
		byLogical[existing[i].LogicalID] = &existing[i]
	}
	ids := make(map[string]string, len(manifest))
	for _, mr := range manifest {
		if cur, ok := byLogical[mr.LogicalID]; ok {
			cur.Name = mr.Name
			cur.Kind = mr.Kind
			cur.Description = mr.Description
			cur.Label = labelOr(mr.Label, mr.Name)
			cur.PluralLabel = labelOr(mr.PluralLabel, cur.Label)
			cur.UpdatedAt = now
			if err := s.repo.UpdateResource(ctx, cur); err != nil {
				return nil, err
			}
			ids[mr.LogicalID] = cur.ID
			delete(byLogical, mr.LogicalID)
			continue
		}
		res := domain.Resource{
			ID:          id.New(),
			PackageID:   packageID,
			LogicalID:   mr.LogicalID,
			Name:        mr.Name,
			Kind:        mr.Kind,
			Description: mr.Description,
			Label:       labelOr(mr.Label, mr.Name),
			PluralLabel: labelOr(mr.PluralLabel, labelOr(mr.Label, mr.Name)),
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := s.repo.CreateResource(ctx, &res); err != nil {
			return nil, err
		}
		ids[mr.LogicalID] = res.ID
	}
	for _, leftover := range byLogical {
		if err := s.repo.DeleteResource(ctx, leftover.ID); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// syncFields 按资源更新插入清单字段，并删除清单
// 已不再声明的暂存字段。引用目标会针对本包或已安装依赖
// 中刚同步完成的资源进行解析。
func (s *Service) syncFields(ctx context.Context, pkg domain.Package, manifest []domain.ManifestResource, resourceIDs map[string]string, now time.Time) error {
	for _, mr := range manifest {
		resourceID := resourceIDs[mr.LogicalID]
		existing, err := s.repo.ListFieldsByResource(ctx, resourceID)
		if err != nil {
			return err
		}
		byLogical := make(map[string]*domain.Field, len(existing))
		for i := range existing {
			byLogical[existing[i].LogicalID] = &existing[i]
		}
		for i, mf := range mr.Fields {
			refID, err := s.resolveReference(ctx, pkg.ID, mf.Reference, resourceIDs)
			if err != nil {
				return fmt.Errorf("field %q: %w", mf.LogicalID, err)
			}
			sortOrder := mf.SortOrder
			if sortOrder == 0 {
				sortOrder = i + 1
			}
			if cur, ok := byLogical[mf.LogicalID]; ok {
				cur.Name = mf.Name
				cur.Label = labelOr(mf.Label, mf.Name)
				cur.FieldType = mf.Type
				cur.Required = mf.Required
				cur.Unique = mf.Unique
				cur.Indexed = mf.Indexed
				cur.DefaultValue = mf.DefaultValue
				cur.Formula = mf.Formula
				cur.ReferenceResourceID = refID
				cur.SortOrder = sortOrder
				cur.UpdatedAt = now
				if err := s.repo.UpdateField(ctx, cur); err != nil {
					return err
				}
				delete(byLogical, mf.LogicalID)
				continue
			}
			f := domain.Field{
				ID:                  id.New(),
				ResourceID:          resourceID,
				LogicalID:           mf.LogicalID,
				Name:                mf.Name,
				Label:               labelOr(mf.Label, mf.Name),
				FieldType:           mf.Type,
				Required:            mf.Required,
				Unique:              mf.Unique,
				Indexed:             mf.Indexed,
				DefaultValue:        mf.DefaultValue,
				Formula:             mf.Formula,
				ReferenceResourceID: refID,
				SortOrder:           sortOrder,
				CreatedAt:           now,
				UpdatedAt:           now,
			}
			if err := s.repo.CreateField(ctx, &f); err != nil {
				return err
			}
		}
		for _, leftover := range byLogical {
			if err := s.repo.DeleteField(ctx, leftover.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// syncRelations 按名称更新插入清单关系，并删除清单
// 已不再声明的暂存关系。
func (s *Service) syncRelations(ctx context.Context, packageID string, manifest []domain.ManifestRelation, resourceIDs map[string]string, now time.Time) error {
	existing, err := s.repo.ListRelationsByPackage(ctx, packageID)
	if err != nil {
		return err
	}
	byName := make(map[string]*domain.Relation, len(existing))
	for i := range existing {
		byName[existing[i].Name] = &existing[i]
	}
	for _, mr := range manifest {
		if cur, ok := byName[mr.Name]; ok {
			delete(byName, mr.Name)
			if cur.SourceResourceID == resourceIDs[mr.Source] &&
				cur.TargetResourceID == resourceIDs[mr.Target] &&
				cur.Kind == domain.RelationKind(mr.Kind) && cur.OwnerField == mr.OwnerField {
				continue
			}
			// 关系的身份是其名称；端点或类型变化会替换该关系。
			if err := s.repo.DeleteRelation(ctx, cur.ID); err != nil {
				return err
			}
		}
		rel := domain.Relation{
			ID:               id.New(),
			PackageID:        packageID,
			Name:             mr.Name,
			SourceResourceID: resourceIDs[mr.Source],
			TargetResourceID: resourceIDs[mr.Target],
			Kind:             domain.RelationKind(mr.Kind),
			OwnerField:       mr.OwnerField,
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if err := s.repo.CreateRelation(ctx, &rel); err != nil {
			return err
		}
	}
	for _, leftover := range byName {
		if err := s.repo.DeleteRelation(ctx, leftover.ID); err != nil {
			return err
		}
	}
	return nil
}

// resolveReference 将清单引用目标（包内 "resource" 或
// 跨包的 "namespace/resource"）映射为资源行 ID。
func (s *Service) resolveReference(ctx context.Context, packageID, ref string, resourceIDs map[string]string) (string, error) {
	if ref == "" {
		return "", nil
	}
	if ns, logical, ok := strings.Cut(ref, "/"); ok {
		dep, err := s.repo.GetPackageByNamespace(ctx, ns)
		if err != nil {
			return "", err
		}
		if dep == nil {
			return "", fmt.Errorf("%w: reference target package %q is not installed", ErrDependencyNotSatisfied, ns)
		}
		res, err := s.repo.GetResourceByLogicalID(ctx, dep.ID, logical)
		if err != nil {
			return "", err
		}
		if res == nil {
			return "", fmt.Errorf("%w: reference target %q not found", ErrValidation, ref)
		}
		return res.ID, nil
	}
	resourceID, ok := resourceIDs[ref]
	if !ok {
		return "", fmt.Errorf("%w: reference target %q is not a resource of this package", ErrValidation, ref)
	}
	return resourceID, nil
}

// setPackageDisabled 翻转包的停用标志并记录日志。
func (s *Service) setPackageDisabled(ctx context.Context, pkg *domain.Package, disabled bool, actor string) (*domain.InstallRecord, error) {
	op := domain.InstallOpReactivate
	action := "package.reactivate"
	if disabled {
		op = domain.InstallOpDeactivate
		action = "package.deactivate"
	}
	rec := domain.InstallRecord{
		ID:          id.New(),
		PackageID:   pkg.ID,
		Operation:   op,
		FromVersion: pkg.Version,
		ToVersion:   pkg.Version,
		Outcome:     domain.InstallOutcomeSuccess,
		CreatedAt:   s.now(),
	}
	err := dbtx.RunInTxOn(ctx, s.repo, func(ctx context.Context) error {
		if disabled {
			now := s.now()
			pkg.DisabledAt = &now
		} else {
			pkg.DisabledAt = nil
		}
		pkg.UpdatedAt = s.now()
		if err := s.repo.UpdatePackage(ctx, pkg); err != nil {
			return err
		}
		return s.repo.CreateInstallRecord(ctx, &rec)
	})
	if err != nil {
		return nil, err
	}
	s.writeAudit(ctx, actor, action, audit.ResourceKindPackage, pkg.ID, audit.EffectAllow, nil, map[string]any{"version": pkg.Version}, "")
	return &rec, nil
}

// recordInstallFailure 尽力记录失败的安装或升级；它
// 在已回滚的事务之外运行，且仅在包行
// 存在可挂载该记录时才运行。
func (s *Service) recordInstallFailure(ctx context.Context, pkg *domain.Package, op domain.InstallOperation, fromVersion, toVersion string, cause error) {
	if pkg == nil {
		return // 首次安装失败时没有可挂载该记录的对象
	}
	rec := domain.InstallRecord{
		ID:          id.New(),
		PackageID:   pkg.ID,
		Operation:   op,
		FromVersion: fromVersion,
		ToVersion:   toVersion,
		Outcome:     domain.InstallOutcomeFailed,
		Message:     cause.Error(),
		CreatedAt:   s.now(),
	}
	_ = s.repo.CreateInstallRecord(context.WithoutCancel(ctx), &rec)
}

// manifestDigest 返回规范化清单 JSON 的 SHA-256 十六进制值。
// 清单会从解析后的结构重新序列化，因此提交文档中的
// 格式与键顺序不会影响摘要。
func manifestDigest(m *domain.Manifest) (string, error) {
	canonical, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// compareVersions 解析并比较两个 semver 版本。
func compareVersions(a, b string) (int, error) {
	va, err := semver.Parse(a)
	if err != nil {
		return 0, err
	}
	vb, err := semver.Parse(b)
	if err != nil {
		return 0, err
	}
	return semver.Compare(va, vb), nil
}

// labelOr 在标签已设置时返回标签，否则返回回退值。
func labelOr(label, fallback string) string {
	if strings.TrimSpace(label) == "" {
		return fallback
	}
	return label
}

// stringField 从快照 map 中读取字符串键。内存中构建的快照
// 携带类型化的值（如 domain.FieldType），而从 JSONB 加载的
// 快照携带普通字符串，因此两者都接受。
func stringField(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", v)
	}
}
