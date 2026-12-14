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
	if _, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, Type: domaindms.NodePhase, Name: "孤立阶段"}); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("root phase should be rejected, got %v", err)
	}
	if _, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: actor, ParentID: phase.ID, Type: domaindms.NodeProject, Name: "反向层级"}); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("coarse child under phase should be rejected, got %v", err)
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
