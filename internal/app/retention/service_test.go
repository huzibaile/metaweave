package retention

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/huzibaile/metaweave/internal/domain/retention"
)

type fakeStore struct {
	auditCalls     int
	executionCalls int
	outboxCalls    int
	documentCalls  int
	auditSizes     []int64
	executionSizes []int64
	outboxSizes    []int64
	documentSizes  []int64
	err            error
	cutoffs        []time.Time
}

func (f *fakeStore) next(sizes []int64, calls *int) (int64, error) {
	index := *calls
	*calls++
	if f.err != nil {
		return 0, f.err
	}
	if index < len(sizes) {
		return sizes[index], nil
	}
	return 0, nil
}

func (f *fakeStore) DeleteAuditBefore(_ context.Context, cutoff time.Time, _ int) (int64, error) {
	f.cutoffs = append(f.cutoffs, cutoff)
	return f.next(f.auditSizes, &f.auditCalls)
}

func (f *fakeStore) DeleteExecutionsBefore(_ context.Context, cutoff time.Time, _ int) (int64, error) {
	f.cutoffs = append(f.cutoffs, cutoff)
	return f.next(f.executionSizes, &f.executionCalls)
}

func (f *fakeStore) DeleteOutboxBefore(_ context.Context, cutoff time.Time, _ int) (int64, error) {
	f.cutoffs = append(f.cutoffs, cutoff)
	return f.next(f.outboxSizes, &f.outboxCalls)
}

func (f *fakeStore) DeleteDocumentsBefore(_ context.Context, cutoff time.Time, _ int) (int64, error) {
	f.cutoffs = append(f.cutoffs, cutoff)
	return f.next(f.documentSizes, &f.documentCalls)
}

func TestRunDisabledPurgesNothing(t *testing.T) {
	store := &fakeStore{}
	svc := NewService(store, retention.Policy{})
	report, err := svc.Run(context.Background())
	if !errors.Is(err, ErrDisabled) {
		t.Fatalf("err = %v, want ErrDisabled", err)
	}
	if report.Total() != 0 || store.auditCalls+store.executionCalls+store.outboxCalls+store.documentCalls != 0 {
		t.Fatalf("store touched: %+v", store)
	}
}

func TestRunPurgesEachConfiguredDatasetInBatches(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	store := &fakeStore{
		auditSizes:     []int64{2, 1},
		executionSizes: []int64{1},
		outboxSizes:    []int64{3, 0},
	}
	svc := NewService(store, retention.Policy{
		AuditDays:     30,
		ExecutionDays: 7,
		OutboxDays:    14,
		BatchSize:     2,
		MaxBatches:    5,
	}, WithClock(func() time.Time { return now }))

	report, err := svc.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.AuditDeleted != 3 || report.ExecutionDeleted != 1 || report.OutboxDeleted != 3 {
		t.Fatalf("report = %+v", report)
	}
	if report.Total() != 7 {
		t.Fatalf("total = %d", report.Total())
	}
	if !report.AuditCutoff.Equal(now.Add(-30*24*time.Hour)) ||
		!report.ExecutionCutoff.Equal(now.Add(-7*24*time.Hour)) ||
		!report.OutboxCutoff.Equal(now.Add(-14*24*time.Hour)) {
		t.Fatalf("cutoffs = %+v", report)
	}
	// 审计第一批返回满批，触发第二批；执行记录不足一批立即停止。
	if store.auditCalls != 2 || store.executionCalls != 1 || store.outboxCalls != 2 {
		t.Fatalf("calls audit=%d execution=%d outbox=%d", store.auditCalls, store.executionCalls, store.outboxCalls)
	}
}

func TestRunPurgesSoftDeletedDocuments(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	store := &fakeStore{documentSizes: []int64{2, 0}}
	svc := NewService(store, retention.Policy{
		DocumentDays: 90,
		BatchSize:    2,
		MaxBatches:   5,
	}, WithClock(func() time.Time { return now }))

	report, err := svc.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.DocumentDeleted != 2 || report.Total() != 2 {
		t.Fatalf("report = %+v", report)
	}
	if !report.DocumentCutoff.Equal(now.Add(-90 * 24 * time.Hour)) {
		t.Fatalf("cutoff = %v", report.DocumentCutoff)
	}
	if store.documentCalls != 2 {
		t.Fatalf("document calls = %d, want 2", store.documentCalls)
	}
}

func TestRunStopsAtMaxBatches(t *testing.T) {
	store := &fakeStore{auditSizes: []int64{10, 10, 10, 10}}
	svc := NewService(store, retention.Policy{
		AuditDays:  1,
		BatchSize:  10,
		MaxBatches: 3,
	}, WithClock(func() time.Time { return time.Now() }))

	report, err := svc.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.AuditDeleted != 30 || store.auditCalls != 3 {
		t.Fatalf("deleted=%d calls=%d", report.AuditDeleted, store.auditCalls)
	}
}

func TestRunReportsStoreFailure(t *testing.T) {
	store := &fakeStore{err: errors.New("db down")}
	svc := NewService(store, retention.Policy{AuditDays: 1, BatchSize: 10}, WithClock(func() time.Time { return time.Now() }))
	if _, err := svc.Run(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

func TestNewServiceClampsBatchParameters(t *testing.T) {
	svc := NewService(&fakeStore{}, retention.Policy{AuditDays: 1, BatchSize: 999999, MaxBatches: -1})
	if svc.Policy().BatchSize != maxBatchSize || svc.Policy().MaxBatches != defaultMaxBatches {
		t.Fatalf("policy = %+v", svc.Policy())
	}
	if !svc.Enabled() {
		t.Fatal("expected enabled")
	}
}
