package permission

import "context"

// Repository provides persistence for permission objects.
type Repository interface {
	CreatePrincipal(ctx context.Context, p *Principal) error
	GetPrincipal(ctx context.Context, id string) (*Principal, error)

	CreateRole(ctx context.Context, r *Role) error
	GetRole(ctx context.Context, id string) (*Role, error)
	GetRoleByName(ctx context.Context, name string) (*Role, error)
	UpdateRole(ctx context.Context, r *Role) error

	AssignRole(ctx context.Context, a *RoleAssignment) error
	ListRoleIDsByPrincipal(ctx context.Context, principalID string) ([]string, error)

	CreateGrant(ctx context.Context, g *Grant) error
	ListGrantsByRolesAndResource(ctx context.Context, roleIDs []string, resourceID string) ([]Grant, error)

	CreateDataScopePolicy(ctx context.Context, p *DataScopePolicy) error
	GetDataScopePolicy(ctx context.Context, id string) (*DataScopePolicy, error)
}
