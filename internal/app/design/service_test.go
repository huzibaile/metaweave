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
	mu       sync.Mutex
	drafts   map[string]domain.Draft
	presence map[string]map[string]domain.Editor // draftID -> principalID -> editor (LastSeenAt)
	expires  map[string]time.Time                // "draftID\x00principalID" -> expiry
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		drafts:   map[string]domain.Draft{},
		presence: map[string]map[string]domain.Editor{},
		expires:  map[string]time.Time{},
	}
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
	if _, ok := f.drafts[id]; !ok {
		return domain.ErrNotFound
	}
	delete(f.drafts, id)
	return nil
}

func (f *fakeRepo) TouchPresence(_ context.Context, id, actor string, now, expiresAt time.Time) (domain.Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.drafts[id]
	if !ok {
		return domain.Draft{}, domain.ErrNotFound
	}
	if f.presence[id] == nil {
		f.presence[id] = map[string]domain.Editor{}
	}
	f.presence[id][actor] = domain.Editor{PrincipalID: actor, LastSeenAt: now}
	f.expires[id+"\x00"+actor] = expiresAt
	return d, nil
}

func (f *fakeRepo) ReleasePresence(_ context.Context, id, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.drafts[id]; !ok {
		return domain.ErrNotFound
	}
	delete(f.presence[id], actor)
	delete(f.expires, id+"\x00"+actor)
	return nil
}

func (f *fakeRepo) ListPresence(_ context.Context, id string, now time.Time) ([]domain.Editor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.Editor, 0)
	for principal, e := range f.presence[id] {
		if f.expires[id+"\x00"+principal].After(now) {
			out = append(out, e)
		}
	}
	return out, nil
}

type fakeAuthorizer struct {
	mu      sync.Mutex
	calls   []string
	actions []string
	err     error
	// allow 非空时按动作集合判定（在集合内放行，否则拒绝）；为空时沿用 err。
	allow map[string]bool
}

func (f *fakeAuthorizer) Authorize(_ context.Context, principalID, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, principalID)
	f.actions = append(f.actions, action)
	if f.allow != nil {
		if f.allow[action] {
			return nil
		}
		return errors.New("permission " + action + " denied")
	}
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
	if meta.CreatedBy != actorA || meta.UpdatedBy != actorA || len(meta.Editors) != 0 {
		t.Fatalf("unexpected ownership/editors: %+v", meta)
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

// TestPresenceAndSharedEditing 验证多人协作：在线心跳按人记录、互不排他、到期自动消失；
// 同时编辑时由 revision 乐观锁给出冲突，而不是租约拒绝。
func TestPresenceAndSharedEditing(t *testing.T) {
	repo := newFakeRepo()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc := NewService(repo, WithNow(func() time.Time { return now }))
	ctx := context.Background()

	created, err := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "协作", Definition: testDefinition()})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	joined, err := svc.TouchPresence(ctx, actorA, created.ID)
	if err != nil {
		t.Fatalf("presence A: %v", err)
	}
	if len(joined.Editors) != 1 || joined.Editors[0].PrincipalID != actorA || !joined.Editors[0].LastSeenAt.Equal(now) {
		t.Fatalf("unexpected editors after A joins: %+v", joined.Editors)
	}
	// 心跳会刷新最后活跃时间（并顺延在线状态到期时间）。
	now = now.Add(30 * time.Second)
	renewed, err := svc.TouchPresence(ctx, actorA, created.ID)
	if err != nil || len(renewed.Editors) != 1 || !renewed.Editors[0].LastSeenAt.Equal(now) {
		t.Fatalf("renew presence: %+v %v", renewed.Editors, err)
	}

	// B 也可以加入，两人同时在线（不排他）。
	both, err := svc.TouchPresence(ctx, actorB, created.ID)
	if err != nil || len(both.Editors) != 2 {
		t.Fatalf("B join while A is online: %+v %v", both.Editors, err)
	}
	// A 的在线状态在续期后仍有效（此时距首次心跳 35s > 30s 的测试 TTL 不适用，默认 TTL 60s）。
	got, _ := svc.Get(ctx, actorA, created.ID)
	if len(got.Editors) != 2 {
		t.Fatalf("both editors should still be visible: %+v", got.Editors)
	}
	// B 基于当前修订号保存成功（无需获取任何锁）。
	saved, err := svc.Save(ctx, actorB, created.ID, SaveInput{Name: "B 保存", Definition: testDefinition(), BaseRevision: 1})
	if err != nil || saved.Revision != 2 {
		t.Fatalf("B save while A online: %+v %v", saved, err)
	}
	// A 仍停留在旧修订号：保存得到 ErrRevisionConflict，由前端选择重新加载或覆盖。
	if _, err := svc.Save(ctx, actorA, created.ID, SaveInput{Name: "A 保存", Definition: testDefinition(), BaseRevision: 1}); !errors.Is(err, domain.ErrRevisionConflict) {
		t.Fatalf("A stale save: want ErrRevisionConflict, got %v", err)
	}
	got, _ = svc.Get(ctx, actorA, created.ID)
	if got.Revision != 2 || got.UpdatedBy != actorB {
		t.Fatalf("draft should carry B's save: %+v", got)
	}

	// 释放只移除本人；幂等。
	if err := svc.ReleasePresence(ctx, actorA, created.ID); err != nil {
		t.Fatalf("release A: %v", err)
	}
	if err := svc.ReleasePresence(ctx, actorA, created.ID); err != nil {
		t.Fatalf("release A again: %v", err)
	}
	got, _ = svc.Get(ctx, actorA, created.ID)
	if len(got.Editors) != 1 || got.Editors[0].PrincipalID != actorB {
		t.Fatalf("only B should remain online: %+v", got.Editors)
	}

	// 到期后：Get 不再展示过期的在线状态。
	now = now.Add(DefaultPresenceTTL + time.Second)
	got, _ = svc.Get(ctx, actorA, created.ID)
	if len(got.Editors) != 0 {
		t.Fatalf("expired editors should be hidden: %+v", got.Editors)
	}
	rejoined, err := svc.TouchPresence(ctx, actorA, created.ID)
	if err != nil || len(rejoined.Editors) != 1 || rejoined.Editors[0].PrincipalID != actorA {
		t.Fatalf("A rejoins: %+v %v", rejoined.Editors, err)
	}
}

