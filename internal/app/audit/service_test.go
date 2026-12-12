package audit

import (
	"context"
	"testing"

	"github.com/huzibaile/metaweave/internal/app/audit/audittest"
	domain "github.com/huzibaile/metaweave/internal/domain/audit"
)

func TestWriteAssignsIDAndTimestamp(t *testing.T) {
	repo := audittest.NewRepository()
	svc := NewService(repo)

	record := domain.Record{
		PrincipalID:  "user-1",
		Action:       "test.action",
		ResourceKind: "test_resource",
		ResourceID:   "res-1",
	}
	if err := svc.Write(context.Background(), record); err != nil {
		t.Fatalf("write audit: %v", err)
	}
	if len(repo.Records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(repo.Records))
	}
	stored := repo.Records[0]
	if stored.ID == "" {
		t.Fatal("record id was not assigned")
	}
	if stored.Timestamp.IsZero() {
		t.Fatal("timestamp was not assigned")
	}
}
