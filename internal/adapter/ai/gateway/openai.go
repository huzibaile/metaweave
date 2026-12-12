package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
)

// openAIProvider 调用 OpenAI 兼容的 Chat Completions 接口。
type openAIProvider struct {
	name    string
	baseURL string
	apiKey  string
	client  *http.Client
}

func newOpenAIProvider(name, baseURL, apiKey string, timeout time.Duration) *openAIProvider {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &openAIProvider{
		name:    name,
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		client:  &http.Client{Timeout: timeout + 5*time.Second},
	}
}

// Name 返回提供方名称。
func (p *openAIProvider) Name() string {
	return p.name
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []chatMessage   `json:"messages"`
	Temperature    float64         `json:"temperature,omitempty"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type responseFormat struct {
	Type string `json:"type"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// Complete 调用模型并解析结构化输出。
func (p *openAIProvider) Complete(ctx context.Context, request domainai.CompletionRequest) (domainai.CompletionResponse, error) {
	messages := make([]chatMessage, 0, len(request.Messages)+1)
	if strings.TrimSpace(request.System) != "" {
		messages = append(messages, chatMessage{Role: "system", Content: request.System})
	}
	for _, message := range request.Messages {
		messages = append(messages, chatMessage{Role: message.Role, Content: message.Content})
	}

	payload := chatRequest{
		Model:       request.Model,
		Messages:    messages,
		Temperature: request.Temperature,
		MaxTokens:   request.MaxTokens,
	}
	if request.ExpectJSON {
		payload.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return domainai.CompletionResponse{}, fmt.Errorf("序列化模型请求: %w", err)
	}

	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return domainai.CompletionResponse{}, fmt.Errorf("构造模型请求: %w", err)
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		httpRequest.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	httpResponse, err := p.client.Do(httpRequest)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return domainai.CompletionResponse{}, ctxErr
		}
		return domainai.CompletionResponse{}, &ProviderError{Kind: domainai.ErrUnavailable, Retryable: true, Err: err}
	}
	defer httpResponse.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(httpResponse.Body, 1<<20))
	if err != nil {
		return domainai.CompletionResponse{}, &ProviderError{Kind: domainai.ErrUnavailable, Retryable: true, Err: err}
	}
	if httpResponse.StatusCode == http.StatusTooManyRequests {
		return domainai.CompletionResponse{}, &ProviderError{Kind: domainai.ErrRateLimited, Retryable: true,
			Err: fmt.Errorf("status %d: %s", httpResponse.StatusCode, truncate(string(raw), 256))}
	}
	if httpResponse.StatusCode >= 500 {
		return domainai.CompletionResponse{}, &ProviderError{Kind: domainai.ErrUnavailable, Retryable: true,
			Err: fmt.Errorf("status %d: %s", httpResponse.StatusCode, truncate(string(raw), 256))}
	}
	if httpResponse.StatusCode < 200 || httpResponse.StatusCode >= 300 {
		return domainai.CompletionResponse{}, &ProviderError{Kind: domainai.ErrUnavailable, Retryable: false,
			Err: fmt.Errorf("status %d: %s", httpResponse.StatusCode, truncate(string(raw), 256))}
	}

	var decoded chatResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return domainai.CompletionResponse{}, &ProviderError{Kind: domainai.ErrInvalidResponse, Retryable: true, Err: err}
	}
	if len(decoded.Choices) == 0 {
		return domainai.CompletionResponse{}, &ProviderError{Kind: domainai.ErrInvalidResponse, Retryable: true,
			Err: fmt.Errorf("响应缺少 choices")}
	}
	content := decoded.Choices[0].Message.Content
	response := domainai.CompletionResponse{
		Text:         content,
		Provider:     p.name,
		Model:        decoded.Model,
		InputTokens:  decoded.Usage.PromptTokens,
		OutputTokens: decoded.Usage.CompletionTokens,
	}
	if response.Model == "" {
		response.Model = request.Model
	}
	if request.ExpectJSON {
		object, err := decodeJSONObject(content)
		if err != nil {
			return domainai.CompletionResponse{}, &ProviderError{Kind: domainai.ErrInvalidResponse, Retryable: true, Err: err}
		}
		response.JSON = object
	}
	return response, nil
}

// decodeJSONObject 从模型文本中提取 JSON 对象，容忍代码块围栏。
func decodeJSONObject(content string) (map[string]any, error) {
	trimmed := strings.TrimSpace(content)
	trimmed = strings.TrimPrefix(trimmed, "```json")
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(trimmed, "```")
	trimmed = strings.TrimSpace(trimmed)
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start < 0 || end < start {
		return nil, fmt.Errorf("模型输出不是 JSON 对象")
	}
	var object map[string]any
	if err := json.Unmarshal([]byte(trimmed[start:end+1]), &object); err != nil {
		return nil, fmt.Errorf("解析模型 JSON 输出: %w", err)
	}
	return object, nil
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "..."
}
