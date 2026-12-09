// Package metadata provides the metadata application service.
package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"metaweave/internal/domain/audit"
	"metaweave/internal/domain/formula"
	domain "metaweave/internal/domain/metadata"
	"metaweave/internal/platform/id"
)

// Common errors.
var (
	ErrNotFound      = errors.New("metadata not found")
	ErrAlreadyExists = errors.New("metadata already exists")
	ErrInvalidInput  = errors.New("invalid metadata input")
	ErrNotPublished  = errors.New("package has no published revision")
	ErrValidation    = errors.New("metadata validation failed")
)

// AuditWriter records management actions.
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// SchemaApplier creates physical tables from published metadata.
type SchemaApplier interface {
	Apply(ctx context.Context, pkg domain.Package, res domain.Resource, rev domain.Revision) error
}

// Service orchestrates metadata operations.
type Service struct {
	repo          domain.Repository
	audit         AuditWriter
	schemaApplier SchemaApplier
	now           func() time.Time
}

// NewService creates a metadata service.
func NewService(repo domain.Repository, audit AuditWriter, schemaApplier SchemaApplier) *Service {
	return &Service{
		repo:          repo,
		audit:         audit,
		schemaApplier: schemaApplier,
		now:           time.Now,
	}
}

// RegisterPackage creates a new package.
func (s *Service) RegisterPackage(ctx context.Context, p domain.Package, actor string) (*domain.Package, error) {
	if err := validatePackage(p); err != nil {
		return nil, err
	}
	p.ID = id.New()
	p.CreatedAt = s.now()
	p.UpdatedAt = p.CreatedAt
	if err := s.repo.CreatePackage(ctx, &p); err != nil {
		return nil, err
	}
	s.writeAudit(ctx, actor, "package.register", "mw_package", p.ID, "allow", nil, packageToMap(p), "")
	return &p, nil
}

// RegisterResource creates a new resource under a package.
func (s *Service) RegisterResource(ctx context.Context, r domain.Resource, actor string) (*domain.Resource, error) {
	if err := validateResource(r); err != nil {
		return nil, err
	}
	r.ID = id.New()
	r.CreatedAt = s.now()
	r.UpdatedAt = r.CreatedAt
	if err := s.repo.CreateResource(ctx, &r); err != nil {
		return nil, err
	}
	s.writeAudit(ctx, actor, "resource.register", "mw_resource", r.ID, "allow", nil, resourceToMap(r), "")
	return &r, nil
}

// RegisterField creates a new field under a resource.
func (s *Service) RegisterField(ctx context.Context, f domain.Field, actor string) (*domain.Field, error) {
	if err := validateField(f); err != nil {
		return nil, err
	}
	f.ID = id.New()
	f.CreatedAt = s.now()
	f.UpdatedAt = f.CreatedAt
	if err := s.repo.CreateField(ctx, &f); err != nil {
		return nil, err
	}
	s.writeAudit(ctx, actor, "field.register", "mw_field", f.ID, "allow", nil, fieldToMap(f), "")
	return &f, nil
}