// TestSaveIgnoresOthersPresence 验证他人正在编辑不阻塞保存（与旧租约模型的关键区别），
// 且在线状态 TTL 可配置。
func TestSaveIgnoresOthersPresence(t *testing.T) {
	repo := newFakeRepo()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc := NewService(repo, WithNow(func() time.Time { return now }), WithPresenceTTL(10*time.Second))
	ctx := context.Background()
	d, _ := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "x", Definition: testDefinition()})
	if _, err := svc.TouchPresence(ctx, actorB, d.ID); err != nil {
		t.Fatalf("presence: %v", err)
	}
	if _, err := svc.Save(ctx, actorA, d.ID, SaveInput{Name: "y", Definition: testDefinition(), BaseRevision: 1}); err != nil {
		t.Fatalf("save while B is present: %v", err)
	}
	now = now.Add(11 * time.Second)
	got, _ := svc.Get(ctx, actorA, d.ID)
	if len(got.Editors) != 0 {
		t.Fatalf("configured presence TTL should have expired: %+v", got.Editors)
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
	if _, err := svc.TouchPresence(ctx, actorA, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("presence missing: %v", err)
	}
	if err := svc.Delete(ctx, actorA, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete missing: %v", err)
	}
	if err := svc.ReleasePresence(ctx, actorA, "missing"); !errors.Is(err, domain.ErrNotFound) {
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
	if _, err := svc.TouchPresence(ctx, actorA, "d1"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("presence: %v", err)
	}
	if err := svc.ReleasePresence(ctx, actorA, "d1"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("release: %v", err)
	}
	// 每个操作依次询问细粒度动作与兼容别名 design.manage，两者都被拒绝才拒绝。
	wantActions := []string{
		PermissionWrite, PermissionManage, // Create
		PermissionRead, PermissionManage, // List
		PermissionRead, PermissionManage, // Get
		PermissionWrite, PermissionManage, // Save
		PermissionWrite, PermissionManage, // Delete
		PermissionWrite, PermissionManage, // TouchPresence
		PermissionWrite, PermissionManage, // ReleasePresence
	}
	if len(deny.actions) != len(wantActions) {
		t.Fatalf("authorizer should be consulted for every operation and candidate action, got %d calls (%v)", len(deny.actions), deny.actions)
	}
	for i, action := range wantActions {
		if deny.actions[i] != action {
			t.Errorf("authorizer call %d: want %q, got %q", i, action, deny.actions[i])
		}
		if deny.calls[i] != actorA {
			t.Errorf("authorizer call %d: want actor %q, got %q", i, actorA, deny.calls[i])
		}
	}

	// 放行时记录主体；Get 是查看类操作，首个候选动作是 design.read。
	allow := &fakeAuthorizer{}
	svc = newTestService(repo, WithAuthorizer(allow))
	if _, err := svc.Get(ctx, actorB, "d1"); err != nil {
		t.Fatalf("get with permission: %v", err)
	}
	if len(allow.calls) != 1 || allow.calls[0] != actorB || allow.actions[0] != PermissionRead {
		t.Fatalf("unexpected authorizer calls: %+v %+v", allow.calls, allow.actions)
	}
}

// TestGranularPermissions 验证 ADR-058 的设计器动作拆分：
// design.read 只能查看；design.write 只能变更；design.manage 作为兼容别名放行全部动作。
func TestGranularPermissions(t *testing.T) {
	ctx := context.Background()
	seed := domain.Draft{ID: "d1", Kind: domain.KindMetadata, Name: "seed", Definition: testDefinition(), Revision: 1, CreatedBy: actorA, UpdatedBy: actorA}

	setup := func(allow map[string]bool) (*Service, *fakeAuthorizer) {
		repo := newFakeRepo()
		if err := repo.Create(ctx, seed); err != nil {
			t.Fatalf("seed: %v", err)
		}
		az := &fakeAuthorizer{allow: allow}
		return newTestService(repo, WithAuthorizer(az)), az
	}

	reader, _ := setup(map[string]bool{PermissionRead: true})
	if _, err := reader.List(ctx, actorA, ""); err != nil {
		t.Fatalf("reader list: %v", err)
	}
	if _, err := reader.Get(ctx, actorA, "d1"); err != nil {
		t.Fatalf("reader get: %v", err)
	}
	if _, err := reader.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "只读不可建", Definition: testDefinition()}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("reader create: want ErrForbidden, got %v", err)
	}
	if _, err := reader.Save(ctx, actorA, "d1", SaveInput{Name: "只读不可存", Definition: testDefinition(), BaseRevision: 1}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("reader save: want ErrForbidden, got %v", err)
	}
	if err := reader.Delete(ctx, actorA, "d1"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("reader delete: want ErrForbidden, got %v", err)
	}
	if _, err := reader.TouchPresence(ctx, actorA, "d1"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("reader presence: want ErrForbidden, got %v", err)
	}

	writer, _ := setup(map[string]bool{PermissionWrite: true})
	if _, err := writer.Get(ctx, actorA, "d1"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("writer get without read: want ErrForbidden, got %v", err)
	}
	if _, err := writer.TouchPresence(ctx, actorA, "d1"); err != nil {
		t.Fatalf("writer presence: %v", err)
	}
	if _, err := writer.Save(ctx, actorA, "d1", SaveInput{Name: "可写", Definition: testDefinition(), BaseRevision: 1}); err != nil {
		t.Fatalf("writer save: %v", err)
	}
	if _, err := writer.Save(ctx, actorA, "d1", SaveInput{Name: "旧修订", Definition: testDefinition(), BaseRevision: 1}); !errors.Is(err, domain.ErrRevisionConflict) {
		t.Errorf("writer save stale revision: want conflict, got %v", err)
	}

	legacy, _ := setup(map[string]bool{PermissionManage: true})
	if _, err := legacy.Get(ctx, actorA, "d1"); err != nil {
		t.Fatalf("legacy manage get: %v", err)
	}
	if _, err := legacy.TouchPresence(ctx, actorA, "d1"); err != nil {
		t.Fatalf("legacy manage presence: %v", err)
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

func TestExportImportRoundTripAndValidation(t *testing.T) {
	repo := newFakeRepo()
	audits := &fakeAudit{}
	svc := newTestService(repo, WithAuditWriter(audits))
	ctx := context.Background()
	created, err := svc.Create(ctx, actorA, CreateInput{Kind: domain.KindMetadata, Name: "导出源", Definition: testDefinition()})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	exported, err := svc.Export(ctx, actorA, created.ID)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if exported.Format != ExportFormat || exported.Kind != domain.KindMetadata || exported.Name != "导出源" {
		t.Fatalf("unexpected export envelope: %+v", exported)
	}
	if exported.Definition["namespace"] != "design_demo" {
		t.Fatalf("export definition lost: %+v", exported.Definition)
	}

	// 导入总是创建新草稿：新 ID、修订号 1、导入人归属，原草稿不变。
	imported, err := svc.Import(ctx, actorB, ImportInput{
		Format: exported.Format, Kind: exported.Kind, Name: "  导入副本  ", Definition: exported.Definition,
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if imported.ID == created.ID || imported.Revision != 1 || imported.Name != "导入副本" {
		t.Fatalf("import should create fresh draft: %+v", imported)
	}
	if imported.CreatedBy != actorB || imported.UpdatedBy != actorB {
		t.Fatalf("import ownership wrong: %+v", imported)
	}
	original, _ := repo.Get(ctx, created.ID)
	if original == nil || original.Name != "导出源" || original.Revision != 1 {
		t.Fatalf("original draft mutated: %+v", original)
	}
	listed, _ := repo.List(ctx, "")
	if len(listed) != 2 {
		t.Fatalf("want 2 drafts after import, got %d", len(listed))
	}
	var importAudit *audit.Record
	for i := range audits.records {
		if audits.records[i].Action == "design.draft.import" {
			importAudit = &audits.records[i]
		}
	}
	if importAudit == nil || importAudit.ResourceID != imported.ID || importAudit.PrincipalID != actorB {
		t.Fatalf("import audit missing: %+v", audits.records)
	}
	if importAudit.After["kind"] != "metadata" || importAudit.After["name"] != "导入副本" || importAudit.After["revision"] != 1 {
		t.Fatalf("import audit after: %+v", importAudit.After)
	}

	// 格式、类型、名称与定义校验。
	bad := []ImportInput{
		{Format: "other.v2", Kind: domain.KindMetadata, Name: "x", Definition: testDefinition()},
		{Format: ExportFormat, Kind: "bogus", Name: "x", Definition: testDefinition()},
		{Format: ExportFormat, Kind: domain.KindMetadata, Name: "  ", Definition: testDefinition()},
		{Format: ExportFormat, Kind: domain.KindMetadata, Name: "x", Definition: nil},
	}
	for i, input := range bad {
		if _, err := svc.Import(ctx, actorA, input); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("bad import %d: want ErrInvalid, got %v", i, err)
		}
	}
	if _, err := svc.Export(ctx, actorA, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing export: want ErrNotFound, got %v", err)
	}

	// 权限：只读可导出不可导入；只写不可导出；兼容别名可导入导出。
	setup := func(allow map[string]bool) *Service {
		r := newFakeRepo()
		if err := r.Create(ctx, domain.Draft{ID: "d1", Kind: domain.KindMetadata, Name: "seed", Definition: testDefinition(), Revision: 1, CreatedBy: actorA, UpdatedBy: actorA}); err != nil {
			t.Fatal(err)
		}
		return newTestService(r, WithAuthorizer(&fakeAuthorizer{allow: allow}))
	}
	reader := setup(map[string]bool{PermissionRead: true})
	if _, err := reader.Export(ctx, actorA, "d1"); err != nil {
		t.Fatalf("reader export: %v", err)
	}
	if _, err := reader.Import(ctx, actorA, ImportInput{Format: ExportFormat, Kind: domain.KindMetadata, Name: "x", Definition: testDefinition()}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("reader import: want forbidden, got %v", err)
	}
	writer := setup(map[string]bool{PermissionWrite: true})
	if _, err := writer.Export(ctx, actorA, "d1"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("writer export: want forbidden, got %v", err)
	}
	if _, err := writer.Import(ctx, actorA, ImportInput{Format: ExportFormat, Kind: domain.KindWorkflow, Name: "x", Definition: map[string]any{}}); err != nil {
		t.Fatalf("writer import: %v", err)
	}
	legacy := setup(map[string]bool{PermissionManage: true})
	if _, err := legacy.Export(ctx, actorA, "d1"); err != nil {
		t.Fatalf("legacy export: %v", err)
	}
	if _, err := legacy.Import(ctx, actorA, ImportInput{Format: ExportFormat, Kind: domain.KindMetadata, Name: "x", Definition: testDefinition()}); err != nil {
		t.Fatalf("legacy import: %v", err)
	}
}
