package knowledge

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/huzibaile/metaweave/internal/domain/document"
	"github.com/huzibaile/metaweave/internal/domain/permission"
)

type classCall struct {
	class string
	texts []string
}

// classifiedFakeEmbedder 同时实现旧 Embed 与可选 ClassifiedEmbedder，用于验证
// knowledge.Service 在配置了解析器时优先使用分级调用且不改动 RAG 逻辑。
type classifiedFakeEmbedder struct {
	fakeEmbedder
	calls    []classCall
	classErr error
}

func (e *classifiedFakeEmbedder) EmbedClass(_ context.Context, texts []string, class string) ([][]float32, error) {
	e.calls = append(e.calls, classCall{class: class, texts: append([]string(nil), texts...)})
	if e.classErr != nil {
		return nil, e.classErr
	}
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{float32(i + 1), 1}
	}
	return out, nil
}

func routingRecord() *document.Record {
	return &document.Record{
		ID:         "doc-routing",
		ResourceID: "res-routing",
		OrgUnitID:  "org-1",
		CreatedBy:  "alice",
		Data: map[string]any{
			"title": "分级索引",
			"body":  strings.Repeat("路由向量测试正文。", 120),
			"count": 1,
		},
	}
}

func TestIndexDocumentRoutesByResourceDataClass(t *testing.T) {
	store := &fakeStore{}
	embedder := &classifiedFakeEmbedder{fakeEmbedder: fakeEmbedder{err: errors.New("legacy Embed must not be called when a class is resolved")}}
	var resolvedResource string
	svc := NewService(store, embedder, &fakeAccess{decision: permission.Decision{Allowed: true}}, WithDataClassResolver(func(_ context.Context, resourceID string) string {
		resolvedResource = resourceID
		return "  Sensitive "
	}))
	if err := svc.IndexDocument(context.Background(), testTable(), routingRecord()); err != nil {
		t.Fatalf("index document: %v", err)
	}
	if resolvedResource != "res-routing" {
		t.Fatalf("resolver should receive the record resource id, got %q", resolvedResource)
	}
	if len(embedder.calls) != 1 || embedder.calls[0].class != "sensitive" {
		t.Fatalf("expected one classified embed call with normalized sensitive class, got %+v", embedder.calls)
	}
	if len(embedder.texts) != 0 {
		t.Fatalf("classic Embed should not be used when resolver+ClassifiedEmbedder exist, got %v", embedder.texts)
	}
	if len(embedder.calls[0].texts) == 0 || len(embedder.calls[0].texts) != len(store.chunks) {
		t.Fatalf("classified call texts should match stored chunks: texts=%d chunks=%d", len(embedder.calls[0].texts), len(store.chunks))
	}
	if !store.replaced || len(store.chunks) == 0 {
		t.Fatal("document chunks were not replaced")
	}
	for i, chunk := range store.chunks {
		if len(chunk.Embedding) != 2 || chunk.Embedding[0] != float32(i+1) {
			t.Fatalf("vector %d was not propagated to chunk in order: %+v", i, chunk.Embedding)
		}
	}
}

func TestRetrieveRoutesQueryEmbeddingByResourceDataClass(t *testing.T) {
	store := &fakeStore{}
	embedder := &classifiedFakeEmbedder{fakeEmbedder: fakeEmbedder{err: errors.New("legacy Embed must not be called when a class is resolved")}}
	var resolvedResource string
	svc := NewService(store, embedder, &fakeAccess{decision: permission.Decision{Allowed: true}}, WithDataClassResolver(func(_ context.Context, resourceID string) string {
		resolvedResource = resourceID
		return "PUBLIC"
	}))
	passages, err := svc.Retrieve(context.Background(), "alice", "res-routing", "query text", 5)
	if err != nil {
		t.Fatalf("retrieve: %v", err)
	}
	if len(passages) != 0 {
		t.Fatalf("empty store should return no passages, got %+v", passages)
	}
	if resolvedResource != "res-routing" {
		t.Fatalf("resolver should receive the retrieval resource id, got %q", resolvedResource)
	}
	if len(embedder.calls) != 1 || embedder.calls[0].class != "public" || len(embedder.calls[0].texts) != 1 || embedder.calls[0].texts[0] != "query text" {
		t.Fatalf("expected query embedding via EmbedClass(public), got %+v", embedder.calls)
	}
	if len(embedder.texts) != 0 {
		t.Fatalf("legacy Embed should not be called, got %v", embedder.texts)
	}
}

