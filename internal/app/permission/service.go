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
	}

	if allowed {
		return domain.Decision{
			Allowed:    true,
			Effect:     domain.EffectAllow,
			ResourceID: resourceID,
			Action:     action,
			Reason:     "granted",
		}, nil
	}
	return defaultDeny, nil
}
