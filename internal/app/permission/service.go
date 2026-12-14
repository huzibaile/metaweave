// Package permission 提供权限应用服务。
package permission

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/permission"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// 常见错误。
var (
	ErrNotFound     = errors.New("permission object not found")
	ErrInvalidInput = errors.New("invalid permission input")
)

// AuditWriter 记录权限变更。
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// Service 编排授权操作。
type Service struct {
	repo    domain.Repository
	audit   AuditWriter
	now     func() time.Time
	runInTx func(ctx context.Context, fn func(context.Context) error) error
}

// Option 用于定制权限服务。
type Option func(*Service)

// WithAudit 将权限变更记录到给定的审计写入器。
func WithAudit(w AuditWriter) Option {
	return func(s *Service) { s.audit = w }
}

// NewService 创建一个权限服务。
func NewService(repo domain.Repository, opts ...Option) *Service {
	s := &Service{
		repo: repo,
		now:  time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	s.runInTx = func(ctx context.Context, fn func(context.Context) error) error {
		return dbtx.RunInTxOn(ctx, s.repo, fn)
	}
	return s
}

// CreatePrincipal 创建一个新主体。
func (s *Service) CreatePrincipal(ctx context.Context, p domain.Principal) (*domain.Principal, error) {
	if strings.TrimSpace(p.Name) == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	p.ID = id.New()
	p.CreatedAt = s.now()
	p.UpdatedAt = p.CreatedAt
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreatePrincipal(ctx, &p); err != nil {
			return err
		}
		return s.writeAudit(ctx, "permission.create_principal", audit.ResourceKindPrincipal, p.ID, "", map[string]any{"name": p.Name})
	}); err != nil {
		return nil, err
	}
	return &p, nil
}

// CreateRole 创建一个新角色。
func (s *Service) CreateRole(ctx context.Context, r domain.Role) (*domain.Role, error) {
	if strings.TrimSpace(r.Name) == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	r.ID = id.New()
	r.CreatedAt = s.now()
	r.UpdatedAt = r.CreatedAt
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateRole(ctx, &r); err != nil {
			return err
		}
		return s.writeAudit(ctx, "permission.create_role", audit.ResourceKindRole, r.ID, "", map[string]any{"name": r.Name})
	}); err != nil {
		return nil, err
	}
	return &r, nil
}

// GetRoleByName 按全局唯一名称读取角色，供实施人员按种子角色名
// 分配权限，避免依赖内部 ID 查询。
func (s *Service) GetRoleByName(ctx context.Context, name string) (*domain.Role, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	role, err := s.repo.GetRoleByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if role == nil {
		return nil, ErrNotFound
	}
	return role, nil
}

// AssignRole 将角色分配给主体。
func (s *Service) AssignRole(ctx context.Context, principalID, roleID, actor string) error {
	if strings.TrimSpace(principalID) == "" || strings.TrimSpace(roleID) == "" {
		return fmt.Errorf("%w: principalId and roleId are required", ErrInvalidInput)
	}
	a := domain.RoleAssignment{
		ID:          id.New(),
		PrincipalID: principalID,
		RoleID:      roleID,
		CreatedAt:   s.now(),
		CreatedBy:   actor,
	}
	return s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.AssignRole(ctx, &a); err != nil {
			return err
		}
		return s.writeAudit(ctx, "permission.assign_role", audit.ResourceKindRole, roleID, actor,
			map[string]any{"principalId": principalID, "roleId": roleID})
	})
}

// CreateGrant 创建一条权限授权。
func (s *Service) CreateGrant(ctx context.Context, g domain.Grant, actor string) (*domain.Grant, error) {
	if strings.TrimSpace(g.RoleID) == "" || strings.TrimSpace(g.ResourceID) == "" || strings.TrimSpace(g.Action) == "" {
		return nil, fmt.Errorf("%w: roleId, resourceId and action are required", ErrInvalidInput)
	}
	if g.Effect != domain.EffectAllow && g.Effect != domain.EffectDeny {
		return nil, fmt.Errorf("%w: effect must be allow or deny", ErrInvalidInput)
	}
	if g.DataScope == "" {
		g.DataScope = domain.DataScopeAll
	}
	if !validDataScope(g.DataScope) {
		return nil, fmt.Errorf("%w: unsupported dataScope %q", ErrInvalidInput, g.DataScope)
	}
	g.ID = id.New()
	g.CreatedAt = s.now()
	g.CreatedBy = actor
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateGrant(ctx, &g); err != nil {
			return err
		}
		return s.writeAudit(ctx, "permission.create_grant", audit.ResourceKindGrant, g.ID, actor,
			map[string]any{"roleId": g.RoleID, "resourceId": g.ResourceID, "action": g.Action, "effect": g.Effect})
	}); err != nil {
		return nil, err
	}
	return &g, nil
}

