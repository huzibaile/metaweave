//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	postgresdesign "github.com/huzibaile/metaweave/internal/adapter/postgres/design"
	postgresperm "github.com/huzibaile/metaweave/internal/adapter/postgres/permission"
	appdesign "github.com/huzibaile/metaweave/internal/app/design"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	domaindesign "github.com/huzibaile/metaweave/internal/domain/design"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

// designPermChecker 复刻 main.go 中 designPermission 的判定接线。
type designPermChecker struct {
	permissions *permsvc.Service
}

func (p designPermChecker) Authorize(ctx context.Context, principalID, action string) error {
	decision, err := p.permissions.Decide(ctx, principalID, "design", action)
	if err != nil {
		return err
	}
	if !decision.Allowed {
		return errors.New("permission denied")
	}
	return nil
}

// TestDesignDraftRepositoryAndPermission 在真实 PostgreSQL 上验证 DEF-034 草稿持久化：
// 迁移、修订号乐观锁、在线状态、删除约束，以及 design.read/write 细粒度权限与 design.manage 兼容别名门控（ADR-058）。
func TestDesignDraftRepositoryAndPermission(t *testing.T) {
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	ctx := context.Background()

	permService := permsvc.NewService(postgresperm.NewRepository(pool))
	principalA, err := permService.CreatePrincipal(ctx, domainperm.Principal{Name: "Alice", Kind: domainperm.PrincipalKindUser})
	if err != nil {
		t.Fatalf("create principal A: %v", err)
	}
	principalB, err := permService.CreatePrincipal(ctx, domainperm.Principal{Name: "Bob", Kind: domainperm.PrincipalKindUser})
	if err != nil {
		t.Fatalf("create principal B: %v", err)
	}
	outsider, err := permService.CreatePrincipal(ctx, domainperm.Principal{Name: "Outsider", Kind: domainperm.PrincipalKindUser})
	if err != nil {
		t.Fatalf("create outsider: %v", err)
	}
	role, err := permService.CreateRole(ctx, domainperm.Role{Name: "designer"})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if _, err := permService.CreateGrant(ctx, domainperm.Grant{
		RoleID: role.ID, ResourceID: "design", Action: appdesign.PermissionManage, Effect: domainperm.EffectAllow,
	}, "admin"); err != nil {
		t.Fatalf("create design grant: %v", err)
	}
	for _, id := range []string{principalA.ID, principalB.ID} {
		if err := permService.AssignRole(ctx, id, role.ID, "admin"); err != nil {
			t.Fatalf("assign role: %v", err)
		}
	}

	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	svc := appdesign.NewService(
		postgresdesign.NewRepository(pool),
		appdesign.WithAuthorizer(designPermChecker{permissions: permService}),
		appdesign.WithNow(clock),
		appdesign.WithPresenceTTL(60*time.Second),
	)

	// 仅获 design.read 的读者角色：可查看，不可新建/编辑/删除/心跳（ADR-058）。
	readerRole, err := permService.CreateRole(ctx, domainperm.Role{Name: "design_reader"})
	if err != nil {
		t.Fatalf("create reader role: %v", err)
	}
	if _, err := permService.CreateGrant(ctx, domainperm.Grant{
		RoleID: readerRole.ID, ResourceID: "design", Action: appdesign.PermissionRead, Effect: domainperm.EffectAllow,
	}, "admin"); err != nil {
		t.Fatalf("create design.read grant: %v", err)
	}
	reader, err := permService.CreatePrincipal(ctx, domainperm.Principal{Name: "Reader", Kind: domainperm.PrincipalKindUser})
	if err != nil {
		t.Fatalf("create reader: %v", err)
	}
	if err := permService.AssignRole(ctx, reader.ID, readerRole.ID, "admin"); err != nil {
		t.Fatalf("assign reader role: %v", err)
	}

	// 未获 design 授权的主体一律拒绝。
	definition := map[string]any{"namespace": "design_demo", "name": "检验单设计", "resources": []any{map[string]any{"logicalId": "item"}}}
	if _, err := svc.Create(ctx, outsider.ID, appdesign.CreateInput{Kind: domaindesign.KindMetadata, Name: "越权", Definition: definition}); !errors.Is(err, domaindesign.ErrForbidden) {
		t.Fatalf("outsider create: want ErrForbidden, got %v", err)
	}
	if _, err := svc.List(ctx, outsider.ID, ""); !errors.Is(err, domaindesign.ErrForbidden) {
		t.Fatalf("outsider list: want ErrForbidden, got %v", err)
	}

	// 创建 + JSONB 定义往返。
	created, err := svc.Create(ctx, principalA.ID, appdesign.CreateInput{Kind: domaindesign.KindMetadata, Name: "检验单设计", Definition: definition})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID == "" || created.Revision != 1 || created.Kind != domaindesign.KindMetadata || created.Name != "检验单设计" {
		t.Fatalf("unexpected created draft: %+v", created)
	}
	if created.CreatedBy != principalA.ID || created.UpdatedBy != principalA.ID || !created.CreatedAt.Equal(now) || !created.UpdatedAt.Equal(now) {
		t.Fatalf("unexpected create metadata: %+v", created)
	}
	if len(created.Editors) != 0 {
		t.Fatalf("new draft should have no editors: %+v", created)
	}
	if created.Definition["namespace"] != "design_demo" {
		t.Fatalf("definition roundtrip lost data: %+v", created.Definition)
	}
	workflow, err := svc.Create(ctx, principalA.ID, appdesign.CreateInput{
		Kind: domaindesign.KindWorkflow, Name: "检验复核流程",
		Definition: map[string]any{"resourceId": "r1", "states": []any{map[string]any{"code": "pending", "timeoutMinutes": 60}}},
	})
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}

	// 读者可读但不可写；写入者也须有读权限才能查看草稿。
	if got, err := svc.Get(ctx, reader.ID, created.ID); err != nil || got.ID != created.ID {
		t.Fatalf("reader get: %+v %v", got, err)
	}
	if list, err := svc.List(ctx, reader.ID, ""); err != nil || len(list) != 2 {
		t.Fatalf("reader list: %d %v", len(list), err)
	}
	if _, err := svc.Create(ctx, reader.ID, appdesign.CreateInput{Kind: domaindesign.KindMetadata, Name: "越权", Definition: definition}); !errors.Is(err, domaindesign.ErrForbidden) {
		t.Fatalf("reader create: want ErrForbidden, got %v", err)
	}
	if _, err := svc.Save(ctx, reader.ID, created.ID, appdesign.SaveInput{BaseRevision: created.Revision, Name: "改名", Definition: definition}); !errors.Is(err, domaindesign.ErrForbidden) {
		t.Fatalf("reader save: want ErrForbidden, got %v", err)
	}
	if err := svc.Delete(ctx, reader.ID, workflow.ID); !errors.Is(err, domaindesign.ErrForbidden) {
		t.Fatalf("reader delete: want ErrForbidden, got %v", err)
	}
	if _, err := svc.TouchPresence(ctx, reader.ID, created.ID); !errors.Is(err, domaindesign.ErrForbidden) {
		t.Fatalf("reader presence: want ErrForbidden, got %v", err)
	}

	// 读取与列表过滤。
	got, err := svc.Get(ctx, principalB.ID, created.ID)
	if err != nil || got.ID != created.ID || got.Name != "检验单设计" {
		t.Fatalf("get: %+v %v", got, err)
	}
	if _, err := svc.Get(ctx, principalA.ID, "00000000-0000-4000-8000-000000000000"); !errors.Is(err, domaindesign.ErrNotFound) {
		t.Fatalf("get missing: want ErrNotFound, got %v", err)
	}
	all, err := svc.List(ctx, principalA.ID, "")
	if err != nil || len(all) != 2 {
		t.Fatalf("list all: %d %v", len(all), err)
	}
	metas, err := svc.List(ctx, principalA.ID, domaindesign.KindMetadata)
	if err != nil || len(metas) != 1 || metas[0].ID != created.ID {
		t.Fatalf("list metadata: %+v %v", metas, err)
	}
	flows, err := svc.List(ctx, principalA.ID, domaindesign.KindWorkflow)
	if err != nil || len(flows) != 1 || flows[0].ID != workflow.ID {
		t.Fatalf("list workflow: %+v %v", flows, err)
	}
	updated := map[string]any{"namespace": "design_demo", "name": "检验单设计 v2", "resources": []any{}}
	saved, err := svc.Save(ctx, principalA.ID, created.ID, appdesign.SaveInput{Name: "检验单设计 v2", Definition: updated, BaseRevision: 1})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if saved.Revision != 2 || saved.Name != "检验单设计 v2" || !saved.UpdatedAt.Equal(now) || saved.CreatedBy != principalA.ID {
		t.Fatalf("unexpected saved draft: %+v", saved)
	}
	// 过期修订号冲突，且不覆盖已保存内容。
	stale := map[string]any{"namespace": "stale", "resources": []any{}}
	if _, err := svc.Save(ctx, principalB.ID, created.ID, appdesign.SaveInput{Name: "过期写入", Definition: stale, BaseRevision: 1}); !errors.Is(err, domaindesign.ErrRevisionConflict) {
		t.Fatalf("stale save: want ErrRevisionConflict, got %v", err)
	}
	got, _ = svc.Get(ctx, principalA.ID, created.ID)
	if got.Revision != 2 || got.Name != "检验单设计 v2" {
		t.Fatalf("stale save overwrote draft: %+v", got)
	}
	if _, err := svc.Save(ctx, principalA.ID, "00000000-0000-4000-8000-000000000000", appdesign.SaveInput{Name: "x", Definition: updated, BaseRevision: 1}); !errors.Is(err, domaindesign.ErrNotFound) {
		t.Fatalf("save missing: want ErrNotFound, got %v", err)
	}

	// 多人协作：在线状态按人记录、互不排他；保存由 revision 乐观锁保护。
	joined, err := svc.TouchPresence(ctx, principalA.ID, created.ID)
	if err != nil || len(joined.Editors) != 1 || joined.Editors[0].PrincipalID != principalA.ID {
		t.Fatalf("presence A: %+v %v", joined.Editors, err)
	}
	now = now.Add(20 * time.Second)
	both, err := svc.TouchPresence(ctx, principalB.ID, created.ID)
	if err != nil || len(both.Editors) != 2 {
		t.Fatalf("presence B (A still online): %+v %v", both.Editors, err)
	}
	// 心跳续期 A：lastSeenAt 刷新。
	renewed, err := svc.TouchPresence(ctx, principalA.ID, created.ID)
	if err != nil || len(renewed.Editors) != 2 {
		t.Fatalf("renew A: %+v %v", renewed.Editors, err)
	}
	// B 无需任何锁即可基于当前修订号保存。
	third := map[string]any{"namespace": "design_demo", "name": "v3", "resources": []any{}}
	saved, err = svc.Save(ctx, principalB.ID, created.ID, appdesign.SaveInput{Name: "v3", Definition: third, BaseRevision: 2})
	if err != nil || saved.Revision != 3 || saved.UpdatedBy != principalB.ID {
		t.Fatalf("B save while A online: %+v %v", saved, err)
	}
	// A 拿着过期修订号保存 → ErrRevisionConflict，不覆盖 B 的内容。
	if _, err := svc.Save(ctx, principalA.ID, created.ID, appdesign.SaveInput{Name: "stale", Definition: updated, BaseRevision: 2}); !errors.Is(err, domaindesign.ErrRevisionConflict) {
		t.Fatalf("A stale save: want ErrRevisionConflict, got %v", err)
	}
	got, err = svc.Get(ctx, principalA.ID, created.ID)
	if err != nil || got.Revision != 3 || got.Name != "v3" || len(got.Editors) != 2 {
		t.Fatalf("draft should keep B's save and both editors: %+v %v", got, err)
	}
	// 释放只移除本人，幂等。
	if err := svc.ReleasePresence(ctx, principalA.ID, created.ID); err != nil {
		t.Fatalf("release A: %v", err)
	}
	if err := svc.ReleasePresence(ctx, principalA.ID, created.ID); err != nil {
		t.Fatalf("release A again: %v", err)
	}
	got, err = svc.Get(ctx, principalA.ID, created.ID)
	if err != nil || len(got.Editors) != 1 || got.Editors[0].PrincipalID != principalB.ID {
		t.Fatalf("only B should be online: %+v %v", got.Editors, err)
	}
	// 到期后状态自动消失。
	now = now.Add(61 * time.Second)
	got, err = svc.Get(ctx, principalA.ID, created.ID)
	if err != nil || len(got.Editors) != 0 {
		t.Fatalf("expired presence should be hidden: %+v %v", got.Editors, err)
	}
	rejoined, err := svc.TouchPresence(ctx, principalA.ID, created.ID)
	if err != nil || len(rejoined.Editors) != 1 || rejoined.Editors[0].PrincipalID != principalA.ID {
		t.Fatalf("A rejoins after expiry: %+v %v", rejoined.Editors, err)
	}
	// 别人在线时也可以删除（无排他锁）；再次删除返回 ErrNotFound。
	if err := svc.Delete(ctx, principalB.ID, created.ID); err != nil {
		t.Fatalf("delete while A online: %v", err)
	}
	if _, err := svc.Get(ctx, principalA.ID, created.ID); !errors.Is(err, domaindesign.ErrNotFound) {
		t.Fatalf("get after delete: want ErrNotFound, got %v", err)
	}
	if err := svc.Delete(ctx, principalA.ID, created.ID); !errors.Is(err, domaindesign.ErrNotFound) {
		t.Fatalf("delete missing: want ErrNotFound, got %v", err)
	}
	if _, err := svc.TouchPresence(ctx, principalA.ID, created.ID); !errors.Is(err, domaindesign.ErrNotFound) {
		t.Fatalf("presence missing: want ErrNotFound, got %v", err)
	}
	remaining, err := svc.List(ctx, principalA.ID, domaindesign.KindWorkflow)
	if err != nil || len(remaining) != 1 || remaining[0].ID != workflow.ID {
		t.Fatalf("remaining workflow drafts: %+v %v", remaining, err)
	}
	empty, err := svc.List(ctx, principalA.ID, domaindesign.KindMetadata)
	if err != nil || len(empty) != 0 || empty == nil {
		t.Fatalf("empty metadata list should be non-nil empty slice: %#v %v", empty, err)
	}
}
