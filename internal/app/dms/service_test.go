package dms_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	domaindms "github.com/huzibaile/metaweave/internal/domain/dms"
	"github.com/huzibaile/metaweave/internal/platform/blob"
)

func newService(t *testing.T) (*appdms.Service, *fakeRepo, *auditSpy) {
	t.Helper()
	store, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("create blob store: %v", err)
	}
	repo := newFakeRepo()
	audit := &auditSpy{}
	svc := appdms.NewService(repo, store)
	// 测试基座显式关闭强制权限；权限相关用例通过 SetAuthorizer 或 SetEnforcePermissions(true) 单独开启。
	svc.SetEnforcePermissions(false)
	svc.SetAuditWriter(audit)
	return svc, repo, audit
}

func TestNodeTreeAndDocumentLifecycle(t *testing.T) {
	ctx := context.Background()
	svc, _, audit := newService(t)
	const actor = "11111111-1111-4111-8111-111111111111"
	const other = "22222222-2222-4222-8222-222222222222"

	project, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, Type: domaindms.NodeProject, Name: "官网改版"})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	module, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, ParentID: project.ID, Type: domaindms.NodeModule, Name: "用户中心"})
	if err != nil {
		t.Fatalf("create module: %v", err)
	}
	phase, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, ParentID: module.ID, Type: domaindms.NodePhase, Name: "详细设计"})
	if err != nil {
		t.Fatalf("create phase: %v", err)
	}
	if _, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, Type: domaindms.NodePhase, Name: "根阶段"}); err != nil {
		t.Fatalf("root phase should be accepted: %v", err)
	}
	if _, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, ParentID: phase.ID, Type: domaindms.NodeProject, Name: "阶段下的项目"}); err != nil {
		t.Fatalf("any type under any parent should be accepted: %v", err)
	}

	template, err := svc.CreateTemplate(ctx, "需求规格说明书", "SRS 模板", actor)
	if err != nil {
		t.Fatalf("create template: %v", err)
	}
	if _, err := svc.UploadTemplateVersion(ctx, template.ID, "srs.md", "text/markdown", strings.NewReader("# 模板 v1"), actor); err != nil {
		t.Fatalf("upload template version: %v", err)
	}

	doc, err := svc.CreateDocument(ctx, appdms.CreateDocumentInput{
		Actor: actor, NodeID: phase.ID, DocType: "需求规格说明书", Title: "用户中心 SRS", TemplateID: template.ID,
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	if doc.CurrentVersion != 1 {
		t.Fatalf("template document should start at v1, got v%d", doc.CurrentVersion)
	}

	version, err := svc.UploadVersion(ctx, doc.ID, appdms.UploadVersionInput{
		Actor: actor, Filename: "srs-v2.md", ContentType: "text/markdown",
		Label: "补充接口章节", Reader: strings.NewReader("# 文档 v2"),
	})
	if err != nil {
		t.Fatalf("upload version: %v", err)
	}
	if version.VersionNo != 2 || version.BaseVersionNo != 1 {
		t.Fatalf("unexpected version: v%d base %d", version.VersionNo, version.BaseVersionNo)
	}
	base := 1
	if _, err := svc.UploadVersion(ctx, doc.ID, appdms.UploadVersionInput{
		Actor: actor, Filename: "stale.md", BaseVersion: &base, Reader: strings.NewReader("stale"),
	}); !errors.Is(err, domaindms.ErrConflict) {
		t.Fatalf("stale base version should conflict, got %v", err)
	}

	if _, err := svc.Lock(ctx, doc.ID, other); err != nil {
		t.Fatalf("lock by other: %v", err)
	}
	if _, err := svc.UploadVersion(ctx, doc.ID, appdms.UploadVersionInput{
		Actor: actor, Filename: "x.md", Reader: strings.NewReader("x"),
	}); !errors.Is(err, domaindms.ErrLocked) {
		t.Fatalf("upload under another lock should fail, got %v", err)
	}
	if _, err := svc.Unlock(ctx, doc.ID, actor, true); err != nil {
		t.Fatalf("force unlock: %v", err)
	}

	if _, err := svc.Finalize(ctx, doc.ID, actor); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("uploader must not finalize own version, got %v", err)
	}
	if _, err := svc.Finalize(ctx, doc.ID, other); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if _, err := svc.UploadVersion(ctx, doc.ID, appdms.UploadVersionInput{
		Actor: actor, Filename: "after.md", Reader: strings.NewReader("after"),
	}); !errors.Is(err, domaindms.ErrFinalized) {
		t.Fatalf("finalized document should reject upload, got %v", err)
	}
	if _, err := svc.Reopen(ctx, doc.ID, " ", actor); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("reopen without reason should fail, got %v", err)
	}
	reopened, err := svc.Reopen(ctx, doc.ID, "客户补充验收标准", actor)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reopened.State != domaindms.StateEditing || reopened.StatusReason != "客户补充验收标准" {
		t.Fatalf("unexpected reopened document: %+v", reopened)
	}

	rolled, err := svc.Rollback(ctx, doc.ID, 1, "回到初版模板结构", actor)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rolled.VersionNo != 3 || rolled.BaseVersionNo != 2 {
		t.Fatalf("unexpected rollback version: v%d base %d", rolled.VersionNo, rolled.BaseVersionNo)
	}
	version, reader, err := svc.OpenVersion(ctx, doc.ID, 3, actor)
	if err != nil {
		t.Fatalf("open version: %v", err)
	}
	defer reader.Close()
	content, _ := io.ReadAll(reader)
	if version.SHA256 != rolled.SHA256 || !strings.Contains(string(content), "模板 v1") {
		t.Fatalf("rollback should reference template content, got %q", string(content))
	}

	if audit.count("dms.version.upload") == 0 || audit.count("dms.document.finalize") == 0 || audit.count("dms.document.reopen") == 0 {
		t.Fatalf("expected upload/finalize/reopen audit records, got %v", audit.actions())
	}
}

