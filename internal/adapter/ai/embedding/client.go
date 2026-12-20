// Package embedding 提供 OpenAI 兼容的向量化客户端。
package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HTTPError 表示提供方返回了非 2xx 响应。Body 是截断后的响应体，
// 仅用于旧单提供方路径的诊断；分级路由不会把它透传到对外错误中。
type HTTPError struct {
	StatusCode int
	RetryAfter time.Duration
	Body       string
}

// Error 保持与旧版错误文本一致。
func (e *HTTPError) Error() string {
	return fmt.Sprintf("embedding provider returned %d: %s", e.StatusCode, e.Body)
}

// Err... 是客户端可分类错误，供路由决定是否重试或回退。
var (
	ErrResponseDecode        = errors.New("embedding response cannot be decoded")
	ErrVectorCountMismatch   = errors.New("embedding vector count mismatch")
	ErrVectorIndexOutOfRange = errors.New("embedding vector index out of range")
	ErrDimensionMismatch     = errors.New("embedding dimension mismatch")
	ErrVectorMissing         = errors.New("embedding vector missing")
)

// sentinelError 在保持旧错误文本的同时支持 errors.Is 分类。
type sentinelError struct {
	message string
	kind    error
}

func (e *sentinelError) Error() string { return e.message }
func (e *sentinelError) Unwrap() error { return e.kind }

func classifiedError(kind error, format string, args ...any) error {
	return &sentinelError{message: fmt.Sprintf(format, args...), kind: kind}
}

// Client 调用 OpenAI 兼容的 /embeddings 接口。
type Client struct {
	baseURL string
	apiKey  string
	model   string
	dim     int
	http    *http.Client
}

// NewClient 创建向量化客户端。dim 必须与模型输出维度一致。
func NewClient(baseURL, apiKey, model string, dim int, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		model:   model,
		dim:     dim,
		http:    httpClient,
	}
}

// Dimension 返回配置的向量维度。
func (c *Client) Dimension() int { return c.dim }

// Model 返回模型标识，供索引元数据与审计使用。
func (c *Client) Model() string { return c.model }

type embedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embedResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

// Embed 分批向量化文本，保持输入顺序。
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += 32 {
		end := start + 32
		if end > len(texts) {
			end = len(texts)
		}
		vectors, err := c.embedBatch(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, vectors...)
	}
	return out, nil
}

func (c *Client) embedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	body, err := json.Marshal(embedRequest{Model: c.model, Input: texts})
	if err != nil {
		return nil, fmt.Errorf("encode embedding request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build embedding request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call embedding provider: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		var retryAfter time.Duration
		if seconds, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && seconds > 0 {
			retryAfter = time.Duration(seconds) * time.Second
		}
		return nil, &HTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: retryAfter,
			Body:       strings.TrimSpace(string(raw)),
		}
	}
	var decoded embedResponse
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		return nil, classifiedError(ErrResponseDecode, "decode embedding response: %v", err)
	}
	if len(decoded.Data) != len(texts) {
		return nil, classifiedError(ErrVectorCountMismatch, "embedding response has %d vectors for %d inputs", len(decoded.Data), len(texts))
	}
	vectors := make([][]float32, len(texts))
	for _, item := range decoded.Data {
		if item.Index < 0 || item.Index >= len(texts) {
			return nil, classifiedError(ErrVectorIndexOutOfRange, "embedding response index %d out of range", item.Index)
		}
		if len(item.Embedding) != c.dim {
			return nil, classifiedError(ErrDimensionMismatch, "embedding dimension %d does not match configured %d", len(item.Embedding), c.dim)
		}
		vectors[item.Index] = item.Embedding
	}
	for i, v := range vectors {
		if v == nil {
			return nil, classifiedError(ErrVectorMissing, "embedding response missing vector at index %d", i)
		}
	}
	return vectors, nil
}
