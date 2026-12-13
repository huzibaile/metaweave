// Package permission 提供权限仓储的 PostgreSQL 实现。
package permission

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/permission"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

// Repository 是基于 PostgreSQL 的权限仓储。
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository 创建由 pgx 连接池支撑的权限仓储。
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

var _ domain.Repository = (*Repository)(nil)

// RunInTx 在数据库事务中运行 fn。
func (r *Repository) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTx(ctx, r.pool, fn)
}

// CreatePrincipal 插入一个主体。
func (r *Repository) CreatePrincipal(ctx context.Context, p *domain.Principal) error {
	query := `INSERT INTO mw_principal (id, kind, name, email, active, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, p.ID, p.Kind, p.Name, p.Email, p.Active, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("create principal: %w", err)
	}
	return nil
}

// GetPrincipal 按 ID 加载主体。
func (r *Repository) GetPrincipal(ctx context.Context, id string) (*domain.Principal, error) {
	query := `SELECT id, kind, name, email, active, created_at, updated_at FROM mw_principal WHERE id = $1`
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, id)
	p := &domain.Principal{}
	err := row.Scan(&p.ID, &p.Kind, &p.Name, &p.Email, &p.Active, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get principal: %w", err)
	}
	return p, nil
}

// CreateRole 插入一个角色。
func (r *Repository) CreateRole(ctx context.Context, role *domain.Role) error {
	query := `INSERT INTO mw_role (id, name, description, system, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, role.ID, role.Name, role.Description, role.System, role.CreatedAt, role.UpdatedAt)
	if err != nil {
		return fmt.Errorf("create role: %w", err)
	}
	return nil
}

// GetRole 按 ID 加载角色。
func (r *Repository) GetRole(ctx context.Context, id string) (*domain.Role, error) {
	query := `SELECT id, name, description, system, created_at, updated_at FROM mw_role WHERE id = $1`
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, id)
	role := &domain.Role{}
	err := row.Scan(&role.ID, &role.Name, &role.Description, &role.System, &role.CreatedAt, &role.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get role: %w", err)
	}
	return role, nil
}

// GetRoleByName 按全局唯一名称加载角色。
func (r *Repository) GetRoleByName(ctx context.Context, name string) (*domain.Role, error) {
	query := `SELECT id, name, description, system, created_at, updated_at FROM mw_role WHERE name = $1`
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, name)
	role := &domain.Role{}
	err := row.Scan(&role.ID, &role.Name, &role.Description, &role.System, &role.CreatedAt, &role.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get role by name: %w", err)
	}
	return role, nil
}

// UpdateRole 更新角色的名称和描述。
func (r *Repository) UpdateRole(ctx context.Context, role *domain.Role) error {
	query := `UPDATE mw_role SET name = $2, description = $3, updated_at = $4 WHERE id = $1`
	if _, err := dbtx.From(ctx, r.pool).Exec(ctx, query, role.ID, role.Name, role.Description, role.UpdatedAt); err != nil {
		return fmt.Errorf("update role: %w", err)
	}
	return nil
}

// AssignRole 记录一条角色分配；重复分配同一角色是空操作。
func (r *Repository) AssignRole(ctx context.Context, a *domain.RoleAssignment) error {
	query := `INSERT INTO mw_role_assignment (id, principal_id, role_id, created_at, created_by) VALUES ($1, $2, $3, $4, $5)
			  ON CONFLICT (principal_id, role_id) DO NOTHING`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, a.ID, a.PrincipalID, a.RoleID, a.CreatedAt, a.CreatedBy)
	if err != nil {
		return fmt.Errorf("assign role: %w", err)
	}
	return nil
}

// ListRoleIDsByPrincipal 返回分配给某个主体的角色 ID。
func (r *Repository) ListRoleIDsByPrincipal(ctx context.Context, principalID string) ([]string, error) {
	query := `SELECT role_id FROM mw_role_assignment WHERE principal_id = $1`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, principalID)
	if err != nil {
		return nil, fmt.Errorf("list role ids by principal: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan role id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate role ids: %w", err)
	}
	return ids, nil
}

