package design

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/design"
)

// fakeRepo 是带条件更新语义的内存仓储，行为对齐 PostgreSQL 实现。
type fakeRepo struct {
	mu     sync.Mutex
	drafts map[string]domain.Draft
}

func newFakeRepo() *fakeRepo { return &fakeRepo{drafts: map[string]domain.Draft{}} }

func leaseActive(d domain.Draft, actor string, now time.Time) bool {
	if d.LeaseOwner == "" {
		return false
	}
	if d.LeaseOwner == actor {
		return true
	}
	return d.LeaseExpiresAt != nil && d.LeaseExpiresAt.After(now)
}

func (f *fakeRepo) Create(_ context.Context, d domain.Draft) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.drafts[d.ID] = d
	return nil
}

func (f *fakeRepo) Get(_ context.Context, id string) (*domain.Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.drafts[id]
	if !ok {
		return nil, nil
	}
	return &d, nil
}

func (f *fakeRepo) List(_ context.Context, kind domain.Kind) ([]domain.Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.Draft, 0)
	for _, d := range f.drafts {
		if kind == "" || d.Kind == kind {
			out = append(out, d)
		}
	}
	return out, nil
}

func (f *fakeRepo) Save(_ context.Context, id, name string, definition []byte, baseRevision int, actor string, now time.Time) (domain.Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.drafts[id]
	if !ok {
		return domain.Draft{}, domain.ErrNotFound
	}
	if d.Revision != baseRevision {
		return domain.Draft{}, domain.ErrRevisionConflict
	}
	if leaseActive(d, actor, now) && d.LeaseOwner != actor {
		return domain.Draft{}, domain.ErrLeaseHeld
	}
	var def map[string]any
	if err := json.Unmarshal(definition, &def); err != nil {
		return domain.Draft{}, err
	}
	d.Name = name
	d.Definition = def
	d.Revision++
	d.UpdatedBy = actor
	d.UpdatedAt = now
	f.drafts[id] = d
	return d, nil
}

func (f *fakeRepo) Delete(_ context.Context, id, actor string, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.drafts[id]
	if !ok {
		return domain.ErrNotFound
	}
	if leaseActive(d, actor, now) && d.LeaseOwner != actor {
		return domain.ErrLeaseHeld
	}
	delete(f.drafts, id)
	return nil
}

func (f *fakeRepo) AcquireLease(_ context.Context, id, actor string, now, expiresAt time.Time) (domain.Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.drafts[id]
	if !ok {
		return domain.Draft{}, domain.ErrNotFound
	}
	if leaseActive(d, actor, now) && d.LeaseOwner != actor {
		return domain.Draft{}, domain.ErrLeaseHeld
	}
	d.LeaseOwner = actor
	exp := expiresAt
	d.LeaseExpiresAt = &exp
	f.drafts[id] = d
	return d, nil
}

func (f *fakeRepo) ReleaseLease(_ context.Context, id, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.drafts[id]
	if !ok {
		return domain.ErrNotFound
	}
	if d.LeaseOwner == actor {
		d.LeaseOwner = ""
		d.LeaseExpiresAt = nil
		f.drafts[id] = d
	}
	return nil
}

type fakeAuthorizer struct {
	mu      sync.Mutex
	calls   []string
	actions []string
	err     error
}

func (f *fakeAuthorizer) Authorize(_ context.Context, principalID, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, principalID)
	f.actions = append(f.actions, action)
	return f.err
}

type fakeAudit struct {
	mu      sync.Mutex
	records []audit.Record
	err     error
}

func (f *fakeAudit) Write(_ context.Context, record audit.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, record)
	return f.err
}

const (
	actorA = "11111111-1111-4111-8111-111111111111"
	actorB = "22222222-2222-4222-8222-222222222222"
)

func testDefinition() map[string]any {
	return map[string]any{
		"namespace": "design_demo",
		"name":      "设计示例",
		"kind":      "industry",
		"resources": []any{
			map[string]any{"logicalId": "item", "name": "事项", "kind": "entity"},
		},
	}
}

func newTestService(repo Repository, opts ...Option) *Service {
	base := []Option{
		WithNow(func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC) }),
	}
	base = append(base, opts...)
	return NewService(repo, base...)
}

