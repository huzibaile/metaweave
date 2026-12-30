// Package metadata 提供元数据应用服务。
package metadata

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/domain/formula"
	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// 常见错误。
var (
	ErrNotFound      = errors.New("metadata not found")
	ErrAlreadyExists = domain.ErrAlreadyExists
	ErrInvalidInput  = errors.New("invalid metadata input")
	ErrNotPublished  = errors.New("package has no published revision")
	ErrValidation    = errors.New("metadata validation failed")
	ErrForbidden     = errors.New("metadata operation forbidden")
)

// AuditWriter 记录管理动作。
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// SchemaApplier 根据已发布元数据创建物理表。
type SchemaApplier interface {
	Apply(ctx context.Context, pkg domain.Package, res domain.Resource, rev domain.Revision) error
}

// Option 配置 Service 的可选协作者。
type Option func(*Service)

// WithSeedSink 在包安装和回滚过程中安装运行时种子
// （角色、授权、工作流定义）（ADR-026）。
func WithSeedSink(sink SeedSink) Option {
	return func(s *Service) { s.seedSink = sink }
}

// WithPackageTrust 配置清单签名信任公钥；require 为 true 时
// 拒绝未签名清单（ADR-043）。
func WithPackageTrust(keys map[string]ed25519.PublicKey, require bool) Option {
	return func(s *Service) {
		s.trustedPackageKeys = keys
		s.requirePackageSignature = require
	}
}

// Service 编排元数据操作。
type Service struct {
	repo          domain.Repository
	audit         AuditWriter
	schemaApplier SchemaApplier
	seedSink      SeedSink
	now           func() time.Time

	trustedPackageKeys      map[string]ed25519.PublicKey
	requirePackageSignature bool
}