// CreateGrant 为 (role, resource, action) 执行 upsert。g 中返回的 ID
// 是已存储行的 ID，冲突时与提议的 ID 不同。
// CreateGrant 为 (role, resource, action) 执行 upsert，并存储其实际行 ID。
func (r *Repository) CreateGrant(ctx context.Context, g *domain.Grant) error {
	if g.DataScope == "" {
		g.DataScope = domain.DataScopeAll
	}
	query := `INSERT INTO mw_grant (id, role_id, resource_id, action, effect, data_scope, created_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (role_id, resource_id, action) DO UPDATE SET
		    effect = EXCLUDED.effect,
		    data_scope = EXCLUDED.data_scope,
		    created_at = EXCLUDED.created_at,
		    created_by = EXCLUDED.created_by
		RETURNING id`
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx, query, g.ID, g.RoleID, g.ResourceID, g.Action, g.Effect, g.DataScope, g.CreatedAt, g.CreatedBy).Scan(&g.ID); err != nil {
		return fmt.Errorf("create grant: %w", err)
	}
	return nil
}

// ListGrantsByRolesAndResource 返回授予任一角色在单个资源上的授权。
func (r *Repository) ListGrantsByRolesAndResource(ctx context.Context, roleIDs []string, resourceID string) ([]domain.Grant, error) {
	if len(roleIDs) == 0 {
		return nil, nil
	}
	query := `SELECT id, role_id, resource_id, action, effect, data_scope, created_at, created_by FROM mw_grant
			  WHERE role_id = ANY($1) AND resource_id = $2`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, roleIDs, resourceID)
	if err != nil {
		return nil, fmt.Errorf("list grants: %w", err)
	}
	defer rows.Close()
	var grants []domain.Grant
	for rows.Next() {
		g := domain.Grant{}
		if err := rows.Scan(&g.ID, &g.RoleID, &g.ResourceID, &g.Action, &g.Effect, &g.DataScope, &g.CreatedAt, &g.CreatedBy); err != nil {
			return nil, fmt.Errorf("scan grant: %w", err)
		}
		grants = append(grants, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate grants: %w", err)
	}
	return grants, nil
}

// CreateDataScopePolicy 插入一条数据范围策略。
func (r *Repository) CreateDataScopePolicy(ctx context.Context, p *domain.DataScopePolicy) error {
	query := `INSERT INTO mw_data_scope_policy (id, name, description, expression, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, p.ID, p.Name, p.Description, p.Expression, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("create data scope policy: %w", err)
	}
	return nil
}

// GetDataScopePolicy 按 ID 加载数据范围策略。
func (r *Repository) GetDataScopePolicy(ctx context.Context, id string) (*domain.DataScopePolicy, error) {
	query := `SELECT id, name, description, expression, created_at, updated_at FROM mw_data_scope_policy WHERE id = $1`
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, id)
	p := &domain.DataScopePolicy{}
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Expression, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get data scope policy: %w", err)
	}
	return p, nil
}

// CreateOrgUnit 插入组织单元。
func (r *Repository) CreateOrgUnit(ctx context.Context, u *domain.OrgUnit) error {
	query := `INSERT INTO mw_org_unit (id, parent_id, name, depth, active, created_at, updated_at)
		VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, $6, $7)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, u.ID, u.ParentID, u.Name, u.Depth, u.Active, u.CreatedAt, u.UpdatedAt)
	if err != nil {
		return fmt.Errorf("create org unit: %w", err)
	}
	return nil
}

// GetOrgUnit 按 ID 加载组织单元。
func (r *Repository) GetOrgUnit(ctx context.Context, unitID string) (*domain.OrgUnit, error) {
	query := `SELECT id, COALESCE(parent_id::text, ''), name, depth, active, created_at, updated_at
		FROM mw_org_unit WHERE id = $1`
	u := &domain.OrgUnit{}
	err := dbtx.From(ctx, r.pool).QueryRow(ctx, query, unitID).
		Scan(&u.ID, &u.ParentID, &u.Name, &u.Depth, &u.Active, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get org unit: %w", err)
	}
	return u, nil
}

