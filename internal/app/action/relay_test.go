package action

import (
	"context"
	"errors"
	"testing"
	"time"

	domain "metaweave/internal/domain/action"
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