func TestDraftCreateGetList(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo)
	ctx := context.Background()

	meta, err := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "  检验单元数据  ", Definition: testDefinition()})
	if err != nil {
		t.Fatalf("create metadata: %v", err)
	}
	if meta.ID == "" || meta.Revision != 1 || meta.Kind != domain.KindMetadata || meta.Name != "检验单元数据" {
		t.Fatalf("unexpected created draft: %+v", meta)
	}
	if meta.CreatedBy != actorA || meta.UpdatedBy != actorA || meta.LeaseOwner != "" {
		t.Fatalf("unexpected ownership/lease: %+v", meta)
	}
	if meta.Definition["namespace"] != "design_demo" {
		t.Fatalf("definition not preserved: %+v", meta.Definition)
	}

	flow, err := svc.Create(ctx, actorA, CreateInput{
		Kind: domain.KindWorkflow, Name: "复核流程",
		Definition: map[string]any{"resourceId": "r1", "states": []any{}},
	})
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}

	got, err := svc.Get(ctx, actorA, meta.ID)
	if err != nil || got.ID != meta.ID {
		t.Fatalf("get: %+v %v", got, err)
	}
	all, err := svc.List(ctx, actorA, "")
	if err != nil || len(all) != 2 {
		t.Fatalf("list all: %d %v", len(all), err)
	}
	metas, err := svc.List(ctx, actorA, domain.KindMetadata)
	if err != nil || len(metas) != 1 || metas[0].ID != meta.ID {
		t.Fatalf("list metadata: %+v %v", metas, err)
	}
	flows, err := svc.List(ctx, actorA, domain.KindWorkflow)
	if err != nil || len(flows) != 1 || flows[0].ID != flow.ID {
		t.Fatalf("list workflow: %+v %v", flows, err)
	}
}

func TestDraftValidation(t *testing.T) {
	svc := newTestService(newFakeRepo())
	ctx := context.Background()

	cases := []struct {
		name  string
		input CreateInput
	}{
		{"unsupported kind", CreateInput{Kind: "report", Name: "x", Definition: testDefinition()}},
		{"empty name", CreateInput{Kind: domain.KindMetadata, Name: "   ", Definition: testDefinition()}},
		{"name too long", CreateInput{Kind: domain.KindMetadata, Name: strings.Repeat("长", MaxNameLength+1), Definition: testDefinition()}},
		{"nil definition", CreateInput{Kind: domain.KindMetadata, Name: "x", Definition: nil}},
		{"definition too large", CreateInput{Kind: domain.KindMetadata, Name: "x", Definition: map[string]any{"blob": strings.Repeat("a", MaxDefinitionBytes+1)}}},
	}
	for _, tc := range cases {
		if _, err := svc.Create(ctx, actorA, tc.input); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", tc.name, err)
		}
	}

	if _, err := svc.List(ctx, actorA, "report"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("list invalid kind: want ErrInvalid, got %v", err)
	}

	created, err := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "正常", Definition: testDefinition()})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.Save(ctx, actorA, created.ID, SaveInput{Name: "", Definition: testDefinition(), BaseRevision: 1}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("save empty name: want ErrInvalid, got %v", err)
	}
	if _, err := svc.Save(ctx, actorA, created.ID, SaveInput{Name: "ok", Definition: nil, BaseRevision: 1}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("save nil definition: want ErrInvalid, got %v", err)
	}
	if _, err := svc.Save(ctx, actorA, created.ID, SaveInput{Name: "ok", Definition: testDefinition(), BaseRevision: 0}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("save zero baseRevision: want ErrInvalid, got %v", err)
	}
	// 名称按字符数计：恰好 120 个汉字合法。
	if _, err := svc.Save(ctx, actorA, created.ID, SaveInput{Name: strings.Repeat("长", MaxNameLength), Definition: testDefinition(), BaseRevision: 1}); err != nil {
		t.Errorf("save name at limit: %v", err)
	}
}

func TestSaveRevisionAndConflict(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo)
	ctx := context.Background()

	created, err := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "初始", Definition: testDefinition()})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	updated := testDefinition()
	updated["name"] = "第二版"
	saved, err := svc.Save(ctx, actorA, created.ID, SaveInput{Name: "第二版", Definition: updated, BaseRevision: 1})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if saved.Revision != 2 || saved.Name != "第二版" || saved.Definition["name"] != "第二版" {
		t.Fatalf("unexpected saved draft: %+v", saved)
	}

	// 以过期修订号保存必须冲突，且不覆盖已有内容。
	stale := testDefinition()
	stale["name"] = "过期写入"
	if _, err := svc.Save(ctx, actorB, created.ID, SaveInput{Name: "过期写入", Definition: stale, BaseRevision: 1}); !errors.Is(err, domain.ErrRevisionConflict) {
		t.Fatalf("want ErrRevisionConflict, got %v", err)
	}
	got, _ := svc.Get(ctx, actorA, created.ID)
	if got.Revision != 2 || got.Name != "第二版" {
		t.Fatalf("stale save overwrote draft: %+v", got)
	}

	// 同一基线再次保存仍冲突；使用最新修订号成功。
	if _, err := svc.Save(ctx, actorA, created.ID, SaveInput{Name: "第三版", Definition: testDefinition(), BaseRevision: 2}); err != nil {
		t.Fatalf("save rev 3: %v", err)
	}
	got, _ = svc.Get(ctx, actorA, created.ID)
	if got.Revision != 3 || got.UpdatedBy != actorA {
		t.Fatalf("unexpected revision after save: %+v", got)
	}
}

