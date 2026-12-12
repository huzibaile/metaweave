// Package permissiontest 提供用于单元测试的内存版假权限仓储。
package permissiontest

import (
	"context"
	"fmt"

	domain "github.com/huzibaile/metaweave/internal/domain/permission"
)

// Repository 是假的权限仓储。
type Repository struct {
	Principals        map[string]*domain.Principal
	Roles             map[string]*domain.Role
	Assignments       map[string]*domain.RoleAssignment
	Grants            map[string]*domain.Grant
	DataScopePolicies map[string]*domain.DataScopePolicy
}

// NewRepository 返回一个新的假仓储。
func NewRepository() *Repository {
	return &Repository{
		Principals:        make(map[string]*domain.Principal),
		Roles:             make(map[string]*domain.Role),
		Assignments:       make(map[string]*domain.RoleAssignment),
		Grants:            make(map[string]*domain.Grant),
		DataScopePolicies: make(map[string]*domain.DataScopePolicy),
	}
}

// CreatePrincipal 存储 p。
func (r *Repository) CreatePrincipal(ctx context.Context, p *domain.Principal) error {
	if _, exists := r.Principals[p.ID]; exists {
		return fmt.Errorf("principal %q already exists", p.ID)
	}
	r.Principals[p.ID] = p
	return nil
}

// GetPrincipal 返回该 ID 的主体。
func (r *Repository) GetPrincipal(ctx context.Context, id string) (*domain.Principal, error) {
	if p, ok := r.Principals[id]; ok {
		return p, nil
	}
	return nil, nil
}

// CreateRole 存储 r。
func (r *Repository) CreateRole(ctx context.Context, role *domain.Role) error {
	if _, exists := r.Roles[role.ID]; exists {
		return fmt.Errorf("role %q already exists", role.ID)
	}
	r.Roles[role.ID] = role
	return nil
}

// GetRole 返回该 ID 的角色。
func (r *Repository) GetRole(ctx context.Context, id string) (*domain.Role, error) {
	if role, ok := r.Roles[id]; ok {
		return role, nil
	}
	return nil, nil
}

// GetRoleByName 返回该全局唯一名称的角色。
func (r *Repository) GetRoleByName(ctx context.Context, name string) (*domain.Role, error) {
	for _, role := range r.Roles {
		if role.Name == name {
			return role, nil
		}
	}
	return nil, nil
}

// UpdateRole 替换已存储的角色。
func (r *Repository) UpdateRole(ctx context.Context, role *domain.Role) error {
	if _, exists := r.Roles[role.ID]; !exists {
		return fmt.Errorf("role %q does not exist", role.ID)
	}
	r.Roles[role.ID] = role
	return nil
}

// AssignRole 存储该分配。
func (r *Repository) AssignRole(ctx context.Context, a *domain.RoleAssignment) error {
	r.Assignments[a.ID] = a
	return nil
}

// ListRoleIDsByPrincipal 返回该主体的角色 ID。
func (r *Repository) ListRoleIDsByPrincipal(ctx context.Context, principalID string) ([]string, error) {
	var ids []string
	for _, a := range r.Assignments {
		if a.PrincipalID == principalID {
			ids = append(ids, a.RoleID)
		}
	}
	return ids, nil
}

// CreateGrant 存储或替换授权。
func (r *Repository) CreateGrant(ctx context.Context, g *domain.Grant) error {
	key := g.RoleID + ":" + g.ResourceID + ":" + g.Action
	r.Grants[key] = g
	return nil
}

// ListGrantsByRolesAndResource 返回这些角色与资源对应的授权。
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

// CreateDataScopePolicy 存储该策略。
func (r *Repository) CreateDataScopePolicy(ctx context.Context, p *domain.DataScopePolicy) error {
	r.DataScopePolicies[p.ID] = p
	return nil
}

// GetDataScopePolicy 返回该 ID 的策略。
func (r *Repository) GetDataScopePolicy(ctx context.Context, id string) (*domain.DataScopePolicy, error) {
	if p, ok := r.DataScopePolicies[id]; ok {
		return p, nil
	}
	return nil, nil
}
