// Package permission 定义核心授权领域模型。
package permission

import "time"

// PrincipalKind 标识主体类型。
type PrincipalKind string

// 主体类型。
const (
	PrincipalKindUser           PrincipalKind = "user"
	PrincipalKindServiceAccount PrincipalKind = "service_account"
)

// Effect 是授权的结果。
type Effect string

// 效果值。
const (
	EffectAllow Effect = "allow"
	EffectDeny  Effect = "deny"
)

// Principal 是一个安全主体（用户或服务账户）。
type Principal struct {
	ID        string
	Kind      PrincipalKind
	Name      string
	Email     string
	Active    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Role 是命名的权限集合。
type Role struct {
	ID          string
	Name        string
	Description string
	System      bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// RoleAssignment 将主体关联到角色。
type RoleAssignment struct {
	ID          string
	PrincipalID string
	RoleID      string
	CreatedAt   time.Time
	CreatedBy   string
}

// Grant 授予或拒绝在资源上执行某操作的权限。
type Grant struct {
	ID         string
	RoleID     string
	ResourceID string
	Action     string
	Effect     Effect
	CreatedAt  time.Time
	CreatedBy  string
}

// DataScopePolicy 定义可附加到授权的命名数据范围。
type DataScopePolicy struct {
	ID          string
	Name        string
	Description string
	Expression  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Decision 是授权检查的结果。
type Decision struct {
	Allowed           bool
	Effect            Effect
	ResourceID        string
	Action            string
	DataScopePolicyID string
	Reason            string
}
