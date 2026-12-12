//go:build integration

package integration

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	postgresaction "github.com/huzibaile/metaweave/internal/adapter/postgres/action"
	actionsvc "github.com/huzibaile/metaweave/internal/app/action"
	domainaction "github.com/huzibaile/metaweave/internal/domain/action"
)

func insertOutboxEvents(t *testing.T, pool *pgxpool.Pool, count int) []string {
	t.Helper()
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		var id string
		if err := pool.QueryRow(context.Background(),
			`INSERT INTO mw_outbox (event_type, aggregate_type, aggregate_id, payload, occurred_at)
			 VALUES ('test.created', 'test', $1, '{"n":1}'::jsonb, now()) RETURNING id::text`,
			fmt.Sprintf("agg-%d-%d", time.Now().UnixNano(), i),
		).Scan(&id); err != nil {
			t.Fatalf("insert outbox event: %v", err)
		}
		ids = append(ids, id)
	}
	return ids
}

func TestOutboxLeaseClaimPreventsConcurrentDuplicates(t *testing.T) {
	databaseURL := setupTestDatabase(t)
	migrate(t, databaseURL)
	pool := openPool(t, databaseURL)
	ctx := context.Background()
	repo := postgresaction.NewRepository(pool)

	insertOutboxEvents(t, pool, 3)

	var mu sync.Mutex
	seen := map[string]int{}
	firstEntered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	handler := actionsvc.EventHandlerFunc(func(ctx context.Context, event domainaction.Event) error {
		once.Do(func() { close(firstEntered) })
		<-release
		mu.Lock()
		seen[event.ID]++
		mu.Unlock()
		return nil
	})

	relayA := actionsvc.NewRelay(repo, handler).WithWorker("relay-a").WithLease(10 * time.Second)
	relayB := actionsvc.NewRelay(repo, handler).WithWorker("relay-b").WithLease(10 * time.Second)

	type result struct {
		published int
		err       error
	}
	doneA := make(chan result, 1)
	go func() {
		published, err := relayA.PollOnce(ctx)
		doneA <- result{published, err}
	}()

	select {
	case <-firstEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("relay A did not start handling events")
	}

	publishedB, err := relayB.PollOnce(ctx)
	if err != nil {
		t.Fatalf("relay B poll: %v", err)
	}
	if publishedB != 0 {
		t.Fatalf("relay B must not claim events leased by relay A, claimed %d", publishedB)
	}

	close(release)
	resA := <-doneA
	if resA.err != nil {
		t.Fatalf("relay A poll: %v", resA.err)
	}
	if resA.published != 3 {
		t.Fatalf("relay A must publish 3 events, got %d", resA.published)
	}
	if len(seen) != 3 {
		t.Fatalf("expected 3 unique deliveries, got %v", seen)
	}
	for id, count := range seen {
		if count != 1 {
			t.Fatalf("event %s delivered %d times", id, count)
		}
	}

	var unpublished int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_outbox WHERE published_at IS NULL`).Scan(&unpublished); err != nil {
		t.Fatalf("count unpublished: %v", err)
	}
	if unpublished != 0 {
		t.Fatalf("expected no unpublished events, got %d", unpublished)
	}
}

func TestOutboxLeaseExpiryAndAttempts(t *testing.T) {
	databaseURL := setupTestDatabase(t)
	migrate(t, databaseURL)
	pool := openPool(t, databaseURL)
	ctx := context.Background()
	repo := postgresaction.NewRepository(pool)

	ids := insertOutboxEvents(t, pool, 2)

	claimed, err := repo.ClaimUnpublished(ctx, 10, "relay-a", 50*time.Millisecond, 10)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if len(claimed) != 2 {
		t.Fatalf("expected 2 claimed events, got %d", len(claimed))
	}
	if again, err := repo.ClaimUnpublished(ctx, 10, "relay-b", time.Minute, 10); err != nil || len(again) != 0 {
		t.Fatalf("leased events must not be claimed again, got %d err=%v", len(again), err)
	}

	time.Sleep(80 * time.Millisecond)
	reclaimed, err := repo.ClaimUnpublished(ctx, 10, "relay-b", time.Minute, 10)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if len(reclaimed) != 2 {
		t.Fatalf("expired lease must be reclaimable, got %d", len(reclaimed))
	}

	if err := repo.MarkAttempt(ctx, ids[0], "worker-a"); err != nil {
		t.Fatalf("mark attempt: %v", err)
	}
	retried, err := repo.ClaimUnpublished(ctx, 10, "relay-c", time.Minute, 10)
	if err != nil {
		t.Fatalf("claim after attempt: %v", err)
	}
	if len(retried) != 1 || retried[0].ID != ids[0] || retried[0].Attempts != 1 {
		t.Fatalf("expected only the failed event to be reclaimable with attempts=1, got %+v", retried)
	}

	if err := repo.MarkPublished(ctx, retried[0].ID, "worker-a", time.Now()); err != nil {
		t.Fatalf("mark published: %v", err)
	}
	if remaining, err := repo.ClaimUnpublished(ctx, 10, "relay-c", time.Minute, 1); err != nil || len(remaining) != 0 {
		t.Fatalf("expected no claimable events after publication, got %d err=%v", len(remaining), err)
	}
}