// NewService 创建一个元数据服务。
func NewService(repo domain.Repository, audit AuditWriter, schemaApplier SchemaApplier, opts ...Option) *Service {
	s := &Service{
		repo:          repo,
		audit:         audit,
		schemaApplier: schemaApplier,
		now:           time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// RegisterPackage 创建一个新包。
func (s *Service) RegisterPackage(ctx context.Context, p domain.Package, actor string) (*domain.Package, error) {
	if err := validatePackage(p); err != nil {
		return nil, err
	}
	p.ID = id.New()
	p.CreatedAt = s.now()
	p.UpdatedAt = p.CreatedAt
	if err := dbtx.RunInTxOn(ctx, s.repo, func(ctx context.Context) error {
		if err := s.repo.CreatePackage(ctx, &p); err != nil {
			return err
		}
		return s.writeAudit(ctx, actor, "package.register", audit.ResourceKindPackage, p.ID, audit.EffectAllow, nil, packageToMap(p), "")
	}); err != nil {
		return nil, err
	}
	return &p, nil
}

// RegisterResource 在包下创建一个新资源。
func (s *Service) RegisterResource(ctx context.Context, r domain.Resource, actor string) (*domain.Resource, error) {
	if err := validateResource(r); err != nil {
		return nil, err
	}
	r.ID = id.New()
	r.CreatedAt = s.now()
	r.UpdatedAt = r.CreatedAt
	if err := dbtx.RunInTxOn(ctx, s.repo, func(ctx context.Context) error {
		if err := s.repo.CreateResource(ctx, &r); err != nil {
			return err
		}
		return s.writeAudit(ctx, actor, "resource.register", audit.ResourceKindResource, r.ID, audit.EffectAllow, nil, resourceToMap(r), "")
	}); err != nil {
		return nil, err
	}
	return &r, nil
}

// RegisterField 在资源下创建一个新字段。
func (s *Service) RegisterField(ctx context.Context, f domain.Field, actor string) (*domain.Field, error) {
	if err := validateField(f); err != nil {
		return nil, err
	}
	f.ID = id.New()
	f.CreatedAt = s.now()
	f.UpdatedAt = f.CreatedAt
	if err := dbtx.RunInTxOn(ctx, s.repo, func(ctx context.Context) error {
		if err := s.repo.CreateField(ctx, &f); err != nil {
			return err
		}
		return s.writeAudit(ctx, actor, "field.register", audit.ResourceKindField, f.ID, audit.EffectAllow, nil, fieldToMap(f), "")
	}); err != nil {
		return nil, err
	}
	return &f, nil
}

// PublishPackage 创建版本快照并以原子方式发布：
// 版本、发布记录、物理 schema 和审计记录
// 要么全部提交，要么全部回滚。
func (s *Service) PublishPackage(ctx context.Context, packageID, version, actor string) (*domain.PublishRecord, error) {
	if version == "" {
		return nil, fmt.Errorf("%w: version is required", ErrInvalidInput)
	}

	pkg, err := s.repo.LoadPublishedPackage(ctx, packageID)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, ErrNotFound
	}

	if err := validateForPublish(pkg); err != nil {
		return nil, err
	}

	snapshot, err := buildSnapshot(pkg, nil)
	if err != nil {
		return nil, err
	}

	rev := domain.Revision{
		ID:        id.New(),
		PackageID: packageID,
		Version:   version,
		Snapshot:  snapshot,
		CreatedAt: s.now(),
		CreatedBy: actor,
	}
	pr := domain.PublishRecord{
		ID:          id.New(),
		PackageID:   packageID,
		RevisionID:  rev.ID,
		Version:     version,
		PublishedAt: s.now(),
		PublishedBy: actor,
	}

	err = dbtx.RunInTxOn(ctx, s.repo, func(ctx context.Context) error {
		if err := s.repo.CreateRevision(ctx, &rev); err != nil {
			return err
		}
		if err := s.repo.CreatePublishRecord(ctx, &pr); err != nil {
			return err
		}
		if s.schemaApplier != nil {
			for _, res := range pkg.Resources {
				if err := s.schemaApplier.Apply(ctx, pkg.Package, res, rev); err != nil {
					return fmt.Errorf("apply schema for resource %s: %w", res.LogicalID, err)
				}
			}
		}
		return s.writeAudit(ctx, actor, "package.publish", audit.ResourceKindPackage, packageID, audit.EffectAllow, nil, map[string]any{
			"version":    version,
			"revisionId": rev.ID,
		}, "")
	})
	if err != nil {
		return nil, err
	}
	return &pr, nil
}

// GetPublishedResourceSchema 返回某资源的已发布元数据。
func (s *Service) GetPublishedResourceSchema(ctx context.Context, packageNamespace, resourceLogicalID string) (*UISchema, error) {
	pkg, err := s.repo.GetPackageByNamespace(ctx, packageNamespace)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, ErrNotFound
	}
	if pkg.DisabledAt != nil {
		return nil, fmt.Errorf("%w: %q", ErrPackageDisabled, packageNamespace)
	}

	pub, err := s.repo.GetPublishedRevision(ctx, pkg.ID)
	if err != nil {
		return nil, err
	}
	if pub == nil {
		return nil, ErrNotPublished
	}

	rev, err := s.repo.GetRevision(ctx, pub.RevisionID)
	if err != nil {
		return nil, err
	}
	if rev == nil {
		return nil, ErrNotPublished
	}

	return extractResourceUISchema(rev.Snapshot, resourceLogicalID)
}

// ListPublishedSchemas 返回所有已启用包的最新已发布资源的 UI 描述。
// 没有任何已发布版本的包会被跳过；结果按命名空间、资源逻辑 ID 排序，
// 保证前端导航的顺序稳定。
func (s *Service) ListPublishedSchemas(ctx context.Context) ([]UISchema, error) {
	packages, err := s.repo.ListPackages(ctx)
	if err != nil {
		return nil, fmt.Errorf("list packages: %w", err)
	}
	schemas := make([]UISchema, 0, len(packages))
	for i := range packages {
		pkg := &packages[i]
		if pkg.DisabledAt != nil {
			continue
		}
		pub, err := s.repo.GetPublishedRevision(ctx, pkg.ID)
		if err != nil {
			return nil, err
		}
		if pub == nil {
			continue
		}
		rev, err := s.repo.GetRevision(ctx, pub.RevisionID)
		if err != nil {
			return nil, err
		}
		if rev == nil {
			continue
		}
		snapshot, err := domain.DecodeSnapshot(rev.Snapshot)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrValidation, err)
		}
		for i := range snapshot.Resources {
			target := &snapshot.Resources[i]
			if target.Deprecated {
				continue
			}
			schema, err := buildResourceUISchema(snapshot, target, snapshot.Package.Namespace)
			if err != nil {
				return nil, err
			}
			schemas = append(schemas, *schema)
		}
	}
	sort.SliceStable(schemas, func(i, j int) bool {
		if schemas[i].Namespace != schemas[j].Namespace {
			return schemas[i].Namespace < schemas[j].Namespace
		}
		return schemas[i].Resource < schemas[j].Resource
	})
	return schemas, nil
}

