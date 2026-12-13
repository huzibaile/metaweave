package permission

import "context"

// Repository 为权限对象提供持久化。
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

	CreateOrgUnit(ctx context.Context, u *OrgUnit) error
	GetOrgUnit(ctx context.Context, id string) (*OrgUnit, error)
	ListOrgUnits(ctx context.Context) ([]OrgUnit, error)
	AssignPrincipalOrg(ctx context.Context, m *PrincipalOrg) error
	ListPrincipalOrgs(ctx context.Context, principalID string) ([]PrincipalOrg, error)
	GetPrimaryOrgID(ctx context.Context, principalID string) (string, error)
	ListOrgSubtreeIDs(ctx context.Context, rootID string) ([]string, error)

	CreateDataScopePolicy(ctx context.Context, p *DataScopePolicy) error
	GetDataScopePolicy(ctx context.Context, id string) (*DataScopePolicy, error)
}
