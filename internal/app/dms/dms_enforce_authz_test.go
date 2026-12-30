package dms_test

import (
	"context"
	"errors"
	"testing"

	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	domaindms "github.com/huzibaile/metaweave/internal/domain/dms"
	"github.com/huzibaile/metaweave/internal/platform/blob"
)

type t001Authorizer struct{ allow map[string]bool }

func (a *t001Authorizer) Authorize(ctx context.Context, principalID, action string) error {
	if a.allow[action] {
		return nil
	}
	return errors.New("permission denied")
}

func TestT001DMSDefaultEnforceNilAuthorizerFailsClosed(t *testing.T) {
	store, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("创建 blob 存储失败: %v", err)
	}
	svc := appdms.NewService(newFakeRepo(), store)
	actor := "44444444-4444-4444-4444-444444444444"
	ctx := context.Background()

	if _, err := svc.ListTree(ctx, actor); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("默认强制模式下 authorizer 为 nil 时 ListTree 必须拒绝，实际 err=%v", err)
	}
	if _, err := svc.ListDocuments(ctx, "", actor); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("默认强制模式下 authorizer 为 nil 时 ListDocuments 必须拒绝，实际 err=%v", err)
	}
	if _, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, Type: domaindms.NodeModule, Name: "模块"}); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("默认强制模式下 authorizer 为 nil 时 CreateNode 必须拒绝，实际 err=%v", err)
	}

	svc.SetAuthorizer(&t001Authorizer{allow: map[string]bool{appdms.ActionRead: true}})
	if _, err := svc.ListTree(ctx, actor); err != nil {
		t.Fatalf("授予 dms.read 后 ListTree 应成功，实际 err=%v", err)
	}

	svc.SetAuthorizer(nil)
	if _, err := svc.ListTree(ctx, actor); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("强制模式下将 authorizer 置 nil 后必须 fail-closed，实际 err=%v", err)
	}
}

func TestT001DMSActionPermissionMatrix(t *testing.T) {
	store, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("创建 blob 存储失败: %v", err)
	}
	repo := newFakeRepo()
	svc := appdms.NewService(repo, store)
	authz := &t001Authorizer{allow: map[string]bool{appdms.ActionRead: true}}
	svc.SetAuthorizer(authz)
	actor := "55555555-5555-5555-5555-555555555555"
	ctx := context.Background()

	if _, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, Type: domaindms.NodeModule, Name: "受限模块"}); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("仅有 dms.read 时 CreateNode 应返回 forbidden，实际 %v", err)
	}

	authz.allow[appdms.ActionWrite] = true
	node, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, Type: domaindms.NodeModule, Name: "研发模块"})
	if err != nil {
		t.Fatalf("授予 dms.write 后 CreateNode 应成功，实际 err=%v", err)
	}
	doc, err := svc.CreateDocument(ctx, appdms.CreateDocumentInput{Actor: actor, NodeID: node.ID, DocType: "spec", Title: "设计说明"})
	if err != nil {
		t.Fatalf("授予 dms.write 后 CreateDocument 应成功，实际 err=%v", err)
	}

	if _, err := svc.Finalize(ctx, doc.ID, actor); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("缺少 dms.finalize 时 Finalize 应拒绝，实际 %v", err)
	}
	if err := svc.DeleteNode(ctx, node.ID, actor); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("缺少 dms.admin 时 DeleteNode 应拒绝，实际 %v", err)
	}
	if _, err := svc.Reopen(ctx, doc.ID, "返工", actor); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("缺少 dms.admin 时 Reopen 应拒绝，实际 %v", err)
	}

	authz.allow[appdms.ActionAdmin] = true
	emptyNode, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, Type: domaindms.NodeModule, Name: "空模块"})
	if err != nil {
		t.Fatalf("创建空模块失败: %v", err)
	}
	if err := svc.DeleteNode(ctx, emptyNode.ID, actor); err != nil {
		t.Fatalf("授予 dms.admin 后 DeleteNode 空节点应成功，实际 err=%v", err)
	}
}