// UISchema 是资源可见表单的运行时 JSON 描述。
type UISchema struct {
	ResourceID  string    `json:"resourceId"`
	Namespace   string    `json:"namespace,omitempty"`
	Resource    string    `json:"resource,omitempty"`
	Name        string    `json:"name"`
	Label       string    `json:"label"`
	PluralLabel string    `json:"pluralLabel,omitempty"`
	Description string    `json:"description,omitempty"`
	Fields      []UIField `json:"fields"`
	// List 与 Form 是 ADD-UI 扩展：只引用 Fields 的逻辑名称，
	// 不复制字段定义，保持单一事实来源。
	List UIListSchema `json:"list"`
	Form UIFormSchema `json:"form"`
}

// UIListSchema 描述列表页默认列、排序、每页条数与可筛选字段。
type UIListSchema struct {
	Columns  []string `json:"columns"`
	Sort     string   `json:"sort"`
	PageSize int      `json:"pageSize"`
	Filters  []string `json:"filters"`
}

// UIFormSchema 描述表单页字段顺序；Formula 中的字段只读展示求值结果。
type UIFormSchema struct {
	Fields  []string `json:"fields"`
	Formula []string `json:"formula"`
}

// UIField 是 UI schema 中的单个字段。
type UIField struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Label               string `json:"label"`
	Type                string `json:"type"`
	Required            bool   `json:"required"`
	Formula             string `json:"formula,omitempty"`
	ReadPermission      string `json:"readPermission,omitempty"`
	WritePermission     string `json:"writePermission,omitempty"`
	SortOrder           int    `json:"sortOrder"`
	ReferenceResourceID string `json:"referenceResourceId,omitempty"`
	DefaultValue        string `json:"defaultValue,omitempty"`
	Deprecated          bool   `json:"deprecated,omitempty"`
}

func validatePackage(p domain.Package) error {
	if strings.TrimSpace(p.Namespace) == "" {
		return fmt.Errorf("%w: namespace is required", ErrInvalidInput)
	}
	if err := domain.ValidateIdentifier("namespace", p.Namespace); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	if !p.Kind.Valid() {
		return fmt.Errorf("%w: unsupported package kind %q", ErrInvalidInput, p.Kind)
	}
	return nil
}

func validateResource(r domain.Resource) error {
	if strings.TrimSpace(r.PackageID) == "" {
		return fmt.Errorf("%w: packageId is required", ErrInvalidInput)
	}
	if strings.TrimSpace(r.LogicalID) == "" {
		return fmt.Errorf("%w: logicalId is required", ErrInvalidInput)
	}
	if err := domain.ValidateIdentifier("resource logicalId", r.LogicalID); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	if !r.Kind.Valid() {
		return fmt.Errorf("%w: unsupported resource kind %q", ErrInvalidInput, r.Kind)
	}
	return nil
}

