//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	postgresai "github.com/huzibaile/metaweave/internal/adapter/postgres/ai"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
)

func TestDesignDraftRepositoryRoundTrip(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	repo := postgresai.NewRepository(pool)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Microsecond)
	draft := &domainai.DesignDraft{
		ID:            "draft-integration-1",
		Namespace:     "design_int",
		Kind:          "package",
		Prompt:        "create an invoice app",
		Capability:    "design.package",
		Model:         "stub-model",
		PromptVersion: "design.package.v1",
		Proposal:      json.RawMessage(`{"kind":"PackageManifest"}`),
		ProposalHash:  "hash-1",
		Diff:          []domainai.DesignDiff{{Resource: "invoice", Change: "resource.added"}},
		Status:        domainai.DesignDraftPending,
		CreatedBy:     "11111111-1111-4111-8111-111111111111",
		CreatedAt:     now,
	}
	if err := repo.CreateDesignDraft(ctx, draft); err != nil {
		t.Fatalf("CreateDesignDraft: %v", err)
	}
	got, err := repo.GetDesignDraft(ctx, draft.ID)
	if err != nil {
		t.Fatalf("GetDesignDraft: %v", err)
	}
	if got == nil || got.Namespace != draft.Namespace || got.Status != domainai.DesignDraftPending {
		t.Fatalf("got = %+v", got)
	}
	if len(got.Diff) != 1 || got.Diff[0].Change != "resource.added" {
		t.Fatalf("diff = %+v", got.Diff)
	}
	reviewed := now.Add(time.Minute)
	got.Status = domainai.DesignDraftApproved
	got.ReviewedBy = "22222222-2222-4222-8222-222222222222"
	got.ReviewedAt = &reviewed
	got.ReviewComment = "ok"
	if err := repo.UpdateDesignDraft(ctx, got); err != nil {
		t.Fatalf("UpdateDesignDraft: %v", err)
	}
	updated, err := repo.GetDesignDraft(ctx, draft.ID)
	if err != nil {
		t.Fatalf("GetDesignDraft: %v", err)
	}
	if updated.Status != domainai.DesignDraftApproved || updated.ReviewedBy != got.ReviewedBy {
		t.Fatalf("updated = %+v", updated)
	}
}
