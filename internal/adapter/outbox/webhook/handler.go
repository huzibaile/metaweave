// Package webhook 把 outbox 事件投递到外部 HTTP 端点。
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/action"
)

const (
	// HeaderSignature 携带 HMAC-SHA256 签名：v1=<hex>。
	HeaderSignature = "X-Metaweave-Signature"
	// HeaderTimestamp 携带 Unix 秒时间戳，参与签名。
	HeaderTimestamp = "X-Metaweave-Timestamp"
	// HeaderEvent 携带事件类型，便于路由。
	HeaderEvent = "X-Metaweave-Event"
	// HeaderEventID 携带事件 ID，便于消费方去重。
	HeaderEventID = "X-Metaweave-Event-ID"

	defaultTimeout = 10 * time.Second
	maxErrorBody   = 4 << 10
)

// Envelope 是投递到外部端点的稳定载荷。
type Envelope struct {
	ID            string         `json:"id"`
	EventType     string         `json:"eventType"`
	AggregateType string         `json:"aggregateType"`
	AggregateID   string         `json:"aggregateId"`
	Payload       map[string]any `json:"payload,omitempty"`
	OccurredAt    time.Time      `json:"occurredAt"`
}

// Handler 实现 action.EventHandler，把事件 POST 到配置的 URL。
// 它不做内部重试：重试、退避与死信由 outbox 中继统一负责，
// 保证至少一次投递与失败隔离。
type Handler struct {
	url     string
	secret  []byte
	client  *http.Client
	timeout time.Duration
	now     func() time.Time
}

// Option 定制 Handler。
type Option func(*Handler)

// WithTimeout 覆盖单次投递超时。
func WithTimeout(timeout time.Duration) Option {
	return func(h *Handler) {
		if timeout > 0 {
			h.timeout = timeout
			h.client.Timeout = timeout
		}
	}
}

// WithHTTPClient 注入自定义客户端，主要用于测试或代理配置。
func WithHTTPClient(client *http.Client) Option {
	return func(h *Handler) {
		if client != nil {
			h.client = client
		}
	}
}

// New 创建一个 Webhook 投递器。secret 用于 HMAC-SHA256 签名，必须非空。
func New(url, secret string, opts ...Option) *Handler {
	h := &Handler{
		url:     url,
		secret:  []byte(secret),
		client:  &http.Client{Timeout: defaultTimeout},
		timeout: defaultTimeout,
		now:     time.Now,
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Handle 实现 action.EventHandler。非 2xx 响应视为投递失败，
// 由中继记录尝试次数并在超限后进入死信。
func (h *Handler) Handle(ctx context.Context, event domain.Event) error {
	body, err := json.Marshal(Envelope{
		ID:            event.ID,
		EventType:     event.EventType,
		AggregateType: event.AggregateType,
		AggregateID:   event.AggregateID,
		Payload:       event.Payload,
		OccurredAt:    event.OccurredAt,
	})
	if err != nil {
		return fmt.Errorf("encode webhook envelope: %w", err)
	}
	timestamp := strconv.FormatInt(h.now().UTC().Unix(), 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build webhook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderTimestamp, timestamp)
	req.Header.Set(HeaderSignature, Sign(h.secret, timestamp, body))
	req.Header.Set(HeaderEvent, event.EventType)
	req.Header.Set(HeaderEventID, event.ID)

	resp, err := h.client.Do(req)
	if err != nil {
		return fmt.Errorf("deliver webhook %s: %w", event.ID, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return fmt.Errorf("webhook %s returned %d: %s", event.ID, resp.StatusCode, bytes.TrimSpace(snippet))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// Sign 计算签名：HMAC-SHA256(secret, timestamp + "." + body)，输出 v1=<hex>。
func Sign(secret []byte, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}
