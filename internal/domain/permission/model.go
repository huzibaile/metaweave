// Package permission defines the core authorization domain model.
package permission

import "time"

// PrincipalKind identifies the type of principal.
type PrincipalKind string

// Principal kinds.
const (
	PrincipalKindUser           PrincipalKind = "user"
	PrincipalKindServiceAccount PrincipalKind = "service_account"
)

// Effect is the outcome of a grant.
type Effect string

// Effect values.
const (
	EffectAllow Effect = "allow"
	EffectDeny  Effect = "deny"
)

// Principal is a security principal (user or service account).
type Principal struct {
	ID        string
	Kind      PrincipalKind
	Name      string
	Email     string
	Active    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Role is a named collection of permissions.
type Role struct {
	ID          string
	Name        string
	Description string
	System      bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// RoleAssignment links a principal to a role.
type RoleAssignment struct {
	ID          string
	PrincipalID string
	RoleID      string
	CreatedAt   time.Time
	CreatedBy   string
}

// Grant gives or denies permission to perform an action on a resource.
type Grant struct {
	ID         string
	RoleID     string
	ResourceID string
	Action     string
	Effect     Effect
	CreatedAt  time.Time
	CreatedBy  string
}

// DataScopePolicy defines a named data scope that can be attached to a grant.
type DataScopePolicy struct {
	ID          string
	Name        string
	Description string
	Expression  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Decision is the result of an authorization check.
type Decision struct {
	Allowed           bool
	Effect            Effect
	ResourceID        string
	Action            string
	DataScopePolicyID string
	Reason            string
}
