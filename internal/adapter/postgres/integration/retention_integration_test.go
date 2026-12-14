//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	postgresretention "github.com/huzibaile/metaweave/internal/adapter/postgres/retention"
)

func TestRetentionStoreDeletesOnlyExpiredTerminalData(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	ctx := context.Background()

	var packageID, resourceID, actionID string
	seed := func(query string, args ...any) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatalf("seed: %v", err)
		}
		return id
	}
	packageID = seed(`INSERT INTO mw_package (namespace, name, kind) VALUES ('ret', 'Retention', 'industry') RETURNING id`)
	resourceID = seed(`INSERT INTO mw_resource (package_id, logical_id, name, kind, label, plural_label)
		VALUES ($1, 'thing', 'thing', 'entity', 'Thing', 'Things') RETURNING id`, packageID)
	actionID = seed(`INSERT INTO mw_action (name, kind, resource_id, permission)
		VALUES ('ret.thing.noop', 'custom', $1, 'ret:noop') RETURNING id`, resourceID)

	old := time.Now().Add(-48 * time.Hour)
	recent := time.Now().Add(-time.Hour)

	for _, ts := range []time.Time{old, old, recent} {
		if _, err := pool.Exec(ctx, `INSERT INTO mw_audit (timestamp, principal_id, action, resource_kind, resource_id)
			VALUES ($1, 'tester', 'test', 'entity', 'x')`, ts); err != nil {
			t.Fatalf("seed audit: %v", err)
		}
	}
	for _, ts := range []time.Time{old, recent} {
		if _, err := pool.Exec(ctx, `INSERT INTO mw_action_execution (action_id, idempotency_key, status, created_at)
			VALUES ($1, '', 'succeeded', $2)`, actionID, ts); err != nil {
			t.Fatalf("seed execution: %v", err)
		}
	}
	for _, item := range []struct {
		occurred  time.Time
		published *time.Time
	}{
		{old, &old},       // 已投递且过期：删除
		{recent, &recent}, // 已投递但未过期：保留
		{old, nil},        // 未投递的旧事件：永不删除
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO mw_outbox (event_type, aggregate_type, aggregate_id, occurred_at, published_at)
			VALUES ('test', 'thing', 'x', $1, $2)`, item.occurred, item.published); err != nil {
			t.Fatalf("seed outbox: %v", err)
		}
	}

	store := postgresretention.NewStore(pool)
	cutoff := time.Now().Add(-24 * time.Hour)
	auditDeleted, err := store.DeleteAuditBefore(ctx, cutoff, 100)
	if err != nil || auditDeleted != 2 {
		t.Fatalf("audit deleted=%d err=%v, want 2", auditDeleted, err)
	}
	executionDeleted, err := store.DeleteExecutionsBefore(ctx, cutoff, 100)
	if err != nil || executionDeleted != 1 {
		t.Fatalf("execution deleted=%d err=%v, want 1", executionDeleted, err)
	}
	outboxDeleted, err := store.DeleteOutboxBefore(ctx, cutoff, 100)
	if err != nil || outboxDeleted != 1 {
		t.Fatalf("outbox deleted=%d err=%v, want 1", outboxDeleted, err)
	}

	assertCount := func(query string, want int, args ...any) {
		t.Helper()
		var got int
		if err := pool.QueryRow(ctx, query, args...).Scan(&got); err != nil {
			t.Fatalf("count: %v", err)
		}
		if got != want {
			t.Fatalf("%s = %d, want %d", query, got, want)
		}
	}
	assertCount(`SELECT count(*) FROM mw_audit`, 1)
	assertCount(`SELECT count(*) FROM mw_action_execution`, 1)
	assertCount(`SELECT count(*) FROM mw_outbox WHERE published_at IS NULL`, 1)
	assertCount(`SELECT count(*) FROM mw_outbox`, 2)

	limited, err := store.DeleteAuditBefore(ctx, time.Now().Add(time.Hour), 0)
	if err != nil || limited != 0 {
		t.Fatalf("limit 0 deleted=%d err=%v, want 0", limited, err)
	}
}
