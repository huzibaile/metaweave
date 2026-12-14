package knowledge

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/huzibaile/metaweave/internal/domain/document"
	domain "github.com/huzibaile/metaweave/internal/domain/knowledge"
	"github.com/huzibaile/metaweave/internal/domain/permission"
)

type fakeStore struct {
	chunks   []domain.Chunk
	replaced bool
	deleted  bool
	filter   domain.Filter
}

func (s *fakeStore) ReplaceDocument(_ context.Context, _, _ string, chunks []domain.Chunk) error {
	s.chunks = chunks
	s.replaced = true
	return nil
}

func (s *fakeStore) DeleteDocument(_ context.Context, _, _ string) error {
	s.deleted = true
	s.chunks = nil
	return nil
}

func (s *fakeStore) Candidates(_ context.Context, filter domain.Filter, _ int) ([]domain.Chunk, error) {
	s.filter = filter
	return s.chunks, nil
}

type fakeEmbedder struct {
	texts   []string
	vectors [][]float32
	err     error
}

func (e *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	e.texts = append(e.texts, texts...)
	if e.err != nil {
		return nil, e.err
	}
	if e.vectors != nil {
		return e.vectors, nil
	}
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{1, 0}
	}
	return out, nil
}

type fakeAccess struct {
	decision permission.Decision
	err      error
	denied   map[string]bool
}

func (a *fakeAccess) Decide(_ context.Context, _, _, action string) (permission.Decision, error) {
	if a.denied[action] {
		return permission.Decision{Allowed: false}, a.err
	}
	return a.decision, a.err
}

func testTable() *document.ResourceTable {
	return &document.ResourceTable{
		ResourceID: "res-1",
		TableName:  "mw_doc_tickets",
		Columns: []document.ColumnMapping{
			{FieldLogicalID: "title"},
			{FieldLogicalID: "body"},
			{FieldLogicalID: "count"},
		},
	}
}

func TestIndexDocumentChunksAndEmbeds(t *testing.T) {
	store := &fakeStore{}
	embedder := &fakeEmbedder{}
	svc := NewService(store, embedder, &fakeAccess{decision: permission.Decision{Allowed: true}})
	rec := &document.Record{
		ID:         "doc-1",
		ResourceID: "res-1",
		OrgUnitID:  "org-1",
		CreatedBy:  "alice",
		Data: map[string]any{
			"title": "打印机故障",
			"body":  strings.Repeat("无法打印", 400),
			"count": 3,
		},
	}
	if err := svc.IndexDocument(context.Background(), testTable(), rec); err != nil {
		t.Fatalf("index document: %v", err)
	}
	if !store.replaced || len(store.chunks) != 4 {
		t.Fatalf("expected 4 chunks, got %d", len(store.chunks))
	}
	if !strings.Contains(store.chunks[0].Content, "打印机故障") {
		t.Fatalf("expected title in first chunk: %s", store.chunks[0].Content)
	}
	if store.chunks[0].OrgUnitID != "org-1" || store.chunks[0].CreatedBy != "alice" {
		t.Fatalf("chunk metadata not propagated: %+v", store.chunks[0])
	}
	if len(embedder.texts) != 4 {
		t.Fatalf("expected 4 embedded texts, got %d", len(embedder.texts))
	}
}

func TestIndexDocumentWithoutTextDeletesChunks(t *testing.T) {
	store := &fakeStore{}
	svc := NewService(store, &fakeEmbedder{}, &fakeAccess{})
	rec := &document.Record{ID: "doc-1", ResourceID: "res-1", Data: map[string]any{"count": 3}}
	if err := svc.IndexDocument(context.Background(), testTable(), rec); err != nil {
		t.Fatalf("index document: %v", err)
	}
	if !store.deleted || store.replaced {
		t.Fatal("expected delete instead of replace")
	}
}

func TestRetrieveRanksAndFiltersBySelfScope(t *testing.T) {
	store := &fakeStore{chunks: []domain.Chunk{
		{DocumentID: "low", Content: "low", Embedding: []float32{0, 1}},
		{DocumentID: "high", Content: "high", Embedding: []float32{1, 0}},
	}}
	embedder := &fakeEmbedder{vectors: [][]float32{{1, 0}}}
	access := &fakeAccess{decision: permission.Decision{Allowed: true, DataScope: permission.DataScopeSelf}}
	svc := NewService(store, embedder, access)

	passages, err := svc.Retrieve(context.Background(), "alice", "res-1", "打印机", 5)
	if err != nil {
		t.Fatalf("retrieve: %v", err)
	}
	if len(passages) != 2 || passages[0].DocumentID != "high" || passages[1].DocumentID != "low" {
		t.Fatalf("unexpected ranking: %+v", passages)
	}
	if store.filter.SelfPrincipal != "alice" {
		t.Fatalf("expected self filter, got %+v", store.filter)
	}
}

func TestRetrieveForbiddenDoesNotEmbed(t *testing.T) {
	embedder := &fakeEmbedder{}
	svc := NewService(&fakeStore{}, embedder, &fakeAccess{decision: permission.Decision{Allowed: false}})
	if _, err := svc.Retrieve(context.Background(), "alice", "res-1", "q", 5); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if len(embedder.texts) != 0 {
		t.Fatal("query must not be embedded when access is denied")
	}
}

func TestRetrieveDropsChunksWithDeniedFieldPermission(t *testing.T) {
	table := &document.ResourceTable{
		ResourceID: "res-1",
		TableName:  "t",
		Columns: []document.ColumnMapping{
			{FieldLogicalID: "salary", ReadPermission: "field.read.salary"},
		},
	}
	store := &fakeStore{chunks: []domain.Chunk{
		{DocumentID: "doc-salary", Content: "salary: 100", Permissions: []string{"field.read.salary"}, Embedding: []float32{1, 0}},
	}}
	access := &fakeAccess{decision: permission.Decision{Allowed: true}, denied: map[string]bool{"field.read.salary": true}}
	svc := NewService(store, &fakeEmbedder{vectors: [][]float32{{1, 0}}}, access)
	svc.IndexDocument(context.Background(), table, &document.Record{ID: "doc-salary", ResourceID: "res-1", Data: map[string]any{"salary": "100"}})

	passages, err := svc.Retrieve(context.Background(), "bob", "res-1", "salary", 5)
	if err != nil {
		t.Fatalf("retrieve: %v", err)
	}
	if len(passages) != 0 {
		t.Fatalf("denied field must not be retrievable: %+v", passages)
	}
}

func TestRetrieveRejectsOrgScopeWithoutUnits(t *testing.T) {
	svc := NewService(&fakeStore{}, &fakeEmbedder{}, &fakeAccess{decision: permission.Decision{Allowed: true, DataScope: permission.DataScopeOrg}})
	if _, err := svc.Retrieve(context.Background(), "alice", "res-1", "q", 5); err == nil {
		t.Fatal("expected org scope validation error")
	}
}