func TestLeaseLifecycleAndExpiry(t *testing.T) {
	repo := newFakeRepo()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc := NewService(repo, WithNow(func() time.Time { return now }))
	ctx := context.Background()

	created, err := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "协作", Definition: testDefinition()})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	leased, err := svc.AcquireLease(ctx, actorA, created.ID)
	if err != nil {
		t.Fatalf("acquire lease A: %v", err)
	}
	wantExpiry := now.Add(DefaultLeaseTTL)
	if leased.LeaseOwner != actorA || leased.LeaseExpiresAt == nil || !leased.LeaseExpiresAt.Equal(wantExpiry) {
		t.Fatalf("unexpected lease: %+v", leased)
	}
	// 持有者续租会顺延到期时间。
	now = now.Add(30 * time.Second)
	renewed, err := svc.AcquireLease(ctx, actorA, created.ID)
	if err != nil || renewed.LeaseOwner != actorA || !renewed.LeaseExpiresAt.Equal(now.Add(DefaultLeaseTTL)) {
		t.Fatalf("renew lease: %+v %v", renewed, err)
	}

	if _, err := svc.AcquireLease(ctx, actorB, created.ID); !errors.Is(err, domain.ErrLeaseHeld) {
		t.Fatalf("B acquire while A holds: want ErrLeaseHeld, got %v", err)
	}
	if _, err := svc.Save(ctx, actorB, created.ID, SaveInput{Name: "B", Definition: testDefinition(), BaseRevision: 1}); !errors.Is(err, domain.ErrLeaseHeld) {
		t.Fatalf("B save while A holds: want ErrLeaseHeld, got %v", err)
	}
	if err := svc.Delete(ctx, actorB, created.ID); !errors.Is(err, domain.ErrLeaseHeld) {
		t.Fatalf("B delete while A holds: want ErrLeaseHeld, got %v", err)
	}
	// 持有者本人可保存，且保存不会清除租约。
	if _, err := svc.Save(ctx, actorA, created.ID, SaveInput{Name: "A 保存", Definition: testDefinition(), BaseRevision: 1}); err != nil {
		t.Fatalf("A save: %v", err)
	}
	got, _ := svc.Get(ctx, actorA, created.ID)
	if got.LeaseOwner != actorA || got.Revision != 2 {
		t.Fatalf("lease should remain after owner save: %+v", got)
	}

	// 释放后他人可获取。
	if err := svc.ReleaseLease(ctx, actorA, created.ID); err != nil {
		t.Fatalf("release A: %v", err)
	}
	// 非持有者释放为空操作。
	if err := svc.ReleaseLease(ctx, actorB, created.ID); err != nil {
		t.Fatalf("release by non-owner: %v", err)
	}
	if _, err := svc.AcquireLease(ctx, actorB, created.ID); err != nil {
		t.Fatalf("B acquire after release: %v", err)
	}

	// 到期后：Get 不再展示租约，任何人都能接管并保存。
	now = now.Add(DefaultLeaseTTL + time.Second)
	got, _ = svc.Get(ctx, actorA, created.ID)
	if got.LeaseOwner != "" || got.LeaseExpiresAt != nil {
		t.Fatalf("expired lease should be hidden: %+v", got)
	}
	if _, err := svc.Save(ctx, actorA, created.ID, SaveInput{Name: "A 接管保存", Definition: testDefinition(), BaseRevision: 2}); err != nil {
		t.Fatalf("A save after expiry: %v", err)
	}
	taken, err := svc.AcquireLease(ctx, actorA, created.ID)
	if err != nil || taken.LeaseOwner != actorA || !taken.LeaseExpiresAt.Equal(now.Add(DefaultLeaseTTL)) {
		t.Fatalf("A takeover after expiry: %+v %v", taken, err)
	}
}

func TestSaveAllowsWhenLeaseExpiredWithoutAcquire(t *testing.T) {
	repo := newFakeRepo()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc := NewService(repo, WithNow(func() time.Time { return now }), WithLeaseTTL(10*time.Second))
	ctx := context.Background()
	d, _ := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "x", Definition: testDefinition()})
	if _, err := svc.AcquireLease(ctx, actorB, d.ID); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	now = now.Add(11 * time.Second)
	if _, err := svc.Save(ctx, actorA, d.ID, SaveInput{Name: "y", Definition: testDefinition(), BaseRevision: 1}); err != nil {
		t.Fatalf("save after lease expiry: %v", err)
	}
}

