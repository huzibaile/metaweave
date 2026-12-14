package metadata

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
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
	return s.installPackage(ctx, raw, nil, actor)
}

// InstallPackageWithAssets 安装带目录制品的包：raw 是 manifest.json，
// assets 是已通过归档安全校验的文件。资产与元数据版本在同一事务中提交。
func (s *Service) InstallPackageWithAssets(ctx context.Context, raw []byte, assets []domain.PackageAsset, actor string) (*domain.InstallRecord, error) {
	return s.installPackage(ctx, raw, assets, actor)
}

func (s *Service) installPackage(ctx context.Context, raw []byte, assets []domain.PackageAsset, actor string) (*domain.InstallRecord, error) {
	var m domain.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%w: manifest is not valid JSON: %v", ErrInvalidInput, err)
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := s.verifyManifestSignature(&m); err != nil {
		return nil, err
	}
	if err := verifyManifestAssets(&m, assets); err != nil {
		return nil, err
	}
	digest, err := manifestDigest(&m)
	if err != nil {
		return nil, fmt.Errorf("digest manifest: %w", err)
	}
	if len(assets) > 0 {
		digest = combinedDigest(digest, assets)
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

	var removals *removalPlan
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
		plan, err := s.checkUpgrade(ctx, pkg.ID, &m)
		if err != nil {
			return fail(err)
		}
		removals = plan
	}

	rec, err := s.applyManifest(ctx, &m, pkg, digest, assets, op, fromVersion, actor, removals)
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
		if err := s.restoreRevisionSchema(ctx, pkg.ID, rev); err != nil {
			return err
		}
		if err := s.reapplyRollbackSchema(ctx, pkg, rev); err != nil {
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

// restoreRevisionSchema 在回滚时从目标版本快照恢复被删除的资源、
// 字段与关系。它只做增量恢复，不删除当前版本新增的结构；
// 字段策略等未进入快照的附属数据需由种子或运维重新应用。
func (s *Service) restoreRevisionSchema(ctx context.Context, packageID string, rev *domain.Revision) error {
	snapshot, err := domain.DecodeSnapshot(rev.Snapshot)
	if err != nil {
		return fmt.Errorf("decode rollback snapshot: %w", err)
	}
	now := s.now()
	existingResources, err := s.repo.ListResourcesByPackage(ctx, packageID)
	if err != nil {
		return err
	}
	byLogical := make(map[string]*domain.Resource, len(existingResources))
	for i := range existingResources {
		byLogical[existingResources[i].LogicalID] = &existingResources[i]
	}
	resourceIDs := make(map[string]string, len(snapshot.Resources))
	snapshotIDs := make(map[string]string, len(snapshot.Resources))
	for _, sr := range snapshot.Resources {
		res, ok := byLogical[sr.LogicalID]
		if !ok {
			res = &domain.Resource{
				ID: sr.ID, PackageID: packageID, LogicalID: sr.LogicalID, Name: sr.Name,
				Kind: domain.ResourceKind(sr.Kind), Description: sr.Description, Label: sr.Label,
				PluralLabel: sr.PluralLabel, Deprecated: sr.Deprecated, CreatedAt: now, UpdatedAt: now,
			}
			if err := s.repo.CreateResource(ctx, res); err != nil {
				return fmt.Errorf("restore resource %q: %w", sr.LogicalID, err)
			}
		} else {
			res.Name, res.Kind, res.Description = sr.Name, domain.ResourceKind(sr.Kind), sr.Description
			res.Label, res.PluralLabel, res.Deprecated = sr.Label, sr.PluralLabel, sr.Deprecated
			res.UpdatedAt = now
			if err := s.repo.UpdateResource(ctx, res); err != nil {
				return fmt.Errorf("restore resource %q: %w", sr.LogicalID, err)
			}
		}
		resourceIDs[sr.LogicalID] = res.ID
		snapshotIDs[sr.ID] = res.ID
	}
	for _, sf := range snapshot.Fields {
		resourceID := resourceIDs[resourceLogical(snapshot, sf.ResourceID)]
		if resourceID == "" {
			continue
		}
		existing, err := s.repo.ListFieldsByResource(ctx, resourceID)
		if err != nil {
			return err
		}
		found := false
		for i := range existing {
			if existing[i].LogicalID == sf.LogicalID {
				cur := &existing[i]
				cur.Name, cur.Label = sf.Name, sf.Label
				cur.FieldType = domain.FieldType(sf.FieldType)
				cur.Required, cur.Unique, cur.Indexed = sf.Required, sf.Unique, sf.Indexed
				cur.DefaultValue, cur.Formula = sf.DefaultValue, sf.Formula
				cur.ReferenceResourceID = snapshotIDs[sf.ReferenceResourceID]
				cur.SortOrder = sf.SortOrder
				cur.ReadPermission, cur.WritePermission = sf.ReadPermission, sf.WritePermission
				cur.Deprecated, cur.UpdatedAt = sf.Deprecated, now
				if err := s.repo.UpdateField(ctx, cur); err != nil {
					return fmt.Errorf("restore field %q: %w", sf.LogicalID, err)
				}
				found = true
				break
			}
		}
		if found {
			continue
		}
		f := domain.Field{
			ID: sf.ID, ResourceID: resourceID, LogicalID: sf.LogicalID, Name: sf.Name, Label: sf.Label,
			FieldType: domain.FieldType(sf.FieldType), Required: sf.Required, Unique: sf.Unique,
			Indexed: sf.Indexed, DefaultValue: sf.DefaultValue, Formula: sf.Formula,
			ReferenceResourceID: snapshotIDs[sf.ReferenceResourceID], ReadPermission: sf.ReadPermission,
			WritePermission: sf.WritePermission, SortOrder: sf.SortOrder, Deprecated: sf.Deprecated,
			CreatedAt: now, UpdatedAt: now,
		}
		if err := s.repo.CreateField(ctx, &f); err != nil {
			return fmt.Errorf("restore field %q: %w", sf.LogicalID, err)
		}
	}
	existingRelations, err := s.repo.ListRelationsByPackage(ctx, packageID)
	if err != nil {
		return err
	}
	byName := make(map[string]struct{}, len(existingRelations))
	for _, rel := range existingRelations {
		byName[rel.Name] = struct{}{}
	}
	for _, sr := range snapshot.Relations {
		if _, ok := byName[sr.Name]; ok {
			continue
		}
		sourceID, targetID := snapshotIDs[sr.SourceResourceID], snapshotIDs[sr.TargetResourceID]
		if sourceID == "" || targetID == "" {
			continue
		}
		rel := domain.Relation{
			ID: sr.ID, PackageID: packageID, Name: sr.Name,
			SourceResourceID: sourceID, TargetResourceID: targetID,
			Kind: domain.RelationKind(sr.Kind), OwnerField: sr.OwnerField, CreatedAt: now, UpdatedAt: now,
		}
		if err := s.repo.CreateRelation(ctx, &rel); err != nil {
			return fmt.Errorf("restore relation %q: %w", sr.Name, err)
		}
	}
	return nil
}

// reapplyRollbackSchema 为回滚后缺失的物理表与列映射重新应用目标修订，
// 使文档查询能立即使用恢复后的结构。已存在映射的修订会被 applier 跳过。
func (s *Service) reapplyRollbackSchema(ctx context.Context, pkg *domain.Package, rev *domain.Revision) error {
	if s.schemaApplier == nil {
		return nil
	}
	snapshot, err := domain.DecodeSnapshot(rev.Snapshot)
	if err != nil {
		return fmt.Errorf("decode rollback snapshot: %w", err)
	}
	wanted := make(map[string]struct{}, len(snapshot.Resources))
	for _, r := range snapshot.Resources {
		wanted[r.LogicalID] = struct{}{}
	}
	resources, err := s.repo.ListResourcesByPackage(ctx, pkg.ID)
	if err != nil {
		return err
	}
	for _, res := range resources {
		if _, ok := wanted[res.LogicalID]; !ok {
			continue
		}
		if err := s.schemaApplier.Apply(ctx, *pkg, res, *rev); err != nil {
			return fmt.Errorf("reapply schema for resource %s: %w", res.LogicalID, err)
		}
	}
	return nil
}

// resourceLogical 通过快照中的资源行 ID 查找逻辑 ID。
func resourceLogical(snapshot *domain.Snapshot, resourceID string) string {
	for _, r := range snapshot.Resources {
		if r.ID == resourceID {
			return r.LogicalID
		}
	}
	return ""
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
// RemovalInspector 检查并清理物理文档数据，用于升级删除校验。
// PostgreSQL 仓储实现该接口；其他实现必须显式提供，避免在未知
// 数据上静默删除。
type RemovalInspector interface {
	CountResourceDocuments(ctx context.Context, table string) (int64, error)
	CountResourceActions(ctx context.Context, resourceID string) (int64, error)
	CountFieldValues(ctx context.Context, table, field string) (int64, error)
	ClearFieldValues(ctx context.Context, table, field string) (int64, error)
}

type removedResource struct {
	id        string
	logicalID string
	table     string
}

type removedField struct {
	resource string
	field    string
	table    string
}

type removalPlan struct {
	resources []removedResource
	fields    []removedField
	purge     bool
}

// checkUpgrade 校验升级的扩展式约束与弃用/删除声明，并返回删除计划。
// 结构校验在此完成；数据检查与清理在安装事务内执行，避免竞态。
func (s *Service) checkUpgrade(ctx context.Context, packageID string, m *domain.Manifest) (*removalPlan, error) {
	pub, err := s.repo.GetPublishedRevision(ctx, packageID)
	if err != nil {
		return nil, err
	}
	if pub == nil {
		return nil, nil // 已注册但从未发布：无需保护
	}
	rev, err := s.repo.GetRevision(ctx, pub.RevisionID)
	if err != nil {
		return nil, err
	}
	if rev == nil {
		return nil, nil
	}

	snapshot, err := domain.DecodeSnapshot(rev.Snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInstallConflict, err)
	}
	resourceNames := map[string]string{} // 资源行 id -> logicalId
	for _, r := range snapshot.Resources {
		resourceNames[r.ID] = r.LogicalID
	}
	manifestResources := make(map[string]domain.ManifestResource, len(m.Resources))
	for _, r := range m.Resources {
		manifestResources[r.LogicalID] = r
	}
	declaredRemovedResources := make(map[string]struct{}, len(m.RemovedResources))
	for _, id := range m.RemovedResources {
		declaredRemovedResources[id] = struct{}{}
	}
	declaredRemovedFields := make(map[string]struct{}, len(m.RemovedFields))
	for _, path := range m.RemovedFields {
		declaredRemovedFields[path] = struct{}{}
	}
	plan := &removalPlan{purge: m.PurgeRemovedData}
	consumedResources := map[string]struct{}{}
	consumedFields := map[string]struct{}{}
	resourceDeprecated := map[string]bool{}
	for _, r := range snapshot.Resources {
		resourceDeprecated[r.LogicalID] = r.Deprecated
	}
	fieldDeprecated := map[string]bool{}
	for _, f := range snapshot.Fields {
		fieldDeprecated[resourceNames[f.ResourceID]+"."+f.LogicalID] = f.Deprecated
	}

	for _, r := range snapshot.Resources {
		if _, ok := manifestResources[r.LogicalID]; ok {
			continue
		}
		if _, declared := declaredRemovedResources[r.LogicalID]; !declared {
			return nil, fmt.Errorf("%w: upgrade cannot remove resource %q without declaring it in removedResources",
				ErrInstallConflict, r.LogicalID)
		}
		if !r.Deprecated {
			return nil, fmt.Errorf("%w: resource %q must be deprecated in the previous published version before removal",
				ErrInstallConflict, r.LogicalID)
		}
		consumedResources[r.LogicalID] = struct{}{}
		plan.resources = append(plan.resources, removedResource{
			id:        r.ID,
			logicalID: r.LogicalID,
			table:     domain.PhysicalTableName(m.Namespace, r.LogicalID),
		})
	}
	for id := range declaredRemovedResources {
		if _, ok := resourceDeprecated[id]; !ok {
			return nil, fmt.Errorf("%w: removedResources lists unknown resource %q", ErrInstallConflict, id)
		}
	}
	for _, f := range snapshot.Fields {
		resLogical := resourceNames[f.ResourceID]
		path := resLogical + "." + f.LogicalID
		if _, removedResource := consumedResources[resLogical]; removedResource {
			continue
		}
		res, ok := manifestResources[resLogical]
		if !ok {
			continue
		}
		var mf *domain.ManifestField
		for i := range res.Fields {
			if res.Fields[i].LogicalID == f.LogicalID {
				mf = &res.Fields[i]
				break
			}
		}
		if mf == nil {
			if _, declared := declaredRemovedFields[path]; !declared {
				return nil, fmt.Errorf("%w: upgrade cannot remove field %q of resource %q without declaring it in removedFields",
					ErrInstallConflict, f.LogicalID, resLogical)
			}
			if !f.Deprecated {
				return nil, fmt.Errorf("%w: field %q of resource %q must be deprecated before removal",
					ErrInstallConflict, f.LogicalID, resLogical)
			}
			consumedFields[path] = struct{}{}
			plan.fields = append(plan.fields, removedField{
				resource: resLogical,
				field:    f.LogicalID,
				table:    domain.PhysicalTableName(m.Namespace, resLogical),
			})
			continue
		}
		if string(mf.Type) != f.FieldType {
			return nil, fmt.Errorf("%w: upgrade cannot change type of field %q from %q to %q",
				ErrInstallConflict, f.LogicalID, f.FieldType, mf.Type)
		}
		if !f.Required && mf.Required {
			return nil, fmt.Errorf("%w: upgrade cannot make field %q of resource %q required",
				ErrInstallConflict, f.LogicalID, resLogical)
		}
	}
	for path := range declaredRemovedFields {
		resLogical, fieldLogical, _ := domain.SplitFieldPath(path)
		if _, removedResource := consumedResources[resLogical]; removedResource {
			return nil, fmt.Errorf("%w: removedFields lists %q of removed resource %q", ErrInstallConflict, fieldLogical, resLogical)
		}
		if _, ok := fieldDeprecated[path]; !ok {
			return nil, fmt.Errorf("%w: removedFields lists unknown field %q", ErrInstallConflict, path)
		}
		if _, ok := consumedFields[path]; !ok {
			return nil, fmt.Errorf("%w: removedFields lists field %q that is still declared in resources", ErrInstallConflict, path)
		}
	}
	return plan, nil
}

// applyRemovals 在安装事务内检查并清理被删除项的数据。
func (s *Service) applyRemovals(ctx context.Context, plan *removalPlan, actor string) error {
	if plan == nil || (len(plan.resources) == 0 && len(plan.fields) == 0) {
		return nil
	}
	inspector, ok := s.repo.(RemovalInspector)
	if !ok {
		return fmt.Errorf("%w: repository does not support removal data checks", ErrInstallConflict)
	}
	for _, res := range plan.resources {
		count, err := inspector.CountResourceDocuments(ctx, res.table)
		if err != nil {
			return fmt.Errorf("count documents of removed resource %q: %w", res.logicalID, err)
		}
		if count > 0 {
			return fmt.Errorf("%w: resource %q still has %d documents; remove them before upgrading",
				ErrInstallConflict, res.logicalID, count)
		}
		actions, err := inspector.CountResourceActions(ctx, res.id)
		if err != nil {
			return fmt.Errorf("count actions of removed resource %q: %w", res.logicalID, err)
		}
		if actions > 0 {
			return fmt.Errorf("%w: resource %q still has %d actions; remove them before upgrading",
				ErrInstallConflict, res.logicalID, actions)
		}
	}
	for _, f := range plan.fields {
		count, err := inspector.CountFieldValues(ctx, f.table, f.field)
		if err != nil {
			return fmt.Errorf("count values of removed field %q: %w", f.resource+"."+f.field, err)
		}
		cleared := int64(0)
		if count > 0 {
			if !plan.purge {
				return fmt.Errorf("%w: field %q of resource %q still has %d values; set purgeRemovedData to clear them or remove the data first",
					ErrInstallConflict, f.field, f.resource, count)
			}
			cleared, err = inspector.ClearFieldValues(ctx, f.table, f.field)
			if err != nil {
				return fmt.Errorf("clear values of removed field %q: %w", f.resource+"."+f.field, err)
			}
		}
		if err := s.writeAudit(ctx, actor, "package.field.removed", audit.ResourceKindField, f.resource+"."+f.field,
			audit.EffectAllow, nil, map[string]any{"resource": f.resource, "field": f.field, "clearedValues": cleared}, ""); err != nil {
			return err
		}
	}
	for _, res := range plan.resources {
		if err := s.writeAudit(ctx, actor, "package.resource.removed", audit.ResourceKindResource, res.logicalID,
			audit.EffectAllow, nil, map[string]any{"resource": res.logicalID}, ""); err != nil {
			return err
		}
	}
	return nil
}

// applyManifest 更新插入包定义、发布新版本并
// 记录日志，全部在同一个事务中完成。
func (s *Service) applyManifest(ctx context.Context, m *domain.Manifest, existing *domain.Package, digest string, assets []domain.PackageAsset, op domain.InstallOperation, fromVersion, actor string, removals *removalPlan) (*domain.InstallRecord, error) {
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
		if err := s.applyRemovals(ctx, removals, actor); err != nil {
			return err
		}
		if err := s.repo.UpdatePackage(ctx, &pkg); err != nil {
			return err
		}

		resourceIDs, err := s.syncResources(ctx, pkg.ID, m, now)
		if err != nil {
			return err
		}
		if err := s.syncFields(ctx, pkg, m, resourceIDs, now); err != nil {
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
		snapshot, err := buildSnapshot(loaded, m.Seeds)
		if err != nil {
			return err
		}
		rev := domain.Revision{
			ID:             id.New(),
			PackageID:      pkg.ID,
			Version:        m.Version,
			Snapshot:       snapshot,
			ManifestDigest: digest,
			CreatedAt:      now,
			CreatedBy:      actor,
		}
		if err := s.repo.CreateRevision(ctx, &rev); err != nil {
			return err
		}
		if len(assets) > 0 {
			if err := s.repo.ReplacePackageAssets(ctx, rev.ID, assets); err != nil {
				return err
			}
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
func (s *Service) syncResources(ctx context.Context, packageID string, m *domain.Manifest, now time.Time) (map[string]string, error) {
	deprecated := make(map[string]struct{}, len(m.DeprecatedResources))
	for _, id := range m.DeprecatedResources {
		deprecated[id] = struct{}{}
	}
	existing, err := s.repo.ListResourcesByPackage(ctx, packageID)
	if err != nil {
		return nil, err
	}
	byLogical := make(map[string]*domain.Resource, len(existing))
	for i := range existing {
		byLogical[existing[i].LogicalID] = &existing[i]
	}
	ids := make(map[string]string, len(m.Resources))
	for _, mr := range m.Resources {
		if cur, ok := byLogical[mr.LogicalID]; ok {
			cur.Name = mr.Name
			cur.Kind = mr.Kind
			cur.Description = mr.Description
			cur.Label = labelOr(mr.Label, mr.Name)
			cur.PluralLabel = labelOr(mr.PluralLabel, cur.Label)
			_, cur.Deprecated = deprecated[mr.LogicalID]
			cur.UpdatedAt = now
			if err := s.repo.UpdateResource(ctx, cur); err != nil {
				return nil, err
			}
			ids[mr.LogicalID] = cur.ID
			delete(byLogical, mr.LogicalID)
			continue
		}
		_, isDeprecated := deprecated[mr.LogicalID]
		res := domain.Resource{
			ID:          id.New(),
			PackageID:   packageID,
			LogicalID:   mr.LogicalID,
			Name:        mr.Name,
			Kind:        mr.Kind,
			Description: mr.Description,
			Label:       labelOr(mr.Label, mr.Name),
			PluralLabel: labelOr(mr.PluralLabel, labelOr(mr.Label, mr.Name)),
			Deprecated:  isDeprecated,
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
func (s *Service) syncFields(ctx context.Context, pkg domain.Package, m *domain.Manifest, resourceIDs map[string]string, now time.Time) error {
	deprecated := make(map[string]struct{}, len(m.DeprecatedFields))
	for _, path := range m.DeprecatedFields {
		deprecated[path] = struct{}{}
	}
	for _, mr := range m.Resources {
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
				_, cur.Deprecated = deprecated[mr.LogicalID+"."+mf.LogicalID]
				cur.UpdatedAt = now
				if err := s.repo.UpdateField(ctx, cur); err != nil {
					return err
				}
				delete(byLogical, mf.LogicalID)
				continue
			}
			_, isDeprecated := deprecated[mr.LogicalID+"."+mf.LogicalID]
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
				Deprecated:          isDeprecated,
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
		if err := s.repo.CreateInstallRecord(ctx, &rec); err != nil {
			return err
		}
		// 包级停用/启用影响所有租户，审计必须与变更同事务，
		// 审计失败时变更整体回滚（ADR-031 / S6-003）。
		return s.writeAudit(ctx, actor, action, audit.ResourceKindPackage, pkg.ID, audit.EffectAllow, nil, map[string]any{"version": pkg.Version}, "")
	})
	if err != nil {
		return nil, err
	}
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
	canonical, err := m.CanonicalBytes()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// verifyManifestSignature 按配置的信任公钥验证清单签名。
// 未配置信任公钥时，已签名清单被拒绝（无法验证）；未签名
// 清单仅在 requirePackageSignature 为 false 时允许。
func (s *Service) verifyManifestSignature(m *domain.Manifest) error {
	if m.Signature == nil {
		if s.requirePackageSignature {
			return fmt.Errorf("%w: package manifest must be signed", ErrInvalidInput)
		}
		return nil
	}
	key, ok := s.trustedPackageKeys[m.Signature.KeyID]
	if !ok {
		return fmt.Errorf("%w: package signature keyId %q is not trusted", ErrInvalidInput, m.Signature.KeyID)
	}
	payload, err := m.CanonicalBytes()
	if err != nil {
		return fmt.Errorf("canonicalize signed manifest: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(m.Signature.Value)
	if err != nil {
		return fmt.Errorf("%w: package signature is not standard base64: %v", ErrInvalidInput, err)
	}
	if !ed25519.Verify(key, payload, raw) {
		return fmt.Errorf("%w: package signature verification failed for keyId %q", ErrInvalidInput, m.Signature.KeyID)
	}
	return nil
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

// verifyManifestAssets 要求目录制品的实际资产与清单声明逐项一致。
// 声明摘要进入清单签名，因此篡改、缺失或多余资产都会被拒绝。
func verifyManifestAssets(m *domain.Manifest, assets []domain.PackageAsset) error {
	if len(m.Assets) == 0 {
		if len(assets) > 0 {
			return fmt.Errorf("%w: directory artifacts must declare manifest.assets", ErrInvalidInput)
		}
		return nil
	}
	if len(assets) != len(m.Assets) {
		return fmt.Errorf("%w: manifest declares %d assets but archive contains %d", ErrInvalidInput, len(m.Assets), len(assets))
	}
	declared := make(map[string]string, len(m.Assets))
	for _, asset := range m.Assets {
		declared[asset.Path] = asset.SHA256
	}
	seen := make(map[string]struct{}, len(assets))
	for _, asset := range assets {
		digest, ok := declared[asset.Path]
		if !ok {
			return fmt.Errorf("%w: archive contains undeclared asset %q", ErrInvalidInput, asset.Path)
		}
		if digest != strings.ToLower(asset.SHA256) {
			return fmt.Errorf("%w: asset %q digest does not match manifest", ErrInvalidInput, asset.Path)
		}
		seen[asset.Path] = struct{}{}
	}
	if len(seen) != len(declared) {
		return fmt.Errorf("%w: manifest declares assets missing from archive", ErrInvalidInput)
	}
	return nil
}

// combinedDigest 把清单摘要与资产摘要绑定到同一版本标识。
func combinedDigest(manifestDigest string, assets []domain.PackageAsset) string {
	h := sha256.New()
	h.Write([]byte(manifestDigest))
	for _, asset := range assets {
		h.Write([]byte{0})
		h.Write([]byte(asset.Path))
		h.Write([]byte{0})
		h.Write([]byte(asset.SHA256))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// GetPackageAsset 返回包当前已发布版本的资产。
func (s *Service) GetPackageAsset(ctx context.Context, namespace, path string) (*domain.PackageAsset, error) {
	pkg, err := s.repo.GetPackageByNamespace(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, domain.ErrNotFound
	}
	publish, err := s.repo.GetPublishedRevision(ctx, pkg.ID)
	if err != nil {
		return nil, err
	}
	if publish == nil {
		return nil, domain.ErrNotFound
	}
	return s.repo.GetPackageAsset(ctx, publish.RevisionID, path)
}