func TestUploadTooLarge(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newService(t)
	svc.SetMaxUpload(8)
	node, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: "a", Type: domaindms.NodeProject, Name: "P"})
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	doc, err := svc.CreateDocument(ctx, appdms.CreateDocumentInput{Actor: "a", NodeID: node.ID, DocType: "T", Title: "D"})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	if _, err := svc.UploadVersion(ctx, doc.ID, appdms.UploadVersionInput{
		Actor: "a", Filename: "big.bin", Reader: strings.NewReader("123456789"),
	}); !errors.Is(err, domaindms.ErrTooLarge) {
		t.Fatalf("oversized upload should fail, got %v", err)
	}
}

func TestDeleteNodeRequiresEmpty(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newService(t)
	node, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: "a", Type: domaindms.NodeProject, Name: "P"})
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	if _, err := svc.CreateDocument(ctx, appdms.CreateDocumentInput{Actor: "a", NodeID: node.ID, DocType: "T", Title: "D"}); err != nil {
		t.Fatalf("create document: %v", err)
	}
	if err := svc.DeleteNode(ctx, node.ID, "a"); !errors.Is(err, domaindms.ErrNodeNotEmpty) {
		t.Fatalf("non-empty node should not be deleted, got %v", err)
	}
}

// auditSpy 记录审计动作。
type auditSpy struct {
	records []domainaudit.Record
}

func (s *auditSpy) Write(_ context.Context, record domainaudit.Record) error {
	s.records = append(s.records, record)
	return nil
}

func (s *auditSpy) count(action string) int {
	n := 0
	for _, record := range s.records {
		if record.Action == action {
			n++
		}
	}
	return n
}

func (s *auditSpy) actions() []string {
	out := make([]string, 0, len(s.records))
	for _, record := range s.records {
		out = append(out, record.Action)
	}
	return out
}

