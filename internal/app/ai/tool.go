package ai

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// ToolKnowledge 是内置的知识检索工具名。
	ToolKnowledge = "knowledge"
	// ToolDocumentLookup 是按权限读取单篇业务文档的只读工具名。
	ToolDocumentLookup = "document_lookup"
	// maxToolExecutions 限制单次模型调用前执行的工具数量，防止循环或
	// 通过大量工具放大外部调用；注册时也按该上限校验。
	maxToolExecutions = 2
	// maxToolOutputBytes 限制单个工具注入提示词的内容长度。
	maxToolOutputBytes = 8192
)

// ToolResult 是工具执行后注入模型上下文的结果。
type ToolResult struct {
	Text      string
	Citations []string
}

// Tool 是受控 AI 动作可声明的服务端工具。实现必须自行校验参数、
// 执行权限与资源限制，并尊重调用方传入的上下文截止时间。
type Tool interface {
	Name() string
	Execute(ctx context.Context, principalID string, args map[string]any) (ToolResult, error)
}

// Metrics 记录工具执行结果；为空时不采集。
type Metrics interface {
	Inc(name, help string, labels map[string]string)
}

// WithTool 注册一个可选工具。同名工具后注册者覆盖先注册者。
func WithTool(tool Tool) Option {
	return func(s *Service) {
		if tool == nil || strings.TrimSpace(tool.Name()) == "" {
			return
		}
		if s.tools == nil {
			s.tools = map[string]Tool{}
		}
		s.tools[tool.Name()] = tool
	}
}

// WithMetrics 注入指标记录器。
func WithMetrics(metrics Metrics) Option {
	return func(s *Service) {
		if metrics != nil {
			s.metrics = metrics
		}
	}
}

// toolResultText 截断超长工具输出，避免挤占模型上下文。
func toolResultText(text string) string {
	if len(text) <= maxToolOutputBytes {
		return text
	}
	cut := maxToolOutputBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "\n...(工具输出已截断)"
}

func toolArgsSummary(tool string) string {
	return fmt.Sprintf("tool=%s", tool)
}