// ListOrgUnits 返回全部组织单元，按深度与名称排序。
func (r *Repository) ListOrgUnits(ctx context.Context) ([]domain.OrgUnit, error) {
	query := `SELECT id, COALESCE(parent_id::text, ''), name, depth, active, created_at, updated_at
		FROM mw_org_unit ORDER BY depth, name`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list org units: %w", err)
	}
	defer rows.Close()
	var units []domain.OrgUnit
	for rows.Next() {
		var u domain.OrgUnit
		if err := rows.Scan(&u.ID, &u.ParentID, &u.Name, &u.Depth, &u.Active, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan org unit: %w", err)
		}
		units = append(units, u)
	}
	return units, rows.Err()
}

// AssignPrincipalOrg 添加或更新主体组织成员关系。
func (r *Repository) AssignPrincipalOrg(ctx context.Context, m *domain.PrincipalOrg) error {
	query := `INSERT INTO mw_principal_org (principal_id, org_unit_id, is_primary, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (principal_id, org_unit_id) DO UPDATE SET is_primary = EXCLUDED.is_primary`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, m.PrincipalID, m.OrgUnitID, m.Primary, m.CreatedAt)
	if err != nil {
		return fmt.Errorf("assign principal org: %w", err)
	}
	return nil
}

// ClearPrimaryOrg 清除主体的主组织标记。
func (r *Repository) ClearPrimaryOrg(ctx context.Context, principalID string) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx,
		`UPDATE mw_principal_org SET is_primary = FALSE WHERE principal_id = $1 AND is_primary`, principalID)
	if err != nil {
		return fmt.Errorf("clear primary org: %w", err)
	}
	return nil
}

// ListPrincipalOrgs 返回主体的组织成员关系。
func (r *Repository) ListPrincipalOrgs(ctx context.Context, principalID string) ([]domain.PrincipalOrg, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`SELECT principal_id, org_unit_id, is_primary, created_at FROM mw_principal_org WHERE principal_id = $1 ORDER BY is_primary DESC, created_at`,
		principalID)
	if err != nil {
		return nil, fmt.Errorf("list principal orgs: %w", err)
	}
	defer rows.Close()
	var memberships []domain.PrincipalOrg
	for rows.Next() {
		var m domain.PrincipalOrg
		if err := rows.Scan(&m.PrincipalID, &m.OrgUnitID, &m.Primary, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan principal org: %w", err)
		}
		memberships = append(memberships, m)
	}
	return memberships, rows.Err()
}

// GetPrimaryOrgID 返回主体主组织 ID；不存在时返回空串。
func (r *Repository) GetPrimaryOrgID(ctx context.Context, principalID string) (string, error) {
	var orgID string
	err := dbtx.From(ctx, r.pool).QueryRow(ctx,
		`SELECT org_unit_id::text FROM mw_principal_org WHERE principal_id = $1 AND is_primary`,
		principalID).Scan(&orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get primary org: %w", err)
	}
	return orgID, nil
}

// ListOrgSubtreeIDs 返回根节点及其全部后代 ID。
func (r *Repository) ListOrgSubtreeIDs(ctx context.Context, rootID string) ([]string, error) {
	rows, err := dbtx.From(ctx, r.pool).Query(ctx,
		`WITH RECURSIVE subtree AS (
			SELECT id FROM mw_org_unit WHERE id = $1
			UNION ALL
			SELECT child.id FROM mw_org_unit child JOIN subtree parent ON child.parent_id = parent.id
		) SELECT id::text FROM subtree`, rootID)
	if err != nil {
		return nil, fmt.Errorf("list org subtree: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var orgID string
		if err := rows.Scan(&orgID); err != nil {
			return nil, fmt.Errorf("scan org subtree: %w", err)
		}
		ids = append(ids, orgID)
	}
	return ids, rows.Err()
}