func TestEmptyResolvedClassKeepsLegacyEmbedPath(t *testing.T) {
	store := &fakeStore{}
	embedder := &classifiedFakeEmbedder{}
	svc := NewService(store, embedder, &fakeAccess{decision: permission.Decision{Allowed: true}}, WithDataClassResolver(func(context.Context, string) string { return "   " }))
	if err := svc.IndexDocument(context.Background(), testTable(), routingRecord()); err != nil {
		t.Fatalf("index document: %v", err)
	}
	if len(embedder.calls) != 0 {
		t.Fatalf("empty resolved class should not call EmbedClass, got %+v", embedder.calls)
	}
	if len(embedder.texts) == 0 || len(embedder.texts) != len(store.chunks) {
		t.Fatalf("empty resolved class should use legacy Embed, got %d texts / %d chunks", len(embedder.texts), len(store.chunks))
	}

	// 未配置解析器（默认）时同样走旧 Embed，行为与升级前完全一致。
	plainStore := &fakeStore{}
	plainEmbedder := &classifiedFakeEmbedder{}
	plain := NewService(plainStore, plainEmbedder, &fakeAccess{decision: permission.Decision{Allowed: true}})
	if err := plain.IndexDocument(context.Background(), testTable(), routingRecord()); err != nil {
		t.Fatalf("plain index document: %v", err)
	}
	if len(plainEmbedder.calls) != 0 || len(plainEmbedder.texts) == 0 {
		t.Fatalf("service without resolver must call legacy Embed, calls=%+v texts=%d", plainEmbedder.calls, len(plainEmbedder.texts))
	}
}

func TestResolverWithLegacyEmbedderKeepsWorking(t *testing.T) {
	store := &fakeStore{}
	embedder := &fakeEmbedder{}
	svc := NewService(store, embedder, &fakeAccess{decision: permission.Decision{Allowed: true}}, WithDataClassResolver(func(context.Context, string) string { return "sensitive" }))
	if err := svc.IndexDocument(context.Background(), testTable(), routingRecord()); err != nil {
		t.Fatalf("index document with legacy embedder: %v", err)
	}
	if len(embedder.texts) == 0 || len(store.chunks) == 0 {
		t.Fatalf("legacy embedder should still be used when it does not implement ClassifiedEmbedder")
	}
}

func TestIndexDocumentPropagatesUnknownClassWithoutLegacyFallback(t *testing.T) {
	store := &fakeStore{}
	errBadClass := errors.New("embedding: unsupported data class secret")
	embedder := &classifiedFakeEmbedder{fakeEmbedder: fakeEmbedder{}, classErr: errBadClass}
	svc := NewService(store, embedder, &fakeAccess{decision: permission.Decision{Allowed: true}}, WithDataClassResolver(func(context.Context, string) string { return "secret" }))
	err := svc.IndexDocument(context.Background(), testTable(), routingRecord())
	if !errors.Is(err, errBadClass) {
		t.Fatalf("unknown class error should propagate, got %v", err)
	}
	if len(embedder.calls) != 1 || embedder.calls[0].class != "secret" {
		t.Fatalf("resolver class should be passed through to router validation, got %+v", embedder.calls)
	}
	if len(embedder.texts) != 0 {
		t.Fatalf("must not silently fall back to unclassified Embed, got %v", embedder.texts)
	}
	if store.replaced {
		t.Fatal("store must not be modified when classification routing fails")
	}
}
