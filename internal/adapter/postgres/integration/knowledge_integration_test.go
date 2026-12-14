//go:build integration

package integration

import (
	"context"
	"testing"

	postgresknowledge "github.com/huzibaile/metaweave/internal/adapter/postgres/knowledge"
	domain "github.com/huzibaile/metaweave/internal/domain/knowledge"
)

func TestKnowledgeChunksFilterAndReplace(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	ctx := context.Background()
	repo := postgresknowledge.NewRepository(pool)

	const resourceID = "33333333-3333-4333-8333-333333333301"
	const orgA = "33333333-3333-4333-8333-333333333302"
	const orgB = "33333333-3333-4333-8333-333333333303"
	chunks := []domain.Chunk{
		{ResourceID: resourceID, DocumentID: "doc-a", TableName: "t", ChunkIndex: 0, Content: "alpha", Permissions: []string{"field.read.secret"}, Embedding: []float32{1, 0}, OrgUnitID: orgA, CreatedBy: "alice"},
		{ResourceID: resourceID, DocumentID: "doc-b", TableName: "t", ChunkIndex: 0, Content: "beta", Embedding: []float32{0, 1}, OrgUnitID: orgB, CreatedBy: "bob"},
	}
	if err := repo.ReplaceDocument(ctx, resourceID, "doc-a", chunks[:1]); err != nil {
		t.Fatalf("replace doc-a: %v", err)
	}
	if err := repo.ReplaceDocument(ctx, resourceID, "doc-b", chunks[1:]); err != nil {
		t.Fatalf("replace doc-b: %v", err)
	}

	orgOnly, err := repo.Candidates(ctx, domain.Filter{ResourceID: resourceID, OrgIDs: []string{orgA}}, 10)
	if err != nil {
		t.Fatalf("candidates by org: %v", err)
	}
	if len(orgOnly) != 1 || orgOnly[0].DocumentID != "doc-a" {
		t.Fatalf("unexpected org candidates: %+v", orgOnly)
	}
	if len(orgOnly[0].Embedding) != 2 || orgOnly[0].Embedding[0] != 1 {
		t.Fatalf("embedding roundtrip failed: %+v", orgOnly[0].Embedding)
	}
	if len(orgOnly[0].Permissions) != 1 || orgOnly[0].Permissions[0] != "field.read.secret" {
		t.Fatalf("permissions roundtrip failed: %+v", orgOnly[0].Permissions)
	}

	selfOnly, err := repo.Candidates(ctx, domain.Filter{ResourceID: resourceID, SelfPrincipal: "bob"}, 10)
	if err != nil {
		t.Fatalf("candidates by creator: %v", err)
	}
	if len(selfOnly) != 1 || selfOnly[0].DocumentID != "doc-b" {
		t.Fatalf("unexpected self candidates: %+v", selfOnly)
	}

	if err := repo.ReplaceDocument(ctx, resourceID, "doc-a", nil); err != nil {
		t.Fatalf("clear doc-a: %v", err)
	}
	all, err := repo.Candidates(ctx, domain.Filter{ResourceID: resourceID}, 10)
	if err != nil {
		t.Fatalf("candidates all: %v", err)
	}
	if len(all) != 1 || all[0].DocumentID != "doc-b" {
		t.Fatalf("replace should remove old chunks: %+v", all)
	}
}
