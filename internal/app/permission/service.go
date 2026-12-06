// Package permission provides the permission application service.
package permission

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	domain "metaweave/internal/domain/permission"
	"metaweave/internal/platform/id"
)

// Common errors.
var (
	ErrNotFound     = errors.New("permission object not found")
	ErrInvalidInput = errors.New("invalid permission input")
)

// Service orchestrates authorization operations.
type Service struct {
	repo domain.Repository
	now  func() time.Time
}

// NewService creates a permission service.
func NewService(repo domain.Repository) *Service {
	return &Service{
		repo: repo,
		now:  time.Now,
	}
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
	return s.repo.AssignRole(ctx, &a)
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
	return &g, nil
}

// Decide returns an authorization decision for a principal performing an action on a resource.
func (s *Service) Decide(ctx context.Context, principalID, resourceID, action string) (domain.Decision, error) {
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
