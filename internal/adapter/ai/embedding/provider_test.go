package embedding

import (
	"context"
	"testing"
	"time"
)

type stubEmbedder struct{ dim int }

func (s stubEmbedder) Embed(context.Context, []string) ([][]float32, error) { return nil, nil }
func (s stubEmbedder) Dimension() int                                       { return s.dim }
func (s stubEmbedder) Model() string                                        { return "stub" }

func TestNewDefaultsToOpenAICompatibleProvider(t *testing.T) {
	embedder, err := New(Config{BaseURL: "https://example.com/v1", Model: "bge-m3", Dim: 1024, Timeout: time.Second})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if embedder.Dimension() != 1024 || embedder.Model() != "bge-m3" {
		t.Fatalf("unexpected embedder: %d %s", embedder.Dimension(), embedder.Model())
	}
}

func TestNewRejectsUnknownProvider(t *testing.T) {
	if _, err := New(Config{Provider: "not-registered", BaseURL: "https://example.com/v1", Model: "m", Dim: 8}); err == nil {
		t.Fatal("expected unknown provider error")
	}
}

func TestRegisteredProviderIsSelectable(t *testing.T) {
	Register("test-stub", func(Config) (Embedder, error) { return stubEmbedder{dim: 7}, nil })
	got, err := New(Config{Provider: "test-stub", BaseURL: "https://example.com/v1", Model: "m", Dim: 7})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if got.Dimension() != 7 {
		t.Fatalf("unexpected dimension: %d", got.Dimension())
	}
}