// writeAudit 在权限变更的同一事务内记录审计；失败则回滚
// 变更（ADR-031）。
func (s *Service) writeAudit(ctx context.Context, action, kind, resourceID, principalID string, after map[string]any) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Write(ctx, audit.Record{
		Timestamp:    s.now(),
		PrincipalID:  principalID,
		Action:       action,
		ResourceKind: kind,
		ResourceID:   resourceID,
		Effect:       audit.EffectAllow,
		After:        after,
	})
}

// Decide 返回某主体对某资源执行某动作的授权决策。
func (s *Service) Decide(ctx context.Context, principalID, resourceID, action string) (domain.Decision, error) {
	var decision domain.Decision
	err := s.runInTx(ctx, func(ctx context.Context) error {
		var err error
		decision, err = s.decide(ctx, principalID, resourceID, action)
		return err
	})
	if err != nil {
		return domain.Decision{}, err
	}
	return decision, nil
}

func (s *Service) decide(ctx context.Context, principalID, resourceID, action string) (domain.Decision, error) {
	defaultDeny := domain.Decision{
		Allowed:    false,
		Effect:     domain.EffectDeny,
		ResourceID: resourceID,
		Action:     action,
		Reason:     "default deny",
	}

	roleIDs, err := s.repo.ListRoleIDsByPrincipal(ctx, principalID)
	if err != nil {
		return domain.Decision{}, err
	}
	if len(roleIDs) == 0 {
		return defaultDeny, nil
	}

	grants, err := s.repo.ListGrantsByRolesAndResource(ctx, roleIDs, resourceID)
	if err != nil {
		return domain.Decision{}, err
	}

	var allowed bool
	scope := domain.DataScope("")
	for _, g := range grants {
		if g.Action != action && g.Action != "*" {
			continue
		}
		if g.Effect == domain.EffectDeny {
			return domain.Decision{
				Allowed:    false,
				Effect:     domain.EffectDeny,
				ResourceID: resourceID,
				Action:     action,
				Reason:     "explicit deny",
			}, nil
		}
		allowed = true
		if scopeStrength(g.DataScope) > scopeStrength(scope) {
			scope = g.DataScope
		}
	}

	if allowed {
		if scope == "" {
			scope = domain.DataScopeAll
		}
		orgIDs, err := s.resolveScopeOrgs(ctx, principalID, scope)
		if err != nil {
			return domain.Decision{}, err
		}
		return domain.Decision{
			Allowed:     true,
			Effect:      domain.EffectAllow,
			ResourceID:  resourceID,
			Action:      action,
			DataScope:   scope,
			ScopeOrgIDs: orgIDs,
			Reason:      "granted",
		}, nil
	}
	return defaultDeny, nil
}

// CreateOrgUnit 创建组织树节点；根节点 parentId 为空。
func (s *Service) CreateOrgUnit(ctx context.Context, name, parentID, actor string) (*domain.OrgUnit, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	depth := 0
	if parentID != "" {
		parent, err := s.repo.GetOrgUnit(ctx, parentID)
		if err != nil {
			return nil, err
		}
		if parent == nil || !parent.Active {
			return nil, fmt.Errorf("%w: parent org unit not found or inactive", ErrInvalidInput)
		}
		depth = parent.Depth + 1
		if depth > 20 {
			return nil, fmt.Errorf("%w: org unit depth exceeds 20", ErrInvalidInput)
		}
	}
	units, err := s.repo.ListOrgUnits(ctx)
	if err != nil {
		return nil, err
	}
	for i := range units {
		if units[i].ParentID == parentID && units[i].Name == name {
			return nil, fmt.Errorf("%w: org unit name %q already exists under the parent", ErrInvalidInput, name)
		}
	}
	unit := domain.OrgUnit{
		ID:        id.New(),
		ParentID:  parentID,
		Name:      name,
		Depth:     depth,
		Active:    true,
		CreatedAt: s.now(),
	}
	unit.UpdatedAt = unit.CreatedAt
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateOrgUnit(ctx, &unit); err != nil {
			return err
		}
		return s.writeAudit(ctx, "permission.create_org_unit", audit.ResourceKindPrincipal, unit.ID, actor,
			map[string]any{"name": unit.Name, "parentId": unit.ParentID, "depth": unit.Depth})
	}); err != nil {
		return nil, err
	}
	return &unit, nil
}

