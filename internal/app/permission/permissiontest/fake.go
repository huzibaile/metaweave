// Package permissiontest provides an in-memory fake permission repository for unit tests.
package permissiontest

import (
	"context"
	"fmt"

	domain "metaweave/internal/domain/permission"
)

// Repository is a fake permission repository.
type Repository struct {
	Principals        map[string]*domain.Principal
	Roles             map[string]*domain.Role
	Assignments       map[string]*domain.RoleAssignment
	Grants            map[string]*domain.Grant
	DataScopePolicies map[string]*domain.DataScopePolicy
}

// NewRepository returns a new fake repository.
func NewRepository() *Repository {
	return &Repository{
		Principals:        make(map[string]*domain.Principal),
		Roles:             make(map[string]*domain.Role),
		Assignments:       make(map[string]*domain.RoleAssignment),
		Grants:            make(map[string]*domain.Grant),
		DataScopePolicies: make(map[string]*domain.DataScopePolicy),
	}
}

// CreatePrincipal stores p.
func (r *Repository) CreatePrincipal(ctx context.Context, p *domain.Principal) error {
	if _, exists := r.Principals[p.ID]; exists {
		return fmt.Errorf("principal %q already exists", p.ID)
	}
	r.Principals[p.ID] = p
	return nil
}

// GetPrincipal returns the principal with the ID.
func (r *Repository) GetPrincipal(ctx context.Context, id string) (*domain.Principal, error) {
	if p, ok := r.Principals[id]; ok {
		return p, nil
	}
	return nil, nil
}

// CreateRole stores r.
func (r *Repository) CreateRole(ctx context.Context, role *domain.Role) error {
	if _, exists := r.Roles[role.ID]; exists {
		return fmt.Errorf("role %q already exists", role.ID)
	}
	r.Roles[role.ID] = role
	return nil
}

// GetRole returns the role with the ID.
func (r *Repository) GetRole(ctx context.Context, id string) (*domain.Role, error) {
	if role, ok := r.Roles[id]; ok {
		return role, nil
	}
	return nil, nil
}

// GetRoleByName returns the role with the globally unique name.
func (r *Repository) GetRoleByName(ctx context.Context, name string) (*domain.Role, error) {
	for _, role := range r.Roles {
		if role.Name == name {
			return role, nil
		}
	}
	return nil, nil
}

// UpdateRole replaces a stored role.
func (r *Repository) UpdateRole(ctx context.Context, role *domain.Role) error {
	if _, exists := r.Roles[role.ID]; !exists {
		return fmt.Errorf("role %q does not exist", role.ID)
	}
	r.Roles[role.ID] = role
	return nil
}

// AssignRole stores the assignment.
func (r *Repository) AssignRole(ctx context.Context, a *domain.RoleAssignment) error {
	r.Assignments[a.ID] = a
	return nil
}

// ListRoleIDsByPrincipal returns the role IDs of the principal.
func (r *Repository) ListRoleIDsByPrincipal(ctx context.Context, principalID string) ([]string, error) {
	var ids []string
	for _, a := range r.Assignments {
		if a.PrincipalID == principalID {
			ids = append(ids, a.RoleID)
		}
	}
	return ids, nil
}

// CreateGrant stores or replaces the grant.
func (r *Repository) CreateGrant(ctx context.Context, g *domain.Grant) error {
	key := g.RoleID + ":" + g.ResourceID + ":" + g.Action
	r.Grants[key] = g
	return nil
}

// ListGrantsByRolesAndResource returns grants for the roles and resource.
func (r *Repository) ListGrantsByRolesAndResource(ctx context.Context, roleIDs []string, resourceID string) ([]domain.Grant, error) {
	var grants []domain.Grant
	for _, roleID := range roleIDs {
		for action, g := range r.Grants {
			_ = action
			if g.RoleID == roleID && g.ResourceID == resourceID {
				grants = append(grants, *g)
			}
		}
	}
	return grants, nil
}

// CreateDataScopePolicy stores the policy.
func (r *Repository) CreateDataScopePolicy(ctx context.Context, p *domain.DataScopePolicy) error {
	r.DataScopePolicies[p.ID] = p
	return nil
}

// GetDataScopePolicy returns the policy with the ID.
func (r *Repository) GetDataScopePolicy(ctx context.Context, id string) (*domain.DataScopePolicy, error) {
	if p, ok := r.DataScopePolicies[id]; ok {
		return p, nil
	}
	return nil, nil
}
