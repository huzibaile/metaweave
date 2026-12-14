// Package audit 定义核心审计领域模型。
package audit

import "time"

// Severity 对审计记录进行分类。
type Severity string

// 严重级别值，按从提示到严重排序。
const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityError    Severity = "error"
	SeverityCritical Severity = "critical"
)

// Effect 值对被审计操作的结果进行分类。
const (
	EffectAllow   = "allow"
	EffectDeny    = "deny"
	EffectError   = "error"
	EffectTimeout = "timeout"
)

// ResourceKind 值标识被审计的聚合。
const (
	ResourceKindDocument  = "mw_document"
	ResourceKindPackage   = "mw_package"
	ResourceKindResource  = "mw_resource"
	ResourceKindField     = "mw_field"
	ResourceKindAction    = "action"
	ResourceKindWorkflow  = "mw_workflow"
	ResourceKindPrincipal = "mw_principal"
	ResourceKindRole      = "mw_role"
	ResourceKindGrant     = "mw_grant"
	ResourceKindAIAction  = "mw_ai_action"
)

// Record 是一条针对管理操作、不可变的审计日志条目。
type Record struct {
	ID           string
	Timestamp    time.Time
	PrincipalID  string
	Action       string
	ResourceKind string
	ResourceID   string
	Effect       string
	Before       map[string]any
	After        map[string]any
	RequestID    string
	IP           string
	Severity     Severity
	Outcome      string
	Message      string
}
