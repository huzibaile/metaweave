package ai

import (
	"context"
	"errors"
)

// 模型网关错误。
var (
	// ErrNoRoute 表示没有为某能力配置可用的模型路由。
	ErrNoRoute = errors.New("no model route configured")
	// ErrUnavailable 表示模型服务不可用。
	ErrUnavailable = errors.New("model provider unavailable")
	// ErrTimeout 表示模型调用超时。
	ErrTimeout = errors.New("model invocation timed out")
	// ErrRateLimited 表示模型服务侧限流。
	ErrRateLimited = errors.New("model provider rate limited")
	// ErrInvalidResponse 表示模型返回内容无法解析为约定结构。
	ErrInvalidResponse = errors.New("invalid model response")
	// ErrClassificationDenied 表示没有允许该数据等级的模型路由。
	ErrClassificationDenied = errors.New("no model provider allowed for data classification")
)

// Message 是模型对话中的一条消息。
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CompletionRequest 是一次模型调用的受控参数。
type CompletionRequest struct {
	// Capability 是逻辑模型能力，例如 text.classify。
	Capability string
	// DataClass 是本次调用的数据等级，由 AI 动作声明。
	DataClass DataClassification
	// System 是受控的系统提示，由动作模板生成。
	System string
	// Messages 是用户消息序列。
	Messages []Message
	// MaxTokens 限制输出 Token 数。
	MaxTokens int
	// Temperature 是采样温度。
	Temperature float64
	// ExpectJSON 要求模型按 JSON 对象返回。
	ExpectJSON bool
	// Model 由网关按路由填写，调用方不设置。
	Model string
}

// CompletionResponse 是模型返回的结构化结果。
type CompletionResponse struct {
	Text         string
	JSON         map[string]any
	Provider     string
	Model        string
	InputTokens  int
	OutputTokens int
}

// Completer 是模型网关的最小接口。
type Completer interface {
	// Complete 按能力与数据等级路由并完成一次模型调用。
	Complete(ctx context.Context, request CompletionRequest) (CompletionResponse, error)
	// Enabled 报告是否存在可用模型路由。
	Enabled() bool
}
