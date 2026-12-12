package action

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/action"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

func TestRelayPollOncePublishesAndRecordsFailure(t *testing.T) {
	repo := newFakeRepo()
	repo.events = []domain.Event{
		{ID: "e1", EventType: "a.created"},
		{ID: "e2", EventType: "a.updated"},
	}
	handled := map[string]int{}
	relay := NewRelay(repo, EventHandlerFunc(func(ctx context.Context, event domain.Event) error {
		handled[event.ID]++
		if event.ID == "e2" {
			return errors.New("consumer unavailable")
		}
		return nil
	})).WithWorker("worker-a")

	published, err := relay.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("poll once: %v", err)
	}
	if published != 1 || len(handled) != 2 {
		t.Fatalf("expected 1 published and 2 handled, got published=%d handled=%v", published, handled)
	}
	if repo.events[0].PublishedAt == nil {
		t.Fatal("successful event must be marked published")
	}
	if repo.events[1].Attempts != 1 {
		t.Fatalf("failed event must record one attempt, got %d", repo.events[1].Attempts)
	}
}

func TestRelaySkipsExhaustedEvents(t *testing.T) {
	repo := newFakeRepo()
	repo.events = []domain.Event{{ID: "poison", EventType: "a.created", Attempts: 10}}
	called := 0
	relay := NewRelay(repo, EventHandlerFunc(func(ctx context.Context, event domain.Event) error {
		called++
		return nil
	})).WithMaxAttempts(10)

	published, err := relay.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("poll once: %v", err)
	}
	if published != 0 || called != 0 {
		t.Fatalf("exhausted event must not be delivered, published=%d called=%d", published, called)
	}
}

func TestRelayOptions(t *testing.T) {
	relay := NewRelay(nil, nil).WithLease(time.Minute).WithWorker("relay-x").WithMaxAttempts(3)
	if relay.lease != time.Minute || relay.worker != "relay-x" || relay.maxAttempts != 3 {
		t.Fatalf("options not applied: %+v", relay)
	}
}

func TestRelaySweepsPoisonEventAndDoesNotBlockBatch(t *testing.T) {
	repo := newFakeRepo()
	repo.events = []domain.Event{
		{ID: "poison", EventType: "a.created", Attempts: 10},
		{ID: "healthy", EventType: "a.updated"},
	}
	handled := map[string]int{}
	registry := metrics.NewRegistry()
	relay := NewRelay(repo, EventHandlerFunc(func(ctx context.Context, event domain.Event) error {
		handled[event.ID]++
		return nil
	})).WithMaxAttempts(10).WithRegistry(registry)

	published, err := relay.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("poll once: %v", err)
	}
	if published != 1 || handled["healthy"] != 1 || handled["poison"] != 0 {
		t.Fatalf("expected only healthy event delivered, published=%d handled=%v", published, handled)
	}
	if repo.events[0].DeadLetteredAt == nil {
		t.Fatal("poison event must be dead-lettered")
	}
	var buf bytes.Buffer
	if err := registry.Write(&buf); err != nil {
		t.Fatalf("render metrics: %v", err)
	}
	if !strings.Contains(buf.String(), deadLetteredMetric) {
		t.Fatalf("expected dead-letter metric, got:\n%s", buf.String())
	}
	if events, err := repo.ListDeadLettered(context.Background(), 10); err != nil || len(events) != 1 {
		t.Fatalf("expected one dead letter, got %d err=%v", len(events), err)
	}
	if ok, err := repo.ReplayDeadLettered(context.Background(), "poison"); err != nil || !ok {
		t.Fatalf("replay must succeed, ok=%v err=%v", ok, err)
	}
	repo.events[0].Attempts = 0
	events, err := repo.ListUnpublished(context.Background(), 10)
	if err != nil || len(events) != 1 || events[0].ID != "poison" {
		t.Fatalf("replayed event must return to unpublished list, got %+v err=%v", events, err)
	}
}

func TestReplayUnknownDeadLetterFails(t *testing.T) {
	repo := newFakeRepo()
	if ok, err := repo.ReplayDeadLettered(context.Background(), "missing"); err != nil || ok {
		t.Fatalf("expected false without error, ok=%v err=%v", ok, err)
	}
}