// PublishPackage creates a revision snapshot and publishes it atomically:
// the revision, the publish record, the physical schema and the audit record
// either all commit or all roll back.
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

	snapshot, err := buildSnapshot(pkg)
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

	err = s.runInTx(ctx, func(ctx context.Context) error {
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
		s.writeAudit(ctx, actor, "package.publish", "mw_package", packageID, "allow", nil, map[string]any{
			"version":    version,
			"revisionId": rev.ID,
		}, "")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &pr, nil
}

// runInTx runs fn in a transaction when the repository supports one, and
// directly otherwise (in-memory fakes used by unit tests).
func (s *Service) runInTx(ctx context.Context, fn func(context.Context) error) error {
	if tx, ok := s.repo.(interface {
		RunInTx(context.Context, func(context.Context) error) error
	}); ok {
		return tx.RunInTx(ctx, fn)
	}
	return fn(ctx)
}

// GetPublishedResourceSchema returns the published metadata for a resource.
func (s *Service) GetPublishedResourceSchema(ctx context.Context, packageNamespace, resourceLogicalID string) (*UISchema, error) {
	pkg, err := s.repo.GetPackageByNamespace(ctx, packageNamespace)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, ErrNotFound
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

	return extractResourceUISchema(rev.Snapshot, resourceLogicalID)
}

// UISchema is the runtime JSON description of a resource's visible form.
type UISchema struct {
	ResourceID string    `json:"resourceId"`
	Name       string    `json:"name"`
	Label      string    `json:"label"`
	Fields     []UIField `json:"fields"`
}

// UIField is a single field in the UI schema.
type UIField struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Formula  string `json:"formula,omitempty"`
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

func validateForPublish(pkg *domain.PublishedPackage) error {
	seen := make(map[string]struct{})
	byResource := make(map[string]map[string]string)
	for _, f := range pkg.Fields {
		key := f.ResourceID + "/" + f.LogicalID
		if _, exists := seen[key]; exists {
			return fmt.Errorf("%w: duplicate field logicalId %q in resource %q", ErrValidation, f.LogicalID, f.ResourceID)
		}
		seen[key] = struct{}{}
		if f.FieldType == domain.FieldTypeFormula {
			if byResource[f.ResourceID] == nil {
				byResource[f.ResourceID] = make(map[string]string)
			}
			byResource[f.ResourceID][f.LogicalID] = f.Formula
		}
	}

	for resourceID, formulas := range byResource {
		known := make(map[string]struct{})
		for _, f := range pkg.Fields {
			if f.ResourceID == resourceID {
				known[f.LogicalID] = struct{}{}
			}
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
	return nil
}

func buildSnapshot(pkg *domain.PublishedPackage) (map[string]any, error) {
	snapshot := map[string]any{
		"package": packageToMap(pkg.Package),
	}
	resources := make([]map[string]any, 0, len(pkg.Resources))
	for _, r := range pkg.Resources {
		resources = append(resources, resourceToMap(r))
	}
	snapshot["resources"] = resources

	fields := make([]map[string]any, 0, len(pkg.Fields))
	for _, f := range pkg.Fields {
		fields = append(fields, fieldToMap(f))
	}
	snapshot["fields"] = fields
	return snapshot, nil
}

func extractResourceUISchema(snapshot map[string]any, resourceLogicalID string) (*UISchema, error) {
	resList := mapSlice(snapshot["resources"])
	if resList == nil {
		return nil, ErrNotFound
	}
	var target map[string]any
	for _, res := range resList {
		if asString(res["logicalId"]) == resourceLogicalID {
			target = res
			break
		}
	}
	if target == nil {
		return nil, ErrNotFound
	}

	schema := &UISchema{
		ResourceID: asString(target["id"]),
		Name:       asString(target["name"]),
		Label:      asString(target["label"]),
	}

	fieldList := mapSlice(snapshot["fields"])
	if fieldList == nil {
		return schema, nil
	}
	for _, f := range fieldList {
		if asString(f["resourceId"]) != asString(target["id"]) {
			continue
		}
		schema.Fields = append(schema.Fields, UIField{
			ID:       asString(f["id"]),
			Name:     asString(f["name"]),
			Label:    asString(f["label"]),
			Type:     asString(f["fieldType"]),
			Required: asBool(f["required"]),
			Formula:  asString(f["formula"]),
		})
	}
	return schema, nil
}

func mapSlice(v any) []map[string]any {
	switch s := v.(type) {
	case []map[string]any:
		return s
	case []any:
		var out []map[string]any
		for _, item := range s {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asBool(v any) bool {
	b, _ := v.(bool)
	return b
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
		"id":           f.ID,
		"resourceId":   f.ResourceID,
		"logicalId":    f.LogicalID,
		"name":         f.Name,
		"label":        f.Label,
		"fieldType":    f.FieldType,
		"required":     f.Required,
		"unique":       f.Unique,
		"indexed":      f.Indexed,
		"sortOrder":    f.SortOrder,
		"defaultValue": f.DefaultValue,
		"formula":      f.Formula,
	}
}

func (s *Service) writeAudit(ctx context.Context, principalID, action, resourceKind, resourceID, effect string, before, after map[string]any, msg string) {
	if s.audit == nil {
		return
	}
	afterJSON, _ := json.Marshal(after)
	beforeJSON, _ := json.Marshal(before)
	var beforeMap map[string]any
	var afterMap map[string]any
	json.Unmarshal(beforeJSON, &beforeMap)
	json.Unmarshal(afterJSON, &afterMap)
	_ = s.audit.Write(ctx, audit.Record{
		Timestamp:    s.now(),
		PrincipalID:  principalID,
		Action:       action,
		ResourceKind: resourceKind,
		ResourceID:   resourceID,
		Effect:       effect,
		Before:       beforeMap,
		After:        afterMap,
		Message:      msg,
	})
}