func validateField(f domain.Field) error {
	if strings.TrimSpace(f.ResourceID) == "" {
		return fmt.Errorf("%w: resourceId is required", ErrInvalidInput)
	}
	if strings.TrimSpace(f.LogicalID) == "" {
		return fmt.Errorf("%w: logicalId is required", ErrInvalidInput)
	}
	if err := domain.ValidateIdentifier("field logicalId", f.LogicalID); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if strings.TrimSpace(f.Name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	if !f.FieldType.Valid() {
		return fmt.Errorf("%w: unsupported field type %q", ErrInvalidInput, f.FieldType)
	}
	if err := validatePermissionName(f.ReadPermission); err != nil {
		return fmt.Errorf("%w: field readPermission: %v", ErrInvalidInput, err)
	}
	if err := validatePermissionName(f.WritePermission); err != nil {
		return fmt.Errorf("%w: field writePermission: %v", ErrInvalidInput, err)
	}
	if f.FieldType == domain.FieldTypeFormula {
		if strings.TrimSpace(f.Formula) == "" {
			return fmt.Errorf("%w: formula fields require an expression", ErrInvalidInput)
		}
		if _, err := formula.NewParser(f.Formula).Parse(); err != nil {
			return fmt.Errorf("%w: formula %q: %v", ErrInvalidInput, f.LogicalID, err)
		}
	} else if strings.TrimSpace(f.Formula) != "" {
		return fmt.Errorf("%w: only formula fields may define an expression (%q)", ErrInvalidInput, f.LogicalID)
	}
	return nil
}

var permissionNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,63}$`)

// validatePermissionName 校验字段级权限动作名；空表示不限。
func validatePermissionName(name string) error {
	if name == "" {
		return nil
	}
	if len(name) > 64 || !permissionNamePattern.MatchString(name) {
		return fmt.Errorf("must match %s", permissionNamePattern)
	}
	return nil
}

func validateForPublish(pkg *domain.PublishedPackage) error {
	seen := make(map[string]struct{})
	byResource := make(map[string]map[string]string)
	knownByResource := make(map[string]map[string]struct{})
	for _, f := range pkg.Fields {
		key := f.ResourceID + "/" + f.LogicalID
		if _, exists := seen[key]; exists {
			return fmt.Errorf("%w: duplicate field logicalId %q in resource %q", ErrValidation, f.LogicalID, f.ResourceID)
		}
		seen[key] = struct{}{}
		if knownByResource[f.ResourceID] == nil {
			knownByResource[f.ResourceID] = make(map[string]struct{})
		}
		knownByResource[f.ResourceID][f.LogicalID] = struct{}{}
		if f.FieldType == domain.FieldTypeFormula {
			if f.Unique || f.Indexed {
				return fmt.Errorf("%w: formula field %q cannot be unique or indexed", ErrValidation, f.LogicalID)
			}
			if byResource[f.ResourceID] == nil {
				byResource[f.ResourceID] = make(map[string]string)
			}
			byResource[f.ResourceID][f.LogicalID] = f.Formula
		}
	}

	// 关系名可作为源资源上公式的合法聚合输入
	// （ADR-025）。
	for _, rel := range pkg.Relations {
		if knownByResource[rel.SourceResourceID] == nil {
			knownByResource[rel.SourceResourceID] = make(map[string]struct{})
		}
		if _, collides := knownByResource[rel.SourceResourceID][rel.Name]; collides {
			return fmt.Errorf("%w: relation %q collides with an existing field name", ErrValidation, rel.Name)
		}
		knownByResource[rel.SourceResourceID][rel.Name] = struct{}{}
	}

	for resourceID, formulas := range byResource {
		known := knownByResource[resourceID]
		if known == nil {
			known = map[string]struct{}{}
		}
		for logicalID, expr := range formulas {
			node, err := formula.NewParser(expr).Parse()
			if err != nil {
				return fmt.Errorf("%w: formula %q: %v", ErrValidation, logicalID, err)
			}
			for _, ref := range formula.CollectFieldRefs(node) {
				if _, ok := known[ref]; !ok {
					return fmt.Errorf("%w: formula %q references unknown field %q", ErrValidation, logicalID, ref)
				}
			}
		}
		if _, err := formula.Plan(formulas); err != nil {
			return fmt.Errorf("%w: %v", ErrValidation, err)
		}
	}
	return validateRelationsForPublish(pkg)
}

// validateRelationsForPublish 针对包中暂存的资源与字段
// 强制执行 ADR-025 的关系契约。
func validateRelationsForPublish(pkg *domain.PublishedPackage) error {
	resources := make(map[string]domain.Resource, len(pkg.Resources))
	for _, r := range pkg.Resources {
		resources[r.ID] = r
	}
	fields := make(map[string]map[string]domain.Field, len(pkg.Resources))
	for _, f := range pkg.Fields {
		if fields[f.ResourceID] == nil {
			fields[f.ResourceID] = make(map[string]domain.Field)
		}
		fields[f.ResourceID][f.LogicalID] = f
		if f.FieldType == domain.FieldTypeReference && f.ReferenceResourceID != "" {
			if _, ok := resources[f.ReferenceResourceID]; !ok {
				return fmt.Errorf("%w: field %q references a resource outside this package", ErrValidation, f.LogicalID)
			}
		}
	}

	names := make(map[string]struct{}, len(pkg.Relations))
	owners := make(map[string]string, len(pkg.Relations))
	for _, rel := range pkg.Relations {
		if _, dup := names[rel.Name]; dup {
			return fmt.Errorf("%w: duplicate relation %q", ErrValidation, rel.Name)
		}
		names[rel.Name] = struct{}{}
		if !rel.Kind.Valid() {
			return fmt.Errorf("%w: relation %q has unsupported kind %q", ErrValidation, rel.Name, rel.Kind)
		}
		source, ok := resources[rel.SourceResourceID]
		if !ok {
			return fmt.Errorf("%w: relation %q source is not a resource of this package", ErrValidation, rel.Name)
		}
		target, ok := resources[rel.TargetResourceID]
		if !ok {
			return fmt.Errorf("%w: relation %q target is not a resource of this package", ErrValidation, rel.Name)
		}
		if source.ID == target.ID && rel.Kind != domain.RelationKindSelf {
			return fmt.Errorf("%w: relation %q source and target must differ", ErrValidation, rel.Name)
		}
		if rel.Kind != domain.RelationKindMasterDetail {
			if rel.OwnerField != "" {
				return fmt.Errorf("%w: relation %q may not define an owner field", ErrValidation, rel.Name)
			}
			continue
		}
		owner, ok := fields[target.ID][rel.OwnerField]
		if !ok {
			return fmt.Errorf("%w: relation %q owner field %q is not a field of resource %q", ErrValidation, rel.Name, rel.OwnerField, target.LogicalID)
		}
		if owner.FieldType != domain.FieldTypeReference {
			return fmt.Errorf("%w: relation %q owner field %q must be a reference", ErrValidation, rel.Name, rel.OwnerField)
		}
		if !owner.Required {
			return fmt.Errorf("%w: relation %q owner field %q must be required", ErrValidation, rel.Name, rel.OwnerField)
		}
		if owner.ReferenceResourceID != source.ID {
			return fmt.Errorf("%w: relation %q owner field %q must reference resource %q", ErrValidation, rel.Name, rel.OwnerField, source.LogicalID)
		}
		key := source.ID + "/" + rel.OwnerField
		if prev, dup := owners[key]; dup {
			return fmt.Errorf("%w: owner field %q already bound by relation %q", ErrValidation, rel.OwnerField, prev)
		}
		owners[key] = rel.Name
	}
	return nil
}

func buildSnapshot(pkg *domain.PublishedPackage, seeds *domain.ManifestSeeds) (map[string]any, error) {
	snapshot := &domain.Snapshot{
		Package: domain.SnapshotPackage{
			ID:          pkg.Package.ID,
			Namespace:   pkg.Package.Namespace,
			Name:        pkg.Package.Name,
			Kind:        string(pkg.Package.Kind),
			Description: pkg.Package.Description,
			Version:     pkg.Package.Version,
		},
		Resources: make([]domain.SnapshotResource, 0, len(pkg.Resources)),
		Fields:    make([]domain.SnapshotField, 0, len(pkg.Fields)),
		Relations: make([]domain.SnapshotRelation, 0, len(pkg.Relations)),
		Seeds:     seeds,
	}
	for _, r := range pkg.Resources {
		snapshot.Resources = append(snapshot.Resources, domain.SnapshotResource{
			ID: r.ID, PackageID: r.PackageID, LogicalID: r.LogicalID, Name: r.Name,
			Kind: string(r.Kind), Description: r.Description, Label: r.Label, PluralLabel: r.PluralLabel, Deprecated: r.Deprecated,
		})
	}
	for _, f := range pkg.Fields {
		snapshot.Fields = append(snapshot.Fields, domain.SnapshotField{
			ID: f.ID, ResourceID: f.ResourceID, LogicalID: f.LogicalID, Name: f.Name, Label: f.Label,
			FieldType: string(f.FieldType), Required: f.Required, Unique: f.Unique, Indexed: f.Indexed,
			DefaultValue: f.DefaultValue, Formula: f.Formula, ReferenceResourceID: f.ReferenceResourceID,
			ReadPermission: f.ReadPermission, WritePermission: f.WritePermission, SortOrder: f.SortOrder, Deprecated: f.Deprecated,
		})
	}
	for _, r := range pkg.Relations {
		snapshot.Relations = append(snapshot.Relations, domain.SnapshotRelation{
			ID: r.ID, PackageID: r.PackageID, Name: r.Name,
			SourceResourceID: r.SourceResourceID, TargetResourceID: r.TargetResourceID,
			Kind: string(r.Kind), OwnerField: r.OwnerField,
		})
	}
	return snapshot.Encode()
}

func extractResourceUISchema(raw map[string]any, resourceLogicalID string) (*UISchema, error) {
	snapshot, err := domain.DecodeSnapshot(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	target, ok := snapshot.Resource(resourceLogicalID)
	if !ok {
		return nil, ErrNotFound
	}
	return buildResourceUISchema(snapshot, target, snapshot.Package.Namespace)
}

// buildResourceUISchema 从已解码快照构造资源的 UI 描述。
// 列表布局是确定性的默认建议：跳过已弃用、公式与带读权限的字段，
// 客户端仍应以服务端返回的记录内容为准，不把布局当作授权依据。
func buildResourceUISchema(snapshot *domain.Snapshot, target *domain.SnapshotResource, namespace string) (*UISchema, error) {
	schema := &UISchema{
		ResourceID:  target.ID,
		Namespace:   namespace,
		Resource:    target.LogicalID,
		Name:        target.Name,
		Label:       target.Label,
		PluralLabel: target.PluralLabel,
		Description: target.Description,
		List:        UIListSchema{Sort: "-created_at", PageSize: 20},
		Fields:      make([]UIField, 0),
	}
	fields := snapshot.FieldsFor(target.ID)
	sort.SliceStable(fields, func(i, j int) bool { return fields[i].SortOrder < fields[j].SortOrder })
	for _, field := range fields {
		schema.Fields = append(schema.Fields, UIField{
			ID:                  field.ID,
			Name:                field.Name,
			Label:               field.Label,
			Type:                field.FieldType,
			Required:            field.Required,
			Formula:             field.Formula,
			ReadPermission:      field.ReadPermission,
			WritePermission:     field.WritePermission,
			SortOrder:           field.SortOrder,
			ReferenceResourceID: field.ReferenceResourceID,
			DefaultValue:        field.DefaultValue,
			Deprecated:          field.Deprecated,
		})
	}
	for _, field := range fields {
		if field.Deprecated {
			continue
		}
		if field.FieldType == string(domain.FieldTypeFormula) {
			schema.Form.Formula = append(schema.Form.Formula, field.Name)
			continue
		}
		schema.Form.Fields = append(schema.Form.Fields, field.Name)
		if field.ReadPermission != "" {
			continue
		}
		if field.FieldType != string(domain.FieldTypeText) {
			if len(schema.List.Columns) < 4 {
				schema.List.Columns = append(schema.List.Columns, field.Name)
			}
		}
		if len(schema.List.Filters) < 2 && filterableType(field.FieldType) {
			schema.List.Filters = append(schema.List.Filters, field.Name)
		}
	}
	if len(schema.List.Columns) == 0 {
		for _, field := range fields {
			if field.Deprecated || field.FieldType == string(domain.FieldTypeFormula) || field.ReadPermission != "" {
				continue
			}
			schema.List.Columns = append(schema.List.Columns, field.Name)
			if len(schema.List.Columns) == 4 {
				break
			}
		}
	}
	return schema, nil
}

// filterableType 报告列表等值筛选适合直接展示为筛选控件的字段类型。
func filterableType(fieldType string) bool {
	switch domain.FieldType(fieldType) {
	case domain.FieldTypeString, domain.FieldTypeBoolean, domain.FieldTypeDate,
		domain.FieldTypeDateTime, domain.FieldTypeInteger:
		return true
	default:
		return false
	}
}

func packageToMap(p domain.Package) map[string]any {
	return map[string]any{
		"id":          p.ID,
		"namespace":   p.Namespace,
		"name":        p.Name,
		"kind":        p.Kind,
		"description": p.Description,
		"version":     p.Version,
	}
}

func resourceToMap(r domain.Resource) map[string]any {
	return map[string]any{
		"id":          r.ID,
		"packageId":   r.PackageID,
		"logicalId":   r.LogicalID,
		"name":        r.Name,
		"kind":        r.Kind,
		"description": r.Description,
		"label":       r.Label,
		"pluralLabel": r.PluralLabel,
	}
}

func fieldToMap(f domain.Field) map[string]any {
	return map[string]any{
		"id":                  f.ID,
		"resourceId":          f.ResourceID,
		"logicalId":           f.LogicalID,
		"name":                f.Name,
		"label":               f.Label,
		"fieldType":           f.FieldType,
		"required":            f.Required,
		"unique":              f.Unique,
		"indexed":             f.Indexed,
		"sortOrder":           f.SortOrder,
		"defaultValue":        f.DefaultValue,
		"formula":             f.Formula,
		"referenceResourceId": f.ReferenceResourceID,
		"readPermission":      f.ReadPermission,
		"writePermission":     f.WritePermission,
	}
}

func (s *Service) writeAudit(ctx context.Context, principalID, action, resourceKind, resourceID, effect string, before, after map[string]any, msg string) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Write(ctx, audit.Record{
		Timestamp:    s.now(),
		PrincipalID:  principalID,
		Action:       action,
		ResourceKind: resourceKind,
		ResourceID:   resourceID,
		Effect:       effect,
		Before:       before,
		After:        after,
		Message:      msg,
	})
}
