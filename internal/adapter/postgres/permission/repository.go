// Package permission provides the PostgreSQL implementation of the permission repository.
package permission

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "metaweave/internal/domain/permission"
	"metaweave/internal/platform/dbtx"
)

// Repository is a PostgreSQL-backed permission repository.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository creates a permission repository backed by a pgx pool.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

var _ domain.Repository = (*Repository)(nil)

// RunInTx runs fn inside a database transaction.
func (r *Repository) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTx(ctx, r.pool, fn)
}

// CreatePrincipal inserts a principal.
func (r *Repository) CreatePrincipal(ctx context.Context, p *domain.Principal) error {
	query := `INSERT INTO mw_principal (id, kind, name, email, active, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, p.ID, p.Kind, p.Name, p.Email, p.Active, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("create principal: %w", err)
	}
	return nil
}

// GetPrincipal loads a principal by ID.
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

// CreateRole inserts a role.
func (r *Repository) CreateRole(ctx context.Context, role *domain.Role) error {
	query := `INSERT INTO mw_role (id, name, description, system, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, role.ID, role.Name, role.Description, role.System, role.CreatedAt, role.UpdatedAt)
	if err != nil {
		return fmt.Errorf("create role: %w", err)
	}
	return nil
}

// GetRole loads a role by ID.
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

// GetRoleByName loads a role by its globally unique name.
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

// UpdateRole updates a role's name and description.
func (r *Repository) UpdateRole(ctx context.Context, role *domain.Role) error {
	query := `UPDATE mw_role SET name = $2, description = $3, updated_at = $4 WHERE id = $1`
	if _, err := dbtx.From(ctx, r.pool).Exec(ctx, query, role.ID, role.Name, role.Description, role.UpdatedAt); err != nil {
		return fmt.Errorf("update role: %w", err)
	}
	return nil
}

// AssignRole records a role assignment; repeating the same assignment is a no-op.
func (r *Repository) AssignRole(ctx context.Context, a *domain.RoleAssignment) error {
	query := `INSERT INTO mw_role_assignment (id, principal_id, role_id, created_at, created_by) VALUES ($1, $2, $3, $4, $5)
			  ON CONFLICT (principal_id, role_id) DO NOTHING`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, a.ID, a.PrincipalID, a.RoleID, a.CreatedAt, a.CreatedBy)
	if err != nil {
		return fmt.Errorf("assign role: %w", err)
	}
	return nil
}

// ListRoleIDsByPrincipal returns the role IDs assigned to a principal.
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

// CreateGrant upserts a grant for (role, resource, action). The returned ID in
// g is the stored row ID, which differs from the proposed one on conflict.
// CreateGrant upserts the grant for (role, resource, action) and stores its actual row ID.
func (r *Repository) CreateGrant(ctx context.Context, g *domain.Grant) error {
	query := `INSERT INTO mw_grant (id, role_id, resource_id, action, effect, created_at, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7)
			  ON CONFLICT (role_id, resource_id, action) DO UPDATE SET
			      effect = EXCLUDED.effect,
			      created_at = EXCLUDED.created_at,
			      created_by = EXCLUDED.created_by
			  RETURNING id`
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx, query, g.ID, g.RoleID, g.ResourceID, g.Action, g.Effect, g.CreatedAt, g.CreatedBy).Scan(&g.ID); err != nil {
		return fmt.Errorf("create grant: %w", err)
	}
	return nil
}

// ListGrantsByRolesAndResource returns the grants granted to any of the roles on one resource.
func (r *Repository) ListGrantsByRolesAndResource(ctx context.Context, roleIDs []string, resourceID string) ([]domain.Grant, error) {
	if len(roleIDs) == 0 {
		return nil, nil
	}
	query := `SELECT id, role_id, resource_id, action, effect, created_at, created_by FROM mw_grant
			  WHERE role_id = ANY($1) AND resource_id = $2`
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, roleIDs, resourceID)
	if err != nil {
		return nil, fmt.Errorf("list grants: %w", err)
	}
	defer rows.Close()
	var grants []domain.Grant
	for rows.Next() {
		g := domain.Grant{}
		if err := rows.Scan(&g.ID, &g.RoleID, &g.ResourceID, &g.Action, &g.Effect, &g.CreatedAt, &g.CreatedBy); err != nil {
			return nil, fmt.Errorf("scan grant: %w", err)
		}
		grants = append(grants, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate grants: %w", err)
	}
	return grants, nil
}

// CreateDataScopePolicy inserts a data scope policy.
func (r *Repository) CreateDataScopePolicy(ctx context.Context, p *domain.DataScopePolicy) error {
	query := `INSERT INTO mw_data_scope_policy (id, name, description, expression, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, query, p.ID, p.Name, p.Description, p.Expression, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("create data scope policy: %w", err)
	}
	return nil
}

// GetDataScopePolicy loads a data scope policy by ID.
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
