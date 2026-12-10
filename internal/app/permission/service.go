// Package permission provides the permission application service.
package permission

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"metaweave/internal/domain/audit"
	domain "metaweave/internal/domain/permission"
	"metaweave/internal/platform/dbtx"
	"metaweave/internal/platform/id"
)

// Common errors.
var (
	ErrNotFound     = errors.New("permission object not found")
	ErrInvalidInput = errors.New("invalid permission input")
)

// AuditWriter records permission changes.
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// Service orchestrates authorization operations.
type Service struct {
	repo    domain.Repository
	audit   AuditWriter
	now     func() time.Time
	runInTx func(ctx context.Context, fn func(context.Context) error) error
}

// Option customizes a permission service.
type Option func(*Service)

// WithAudit records permission changes to the given audit writer.
func WithAudit(w AuditWriter) Option {
	return func(s *Service) { s.audit = w }
}

// NewService creates a permission service.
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

// CreatePrincipal creates a new principal.
func (s *Service) CreatePrincipal(ctx context.Context, p domain.Principal) (*domain.Principal, error) {
	if strings.TrimSpace(p.Name) == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	p.ID = id.New()
	p.CreatedAt = s.now()
	p.UpdatedAt = p.CreatedAt
	if err := s.repo.CreatePrincipal(ctx, &p); err != nil {
		return nil, err
	}
	s.writeAudit(ctx, "permission.create_principal", audit.ResourceKindPrincipal, p.ID, "", map[string]any{"name": p.Name})
	return &p, nil
}

// CreateRole creates a new role.
func (s *Service) CreateRole(ctx context.Context, r domain.Role) (*domain.Role, error) {
	if strings.TrimSpace(r.Name) == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	r.ID = id.New()
	r.CreatedAt = s.now()
	r.UpdatedAt = r.CreatedAt
	if err := s.repo.CreateRole(ctx, &r); err != nil {
		return nil, err
	}
	s.writeAudit(ctx, "permission.create_role", audit.ResourceKindRole, r.ID, "", map[string]any{"name": r.Name})
	return &r, nil
}

// AssignRole assigns a role to a principal.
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
	if err := s.repo.AssignRole(ctx, &a); err != nil {
		return err
	}
	s.writeAudit(ctx, "permission.assign_role", audit.ResourceKindRole, roleID, actor,
		map[string]any{"principalId": principalID, "roleId": roleID})
	return nil
}

// CreateGrant creates a permission grant.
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
	if err := s.repo.CreateGrant(ctx, &g); err != nil {
		return nil, err
	}
	s.writeAudit(ctx, "permission.create_grant", audit.ResourceKindGrant, g.ID, actor,
		map[string]any{"roleId": g.RoleID, "resourceId": g.ResourceID, "action": g.Action, "effect": g.Effect})
	return &g, nil
}

// Decide returns an authorization decision for a principal performing an action on a resource.
// writeAudit records a best-effort permission change. Audit failures are
// logged by the audit service and never abort the operation.
func (s *Service) writeAudit(ctx context.Context, action, kind, resourceID, principalID string, after map[string]any) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Write(ctx, audit.Record{
		Timestamp:    s.now(),
		PrincipalID:  principalID,
		Action:       action,
		ResourceKind: kind,
		ResourceID:   resourceID,
		Effect:       audit.EffectAllow,
		After:        after,
	})
}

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
