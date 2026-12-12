//go:build integration

package integration

import (
	"bytes"
	"context"
	"strings"
	"testing"

	postgresaction "github.com/huzibaile/metaweave/internal/adapter/postgres/action"
	actionsvc "github.com/huzibaile/metaweave/internal/app/action"
	domainaction "github.com/huzibaile/metaweave/internal/domain/action"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

func TestOutboxDeadLetterSweepReplayAndMetrics(t *testing.T) {
	databaseURL := setupTestDatabase(t)
	migrate(t, databaseURL)
	pool := openPool(t, databaseURL)
	ctx := context.Background()

	ids := insertOutboxEvents(t, pool, 2)
	poison, healthy := ids[0], ids[1]
	if _, err := pool.Exec(ctx, `UPDATE mw_outbox SET attempts=10 WHERE id=$1::uuid`, poison); err != nil {
		t.Fatalf("mark poison attempts: %v", err)
	}

	repo := postgresaction.NewRepository(pool)
	delivered := map[string]int{}
	registry := metrics.NewRegistry()
	relay := actionsvc.NewRelay(repo, actionsvc.EventHandlerFunc(func(ctx context.Context, event domainaction.Event) error {
		delivered[event.ID]++
		return nil
	})).WithWorker("relay-dead-letter").WithMaxAttempts(10).WithRegistry(registry)

	published, err := relay.PollOnce(ctx)
	if err != nil {
		t.Fatalf("poll once: %v", err)
	}
	if published != 1 || delivered[healthy] != 1 || delivered[poison] != 0 {
		t.Fatalf("expected only healthy event delivered, published=%d delivered=%v", published, delivered)
	}
	unpublished, err := repo.ListUnpublished(ctx, 10)
	if err != nil {
		t.Fatalf("list unpublished: %v", err)
	}
	for _, event := range unpublished {
		if event.ID == poison {
			t.Fatal("dead-lettered event must not appear in unpublished list")
		}
	}
	dead, err := repo.ListDeadLettered(ctx, 10)
	if err != nil || len(dead) != 1 || dead[0].ID != poison {
		t.Fatalf("expected poison dead letter, got %+v err=%v", dead, err)
	}
	if dead[0].DeadLetteredAt == nil {
		t.Fatal("dead letter must carry timestamp")
	}

	var buf bytes.Buffer
	if err := registry.Write(&buf); err != nil {
		t.Fatalf("render metrics: %v", err)
	}
	if !strings.Contains(buf.String(), "metaweave_outbox_dead_lettered_total") {
		t.Fatalf("expected dead-letter metric, got:\n%s", buf.String())
	}

	ok, err := repo.ReplayDeadLettered(ctx, poison)
	if err != nil || !ok {
		t.Fatalf("replay: ok=%v err=%v", ok, err)
	}
	if again, err := repo.ReplayDeadLettered(ctx, poison); err != nil || again {
		t.Fatalf("second replay must be a no-op, ok=%v err=%v", again, err)
	}
	published, err = relay.PollOnce(ctx)
	if err != nil || published != 1 || delivered[poison] != 1 {
		t.Fatalf("replayed event must deliver, published=%d delivered=%v err=%v", published, delivered, err)
	}
	dead, err = repo.ListDeadLettered(ctx, 10)
	if err != nil || len(dead) != 0 {
		t.Fatalf("replayed event must leave dead letter list, got %+v err=%v", dead, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE mw_outbox SET attempts=10, dead_lettered_at=now() WHERE id=$1::uuid`, healthy); err != nil {
		t.Fatalf("prepare second poison: %v", err)
	}
	if count, err := repo.SweepDeadLettered(ctx, 10); err != nil || count != 0 {
		t.Fatalf("already dead-lettered event must not be swept again, count=%d err=%v", count, err)
	}
	if count, err := repo.SweepDeadLettered(ctx, 10); err != nil || count != 0 {
		t.Fatalf("idempotent sweep expected, count=%d err=%v", count, err)
	}
}