func TestDeleteAndMissing(t *testing.T) {
	svc := newTestService(newFakeRepo())
	ctx := context.Background()

	if _, err := svc.Get(ctx, actorA, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("get missing: %v", err)
	}
	if _, err := svc.Save(ctx, actorA, "missing", SaveInput{Name: "x", Definition: testDefinition(), BaseRevision: 1}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("save missing: %v", err)
	}
	if _, err := svc.AcquireLease(ctx, actorA, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("acquire missing: %v", err)
	}
	if err := svc.Delete(ctx, actorA, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete missing: %v", err)
	}
	if err := svc.ReleaseLease(ctx, actorA, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("release missing: %v", err)
	}

	created, err := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindWorkflow, Name: "临时", Definition: map[string]any{}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.Delete(ctx, actorA, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.Get(ctx, actorA, created.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
}

func TestForbiddenWithoutPermission(t *testing.T) {
	repo := newFakeRepo()
	deny := &fakeAuthorizer{err: errors.New("permission design.manage denied")}
	svc := newTestService(repo, WithAuthorizer(deny))
	ctx := context.Background()

	created, err := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "x", Definition: testDefinition()})
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("create: want ErrForbidden, got %v", err)
	}
	// 直接写入仓储以验证其余方法的门禁。
	seed := domain.Draft{ID: "d1", Kind: domain.KindMetadata, Name: "seed", Definition: testDefinition(), Revision: 1, CreatedBy: actorA, UpdatedBy: actorA}
	if err := repo.Create(ctx, seed); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := svc.List(ctx, actorA, ""); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("list: %v", err)
	}
	if _, err := svc.Get(ctx, actorA, "d1"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("get: %v", err)
	}
	if _, err := svc.Save(ctx, actorA, "d1", SaveInput{Name: "x", Definition: testDefinition(), BaseRevision: 1}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("save: %v", err)
	}
	if err := svc.Delete(ctx, actorA, created.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("delete: %v", err)
	}
	if _, err := svc.AcquireLease(ctx, actorA, "d1"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("acquire: %v", err)
	}
	if err := svc.ReleaseLease(ctx, actorA, "d1"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("release: %v", err)
	}
	if len(deny.calls) != 7 {
		t.Errorf("authorizer should be consulted for every operation, got %d calls", len(deny.calls))
	}
	for _, action := range deny.actions {
		if action != PermissionManage {
			t.Errorf("unexpected permission action %q", action)
		}
	}

	// 放行时记录主体并按 design.manage 判定。
	allow := &fakeAuthorizer{}
	svc = newTestService(repo, WithAuthorizer(allow))
	if _, err := svc.Get(ctx, actorB, "d1"); err != nil {
		t.Fatalf("get with permission: %v", err)
	}
	if len(allow.calls) != 1 || allow.calls[0] != actorB || allow.actions[0] != PermissionManage {
		t.Fatalf("unexpected authorizer calls: %+v %+v", allow.calls, allow.actions)
	}
}

func TestAuditRecordsDesignActions(t *testing.T) {
	recorder := &fakeAudit{}
	svc := newTestService(newFakeRepo(), WithAuditWriter(recorder))
	ctx := context.Background()
	created, err := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "审计", Definition: testDefinition()})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.Save(ctx, actorA, created.ID, SaveInput{Name: "审计2", Definition: testDefinition(), BaseRevision: 1}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := svc.Delete(ctx, actorA, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(recorder.records) != 3 {
		t.Fatalf("want 3 audit records, got %d", len(recorder.records))
	}
	wantActions := []string{"design.draft.create", "design.draft.save", "design.draft.delete"}
	for i, r := range recorder.records {
		if r.Action != wantActions[i] || r.ResourceKind != "mw_design_draft" || r.ResourceID != created.ID || r.PrincipalID != actorA {
			t.Errorf("record %d unexpected: %+v", i, r)
		}
		if r.Effect != audit.EffectAllow || r.ID == "" || r.Timestamp.IsZero() {
			t.Errorf("record %d missing envelope fields: %+v", i, r)
		}
	}

	// 审计写入失败不影响草稿操作。
	failing := &fakeAudit{err: errors.New("audit down")}
	svc = newTestService(newFakeRepo(), WithAuditWriter(failing))
	if _, err := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindWorkflow, Name: "容错", Definition: map[string]any{}}); err != nil {
		t.Fatalf("audit failure should not fail create: %v", err)
	}
}
