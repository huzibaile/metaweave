//go:build integration

package integration

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huzibaile/metaweave/internal/adapter/outbox/webhook"
	postgresaction "github.com/huzibaile/metaweave/internal/adapter/postgres/action"
	actionsvc "github.com/huzibaile/metaweave/internal/app/action"
)

func TestOutboxWebhookEndToEnd(t *testing.T) {
	databaseURL := setupTestDatabase(t)
	migrate(t, databaseURL)
	pool := openPool(t, databaseURL)
	ctx := context.Background()

	insertOutboxEvents(t, pool, 2)

	var delivered atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		timestamp := r.Header.Get(webhook.HeaderTimestamp)
		mac := hmac.New(sha256.New, []byte("webhook-secret"))
		mac.Write([]byte(timestamp + "." + string(body)))
		want := "v1=" + hex.EncodeToString(mac.Sum(nil))
		if r.Header.Get(webhook.HeaderSignature) != want {
			t.Errorf("signature mismatch")
		}
		var envelope webhook.Envelope
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Errorf("decode envelope: %v", err)
		}
		if envelope.EventType != "test.created" || envelope.ID == "" {
			t.Errorf("unexpected envelope: %+v", envelope)
		}
		delivered.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	repo := postgresaction.NewRepository(pool)
	relay := actionsvc.NewRelay(repo, webhook.New(server.URL, "webhook-secret")).WithWorker("webhook-e2e").WithLease(10 * time.Second)
	if _, err := relay.PollOnce(ctx); err != nil {
		t.Fatalf("poll once: %v", err)
	}
	if delivered.Load() != 2 {
		t.Fatalf("delivered = %d, want 2", delivered.Load())
	}
	var unpublished int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mw_outbox WHERE published_at IS NULL`).Scan(&unpublished); err != nil {
		t.Fatalf("count unpublished: %v", err)
	}
	if unpublished != 0 {
		t.Fatalf("unpublished = %d, want 0", unpublished)
	}
}