// ListOrgUnits 返回组织树。
func (s *Service) ListOrgUnits(ctx context.Context) ([]domain.OrgUnit, error) {
	return s.repo.ListOrgUnits(ctx)
}

// AssignPrincipalOrg 将主体加入组织；primary 为真时替换既有主组织。
func (s *Service) AssignPrincipalOrg(ctx context.Context, principalID, orgUnitID string, primary bool, actor string) (*domain.PrincipalOrg, error) {
	if strings.TrimSpace(principalID) == "" || strings.TrimSpace(orgUnitID) == "" {
		return nil, fmt.Errorf("%w: principalId and orgUnitId are required", ErrInvalidInput)
	}
	principal, err := s.repo.GetPrincipal(ctx, principalID)
	if err != nil {
		return nil, err
	}
	if principal == nil {
		return nil, fmt.Errorf("%w: principal not found", ErrNotFound)
	}
	unit, err := s.repo.GetOrgUnit(ctx, orgUnitID)
	if err != nil {
		return nil, err
	}
	if unit == nil || !unit.Active {
		return nil, fmt.Errorf("%w: org unit not found or inactive", ErrInvalidInput)
	}
	m := domain.PrincipalOrg{
		PrincipalID: principalID,
		OrgUnitID:   orgUnitID,
		Primary:     primary,
		CreatedAt:   s.now(),
	}
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.AssignPrincipalOrg(ctx, &m); err != nil {
			return err
		}
		return s.writeAudit(ctx, "permission.assign_org", audit.ResourceKindPrincipal, principalID, actor,
			map[string]any{"orgUnitId": orgUnitID, "primary": primary})
	}); err != nil {
		return nil, err
	}
	return &m, nil
}

// ListPrincipalOrgs 返回主体的组织成员关系。
func (s *Service) ListPrincipalOrgs(ctx context.Context, principalID string) ([]domain.PrincipalOrg, error) {
	return s.repo.ListPrincipalOrgs(ctx, principalID)
}

// PrimaryOrgID 返回主体主组织 ID；未设置时返回空串。
func (s *Service) PrimaryOrgID(ctx context.Context, principalID string) (string, error) {
	return s.repo.GetPrimaryOrgID(ctx, principalID)
}

func validDataScope(scope domain.DataScope) bool {
	switch scope {
	case domain.DataScopeAll, domain.DataScopeSelf, domain.DataScopeOrg, domain.DataScopeOrgSubtree:
		return true
	}
	return false
}

func scopeStrength(scope domain.DataScope) int {
	switch scope {
	case domain.DataScopeAll:
		return 4
	case domain.DataScopeOrgSubtree:
		return 3
	case domain.DataScopeOrg:
		return 2
	case domain.DataScopeSelf:
		return 1
	}
	return 0
}

// resolveScopeOrgs 计算数据范围对应的组织 ID 集合。
func (s *Service) resolveScopeOrgs(ctx context.Context, principalID string, scope domain.DataScope) ([]string, error) {
	switch scope {
	case domain.DataScopeOrg:
		orgID, err := s.repo.GetPrimaryOrgID(ctx, principalID)
		if err != nil {
			return nil, err
		}
		if orgID == "" {
			return []string{}, nil
		}
		return []string{orgID}, nil
	case domain.DataScopeOrgSubtree:
		orgID, err := s.repo.GetPrimaryOrgID(ctx, principalID)
		if err != nil {
			return nil, err
		}
		if orgID == "" {
			return []string{}, nil
		}
		return s.repo.ListOrgSubtreeIDs(ctx, orgID)
	default:
		return nil, nil
	}
}

// HasGrantsForResource 报告主体是否在该资源上配置了任何授权。
// 用于区分“未配置权限的兼容模式”和“已配置后默认拒绝”。
func (s *Service) HasGrantsForResource(ctx context.Context, principalID, resourceID string) (bool, error) {
	roleIDs, err := s.repo.ListRoleIDsByPrincipal(ctx, principalID)
	if err != nil {
		return false, err
	}
	if len(roleIDs) == 0 {
		return false, nil
	}
	grants, err := s.repo.ListGrantsByRolesAndResource(ctx, roleIDs, resourceID)
	if err != nil {
		return false, err
	}
	return len(grants) > 0, nil
}