func TestDocumentMultiHomeLinks(t *testing.T) {
	ctx := context.Background()
	svc, _, audit := newService(t)
	const actor = "11111111-1111-4111-8111-111111111111"

	home, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, Type: domaindms.NodeProject, Name: "主归属项目"})
	if err != nil {
		t.Fatalf("create home node: %v", err)
	}
	target, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, Type: domaindms.NodeProject, Name: "引用项目"})
	if err != nil {
		t.Fatalf("create target node: %v", err)
	}
	space, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, Type: domaindms.NodeSpace, Name: "空间不能挂文档"})
	if err != nil {
		t.Fatalf("create space node: %v", err)
	}
	doc, err := svc.CreateDocument(ctx, appdms.CreateDocumentInput{Actor: actor, NodeID: home.ID, DocType: "设计说明", Title: "共享接口设计"})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	if _, err := svc.UploadVersion(ctx, doc.ID, appdms.UploadVersionInput{Actor: actor, Filename: "v1.md", Reader: strings.NewReader("v1")}); err != nil {
		t.Fatalf("upload v1: %v", err)
	}

	if _, err := svc.LinkDocument(ctx, doc.ID, home.ID, actor); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("linking to primary home should be invalid, got %v", err)
	}
	if _, err := svc.LinkDocument(ctx, doc.ID, space.ID, actor); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("linking to space should be invalid, got %v", err)
	}
	first, err := svc.LinkDocument(ctx, doc.ID, target.ID, actor)
	if err != nil {
		t.Fatalf("link document: %v", err)
	}
	second, err := svc.LinkDocument(ctx, doc.ID, target.ID, actor)
	if err != nil {
		t.Fatalf("repeat link should be idempotent: %v", err)
	}
	if first.DocumentID != doc.ID || first.NodeID != target.ID || first.LinkedBy != actor || !first.LinkedAt.Equal(second.LinkedAt) {
		t.Fatalf("unexpected link: %+v / %+v", first, second)
	}
	if audit.count("dms.document.link") != 1 {
		t.Fatalf("repeat link must not duplicate audit, got %d", audit.count("dms.document.link"))
	}

	homeDocs, err := svc.ListDocuments(ctx, home.ID, actor)
	if err != nil || len(homeDocs) != 1 || homeDocs[0].Linked {
		t.Fatalf("home list should contain one direct doc, got %+v err=%v", homeDocs, err)
	}
	linkedDocs, err := svc.ListDocuments(ctx, target.ID, actor)
	if err != nil || len(linkedDocs) != 1 || !linkedDocs[0].Linked || linkedDocs[0].ID != doc.ID {
		t.Fatalf("target list should contain one linked doc, got %+v err=%v", linkedDocs, err)
	}
	if linkedDocs[0].NodeID != home.ID || linkedDocs[0].CurrentVersion != 1 {
		t.Fatalf("linked doc should keep primary home and shared version, got %+v", linkedDocs[0])
	}
	links, err := svc.ListDocumentLinks(ctx, doc.ID, actor)
	if err != nil || len(links) != 1 || links[0].NodeID != target.ID {
		t.Fatalf("unexpected document links: %+v err=%v", links, err)
	}

	// 同一文档全局唯一：从引用入口上传新版本后主归属与引用节点看到同一当前版本。
	if _, err := svc.UploadVersion(ctx, doc.ID, appdms.UploadVersionInput{Actor: actor, Filename: "v2.md", Reader: strings.NewReader("v2")}); err != nil {
		t.Fatalf("upload v2: %v", err)
	}
	linkedDocs, _ = svc.ListDocuments(ctx, target.ID, actor)
	if linkedDocs[0].CurrentVersion != 2 {
		t.Fatalf("linked view should reflect shared version, got v%d", linkedDocs[0].CurrentVersion)
	}
	// 仍有引用时节点不可删除。
	if err := svc.DeleteNode(ctx, target.ID, actor); !errors.Is(err, domaindms.ErrNodeNotEmpty) {
		t.Fatalf("node with references must not be deleted, got %v", err)
	}
	if err := svc.UnlinkDocument(ctx, doc.ID, target.ID, actor); err != nil {
		t.Fatalf("unlink document: %v", err)
	}
	if err := svc.UnlinkDocument(ctx, doc.ID, target.ID, actor); !errors.Is(err, domaindms.ErrNotFound) {
		t.Fatalf("second unlink should be not found, got %v", err)
	}
	if audit.count("dms.document.unlink") != 1 {
		t.Fatalf("expected one unlink audit, got %d", audit.count("dms.document.unlink"))
	}
	linkedDocs, _ = svc.ListDocuments(ctx, target.ID, actor)
	if len(linkedDocs) != 0 {
		t.Fatalf("target list should be empty after unlink, got %+v", linkedDocs)
	}
	if err := svc.DeleteNode(ctx, target.ID, actor); err != nil {
		t.Fatalf("empty node should delete after unlink: %v", err)
	}
	still, err := svc.GetDocument(ctx, doc.ID, actor)
	if err != nil || still.NodeID != home.ID || still.CurrentVersion != 2 {
		t.Fatalf("unlink must not delete or alter document, got %+v err=%v", still, err)
	}
}
