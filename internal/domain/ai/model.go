// Package ai 定义受控 AI 动作、模型调用契约与审计模型。
package ai

import (
	"errors"
	"time"
)

// DataClassification 是 AI 动作可处理的数据等级。
type DataClassification string

// 数据等级取值；默认 internal。
const (
	DataClassPublic    DataClassification = "public"
	DataClassInternal  DataClassification = "internal"
	DataClassSensitive DataClassification = "sensitive"
)

// Valid 报告数据等级是否合法。
func (d DataClassification) Valid() bool {
	switch d {
	case DataClassPublic, DataClassInternal, DataClassSensitive:
		return true
	}
	return false
}

// InvocationStatus 是一次 AI 调用的终态。
type InvocationStatus string

// 调用状态取值。
const (
	StatusSucceeded InvocationStatus = "succeeded"
	StatusFailed    InvocationStatus = "failed"
	StatusDegraded  InvocationStatus = "degraded"
	StatusDenied    InvocationStatus = "denied"
)

// 常见错误。
var (
	// ErrNotFound 表示 AI 动作不存在。
	ErrNotFound = errors.New("ai action not found")
	// ErrAlreadyExists 表示 AI 动作名称冲突。
	ErrAlreadyExists = errors.New("ai action already exists")
	// ErrInvalidInput 表示注册参数或调用输入不合法。
	ErrInvalidInput = errors.New("invalid ai action input")
	// ErrDisabled 表示 AI 动作已停用。
	ErrDisabled = errors.New("ai action disabled")
	// ErrForbidden 表示主体无权调用该 AI 动作。
	ErrForbidden = errors.New("ai action forbidden")
	// ErrQuotaExceeded 表示动作在一个时间窗内的调用次数超限。
	ErrQuotaExceeded = errors.New("ai quota exceeded")
	// ErrConfirmationRequired 表示高风险动作缺少人工确认。
	ErrConfirmationRequired = errors.New("ai action requires confirmation")
	// ErrIdempotencyConflict 表示同一幂等键已有进行中的调用。
	ErrIdempotencyConflict = errors.New("ai invocation idempotency conflict")
	// ErrOutputInvalid 表示模型输出不符合约定的输出 Schema。
	ErrOutputInvalid = errors.New("ai output schema validation failed")
	// ErrInvocationNotFound 表示调用记录不存在。
	ErrInvocationNotFound = errors.New("ai invocation not found")
)

// Definition 是一个已注册的受控 AI 动作契约。
//
// 它声明输入输出 Schema、模型能力路由、Prompt 版本、权限与
// 数据等级、超时/重试/配额以及降级策略，调用方不能临时覆盖。
type Definition struct {
	ID                   string             `json:"id"`
	Name                 string             `json:"name"`
	Description          string             `json:"description"`
	PackageID            string             `json:"packageId,omitempty"`
	PromptVersion        string             `json:"promptVersion"`
	PromptTemplate       string             `json:"promptTemplate"`
	Capability           string             `json:"capability"`
	InputSchema          map[string]any     `json:"inputSchema"`
	OutputSchema         map[string]any     `json:"outputSchema"`
	Tools                []string           `json:"tools"`
	Permission           string             `json:"permission"`
	ResourceID           string             `json:"resourceId,omitempty"`
	DataClassification   DataClassification `json:"dataClassification"`
	RequiresConfirmation bool               `json:"requiresConfirmation"`
	MaxContextTokens     int                `json:"maxContextTokens"`
	TimeoutMillis        int                `json:"timeoutMillis"`
	MaxRetries           int                `json:"maxRetries"`
	QuotaPerMinute       int                `json:"quotaPerMinute"`
	Fallback             string             `json:"fallback"`
	Enabled              bool               `json:"enabled"`
	CreatedAt            time.Time          `json:"createdAt"`
	UpdatedAt            time.Time          `json:"updatedAt"`
}

// Invocation 记录一次 AI 调用及其审计元数据。
//
// 原始 Prompt 与输入不落库，只保存 SHA-256 摘要、Token 数和
// 已通过 Schema 校验的结构化输出，避免审计表成为敏感数据副本。
type Invocation struct {
	ID             string           `json:"id"`
	ActionID       string           `json:"actionId"`
	ActionName     string           `json:"actionName"`
	PrincipalID    string           `json:"principalId"`
	IdempotencyKey string           `json:"idempotencyKey,omitempty"`
	Provider       string           `json:"provider,omitempty"`
	Model          string           `json:"model,omitempty"`
	PromptVersion  string           `json:"promptVersion"`
	InputHash      string           `json:"inputHash"`
	Output         map[string]any   `json:"output,omitempty"`
	Citations      []string         `json:"citations,omitempty"`
	Status         InvocationStatus `json:"status"`
	Degraded       bool             `json:"degraded"`
	Error          string           `json:"error,omitempty"`
	LatencyMillis  int              `json:"latencyMillis"`
	InputTokens    int              `json:"inputTokens"`
	OutputTokens   int              `json:"outputTokens"`
	CreatedAt      time.Time        `json:"createdAt"`
}
