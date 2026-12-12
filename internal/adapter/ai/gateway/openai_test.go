package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
)

func TestOpenAIProviderParsesStructuredOutput(t *testing.T) {
	var received chatRequest
	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		authorization = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = w.Write([]byte(`{
			"model": "qwen2.5-7b",
			"choices": [{"message": {"role": "assistant", "content": "{\"category\":\"repair\",\"confidence\":0.9}"}}],
			"usage": {"prompt_tokens": 12, "completion_tokens": 8}
		}`))
	}))
	defer server.Close()

	provider := newOpenAIProvider("local", server.URL+"/v1", "secret", 5*time.Second)
	response, err := provider.Complete(context.Background(), domainai.CompletionRequest{
		Capability: "text.classify",
		System:     "你是工单分类助手",
		Messages:   []domainai.Message{{Role: "user", Content: `{"title":"打印机故障"}`}},
		Model:      "qwen2.5-7b",
		ExpectJSON: true,
		MaxTokens:  256,
	})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if response.JSON["category"] != "repair" || response.Model != "qwen2.5-7b" {
		t.Fatalf("unexpected response: %+v", response)
	}
	if response.InputTokens != 12 || response.OutputTokens != 8 {
		t.Fatalf("unexpected usage: %+v", response)
	}
	if authorization != "Bearer secret" {
		t.Fatalf("unexpected authorization header: %q", authorization)
	}
	if received.ResponseFormat == nil || received.ResponseFormat.Type != "json_object" {
		t.Fatalf("expected json response format, got %+v", received.ResponseFormat)
	}
	if len(received.Messages) != 2 || received.Messages[0].Role != "system" {
		t.Fatalf("expected system and user messages, got %+v", received.Messages)
	}
}

func TestOpenAIProviderClassifiesStatusCodes(t *testing.T) {
	cases := []struct {
		status    int
		kind      error
		retryable bool
	}{
		{status: http.StatusTooManyRequests, kind: domainai.ErrRateLimited, retryable: true},
		{status: http.StatusBadGateway, kind: domainai.ErrUnavailable, retryable: true},
		{status: http.StatusBadRequest, kind: domainai.ErrUnavailable, retryable: false},
	}
	for _, testCase := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(testCase.status)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
		}))
		provider := newOpenAIProvider("local", server.URL, "", 2*time.Second)
		_, err := provider.Complete(context.Background(), domainai.CompletionRequest{
			Capability: "text.classify",
			Messages:   []domainai.Message{{Role: "user", Content: "hi"}},
		})
		server.Close()

		var providerError *ProviderError
		if !errors.As(err, &providerError) {
			t.Fatalf("status %d: expected provider error, got %v", testCase.status, err)
		}
		if !errors.Is(providerError.Kind, testCase.kind) || providerError.Retryable != testCase.retryable {
			t.Fatalf("status %d: unexpected classification %+v", testCase.status, providerError)
		}
	}
}

func TestOpenAIProviderRejectsNonJSONStructuredOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"抱歉，我无法回答"}}]}`))
	}))
	defer server.Close()

	provider := newOpenAIProvider("local", server.URL, "", 2*time.Second)
	_, err := provider.Complete(context.Background(), domainai.CompletionRequest{
		Capability: "text.classify",
		Messages:   []domainai.Message{{Role: "user", Content: "hi"}},
		ExpectJSON: true,
	})
	var providerError *ProviderError
	if !errors.As(err, &providerError) || !errors.Is(providerError.Kind, domainai.ErrInvalidResponse) {
		t.Fatalf("expected invalid response, got %v", err)
	}
}
