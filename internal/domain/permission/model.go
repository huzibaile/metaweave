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
	ID        string        `json:"id"`
	Kind      PrincipalKind `json:"kind"`
	Name      string        `json:"name"`
	Email     string        `json:"email"`
	Active    bool          `json:"active"`
	CreatedAt time.Time     `json:"createdAt"`
	UpdatedAt time.Time     `json:"updatedAt"`
}

// Role 是命名的权限集合。
type Role struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	System      bool      `json:"system"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// RoleAssignment 将主体关联到角色。
type RoleAssignment struct {
	ID          string
	PrincipalID string
	RoleID      string
	CreatedAt   time.Time
	CreatedBy   string
}

// DataScope 是授权附带的行级数据范围。
type DataScope string

// 数据范围取值；作用域从宽到窄依次为 all、org_subtree、org、self。
const (
	DataScopeAll        DataScope = "all"
	DataScopeSelf       DataScope = "self"
	DataScopeOrg        DataScope = "org"
	DataScopeOrgSubtree DataScope = "org_subtree"
)

// Grant 授予或拒绝在资源上执行某操作的权限。
type Grant struct {
	ID         string    `json:"id"`
	RoleID     string    `json:"roleId"`
	ResourceID string    `json:"resourceId"`
	Action     string    `json:"action"`
	Effect     Effect    `json:"effect"`
	DataScope  DataScope `json:"dataScope"`
	CreatedAt  time.Time `json:"createdAt"`
	CreatedBy  string    `json:"createdBy"`
}

// OrgUnit 是组织树节点。
type OrgUnit struct {
	ID        string    `json:"id"`
	ParentID  string    `json:"parentId"`
	Name      string    `json:"name"`
	Depth     int       `json:"depth"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// PrincipalOrg 是主体与组织单元的成员关系。
type PrincipalOrg struct {
	PrincipalID string    `json:"principalId"`
	OrgUnitID   string    `json:"orgUnitId"`
	Primary     bool      `json:"primary"`
	CreatedAt   time.Time `json:"createdAt"`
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
	Allowed           bool      `json:"allowed"`
	Effect            Effect    `json:"effect"`
	ResourceID        string    `json:"resourceId"`
	Action            string    `json:"action"`
	DataScopePolicyID string    `json:"dataScopePolicyId"`
	DataScope         DataScope `json:"dataScope"`
	ScopeOrgIDs       []string  `json:"scopeOrgIds"`
	Reason            string    `json:"reason"`
}
