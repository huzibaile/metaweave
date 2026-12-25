package dms_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	domaindms "github.com/huzibaile/metaweave/internal/domain/dms"
)

const searchActor = "11111111-1111-4111-8111-111111111111"

type actionAuthorizer map[string]bool

func (a actionAuthorizer) Authorize(_ context.Context, _ string, action string) error {
	if a[action] {
		return nil
	}
	return domaindms.ErrForbidden
}

func searchProject(t *testing.T, svc *appdms.Service, name string) domaindms.Node {
	t.Helper()
	node, err := svc.CreateNode(context.Background(), appdms.CreateNodeInput{Actor: searchActor, Type: domaindms.NodeProject, Name: name})
	if err != nil {
		t.Fatalf("create project node: %v", err)
	}
	return *node
}

func searchDocument(t *testing.T, svc *appdms.Service, nodeID, title, templateID string) domaindms.Document {
	t.Helper()
	doc, err := svc.CreateDocument(context.Background(), appdms.CreateDocumentInput{
		Actor: searchActor, NodeID: nodeID, DocType: "需求规格说明书", Title: title, TemplateID: templateID,
	})
	if err != nil {
		t.Fatalf("create document %q: %v", title, err)
	}
	return *doc
}

func uploadSearchBlob(t *testing.T, svc *appdms.Service, docID, filename, contentType, content string) domaindms.Version {
	t.Helper()
	version, err := svc.UploadVersion(context.Background(), docID, appdms.UploadVersionInput{
		Actor: searchActor, Filename: filename, ContentType: contentType, Label: "检索测试", Reader: strings.NewReader(content),
	})
	if err != nil {
		t.Fatalf("upload %s: %v", filename, err)
	}
	return *version
}

func mustSearch(t *testing.T, svc *appdms.Service, query string, limit int) []domaindms.SearchHit {
	t.Helper()
	hits, err := svc.SearchDocuments(context.Background(), query, limit, searchActor)
	if err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	return hits
}

func TestSearchIndexFollowsCurrentVersion(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newService(t)
	node := searchProject(t, svc, "检索项目")
	doc := searchDocument(t, svc, node.ID, "接口设计规格", "")

	v1 := uploadSearchBlob(t, svc, doc.ID, "plan.md", "text/markdown", "# 第一章 项目验收标准\n本次交付包含接口设计与回归验证，接口清单见附录。")
	hits := mustSearch(t, svc, "验收", 0)
	if len(hits) != 1 {
		t.Fatalf("expected one hit for 验收, got %d", len(hits))
	}
	hit := hits[0]
	if hit.DocumentID != doc.ID || hit.NodeID != node.ID || hit.NodeName != node.Name || hit.Title != doc.Title {
		t.Fatalf("unexpected hit identity: %+v", hit)
	}
	if hit.CurrentVersion != 1 || hit.IndexStatus != domaindms.IndexOK || hit.State != domaindms.StateEditing || hit.DocType != "需求规格说明书" {
		t.Fatalf("unexpected hit metadata: %+v", hit)
	}
	if hit.MatchedIn != appdms.MatchContent {
		t.Fatalf("验收 should match content only, got %q", hit.MatchedIn)
	}
	if !strings.Contains(hit.Snippet, "验收") || !strings.Contains(hit.Snippet, "…") && len([]rune(hit.Snippet)) > 60 {
		t.Fatalf("unexpected snippet: %q", hit.Snippet)
	}

	// 标题与正文同时命中时标记为 both。
	hits = mustSearch(t, svc, "接口设计", 0)
	if len(hits) != 1 || hits[0].MatchedIn != appdms.MatchBoth {
		t.Fatalf("expected both match, got %+v", hits)
	}
	// 仅标题命中。
	hits = mustSearch(t, svc, "规格", 0)
	if len(hits) != 1 || hits[0].MatchedIn != appdms.MatchTitle || hits[0].Snippet != "" {
		t.Fatalf("expected title-only match, got %+v", hits)
	}
	// 单个汉字走子串兜底。
	hits = mustSearch(t, svc, "验", 0)
	if len(hits) != 1 || hits[0].MatchedIn != appdms.MatchContent {
		t.Fatalf("single-han query should hit content, got %+v", hits)
	}
	if got := mustSearch(t, svc, "不存在的词", 0); len(got) != 0 {
		t.Fatalf("unexpected hits: %+v", got)
	}

	// 新版本覆盖索引：旧正文不再命中，新正文可命中。
	v2 := uploadSearchBlob(t, svc, doc.ID, "plan.txt", "text/plain", "第二版说明：预算审批流程改为线上办理。")
	if v2.VersionNo != 2 {
		t.Fatalf("expected v2, got v%d", v2.VersionNo)
	}
	if got := mustSearch(t, svc, "回归验证", 0); len(got) != 0 {
		t.Fatalf("old version content should not match after v2, got %+v", got)
	}
	hits = mustSearch(t, svc, "预算", 0)
	if len(hits) != 1 || hits[0].CurrentVersion != 2 || hits[0].MatchedIn != appdms.MatchContent || !strings.Contains(hits[0].Snippet, "预算") {
		t.Fatalf("unexpected v2 hit: %+v", hits)
	}
	if idx := repo.indexes[doc.ID]; idx == nil || idx.VersionNo != 2 || idx.SHA256 != v2.SHA256 || idx.Status != domaindms.IndexOK {
		t.Fatalf("unexpected stored index after v2: %+v", idx)
	}

	// 回滚产生新版本，索引跟随回滚后的内容。
	rolled, err := svc.Rollback(ctx, doc.ID, 1, "恢复初版结构", searchActor)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rolled.VersionNo != 3 {
		t.Fatalf("expected v3, got v%d", rolled.VersionNo)
	}
	if got := mustSearch(t, svc, "预算审批", 0); len(got) != 0 {
		t.Fatalf("v2 content should disappear after rollback, got %+v", got)
	}
	hits = mustSearch(t, svc, "验收标准", 0)
	if len(hits) != 1 || hits[0].CurrentVersion != 3 || hits[0].IndexStatus != domaindms.IndexOK {
		t.Fatalf("unexpected rollback hit: %+v", hits)
	}
	if idx := repo.indexes[doc.ID]; idx == nil || idx.VersionNo != 3 || idx.SHA256 != rolled.SHA256 {
		t.Fatalf("index did not follow rollback: %+v", idx)
	}
	if v1.SHA256 != rolled.SHA256 {
		t.Fatalf("rollback should reuse v1 blob hash")
	}
}

func TestSearchIndexesTemplateInitialContent(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newService(t)
	node := searchProject(t, svc, "模板项目")
	tpl, err := svc.CreateTemplate(ctx, "需求规格说明书", "带背景的模板", searchActor)
	if err != nil {
		t.Fatalf("create template: %v", err)
	}
	if _, err := svc.UploadTemplateVersion(ctx, tpl.ID, "template.md", "text/markdown", strings.NewReader("# 模板正文：需求背景与范围说明"), searchActor); err != nil {
		t.Fatalf("upload template version: %v", err)
	}
	doc := searchDocument(t, svc, node.ID, "支付需求", tpl.ID)
	if doc.CurrentVersion != 1 {
		t.Fatalf("template doc should start at v1, got v%d", doc.CurrentVersion)
	}
	if idx := repo.indexes[doc.ID]; idx == nil || idx.VersionNo != 1 || idx.Status != domaindms.IndexOK {
		t.Fatalf("template initial version should be indexed: %+v", idx)
	}
	hits := mustSearch(t, svc, "需求背景", 0)
	if len(hits) != 1 || hits[0].DocumentID != doc.ID || hits[0].MatchedIn != appdms.MatchContent || !strings.Contains(hits[0].Snippet, "需求背景") {
		t.Fatalf("template content should be searchable: %+v", hits)
	}

	uploadSearchBlob(t, svc, doc.ID, "custom.txt", "text/plain", "自定义正文，不再沿用模板背景。")
	if got := mustSearch(t, svc, "需求背景", 0); len(got) != 0 {
		t.Fatalf("template content should not match after custom upload, got %+v", got)
	}
	if hits := mustSearch(t, svc, "自定义正文", 0); len(hits) != 1 || hits[0].CurrentVersion != 2 {
		t.Fatalf("custom content should be searchable, got %+v", hits)
	}
}

func TestSearchIndexStatusHandling(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newService(t)
	node := searchProject(t, svc, "状态项目")
	doc := searchDocument(t, svc, node.ID, "归档扫描件", "")

	uploadSearchBlob(t, svc, doc.ID, "v1.txt", "text/plain", "旧版唯一词条只存在于历史版本")
	// 不支持提取的二进制类型：标题仍可搜，内容不可搜。
	uploadSearchBlob(t, svc, doc.ID, "scan.bin", "application/octet-stream", "不可提取的秘密文本")
	if idx := repo.indexes[doc.ID]; idx == nil || idx.Status != domaindms.IndexUnsupported || idx.VersionNo != 2 || len(idx.Tokens) != 0 || idx.ContentText != "" {
		t.Fatalf("unsupported upload should clear index content: %+v", idx)
	}
	if got := mustSearch(t, svc, "不可提取", 0); len(got) != 0 {
		t.Fatalf("binary payload must not be searchable: %+v", got)
	}
	if got := mustSearch(t, svc, "唯一词条", 0); len(got) != 0 {
		t.Fatalf("stale version content must not be searchable: %+v", got)
	}
	hits := mustSearch(t, svc, "归档", 0)
	if len(hits) != 1 || hits[0].MatchedIn != appdms.MatchTitle || hits[0].IndexStatus != domaindms.IndexUnsupported || hits[0].CurrentVersion != 2 {
		t.Fatalf("title should stay searchable for unsupported index: %+v", hits)
	}

	// 损坏的 docx：提取失败标记 failed。
	uploadSearchBlob(t, svc, doc.ID, "broken.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "not a zip archive 损坏内容")
	if idx := repo.indexes[doc.ID]; idx == nil || idx.Status != domaindms.IndexFailed {
		t.Fatalf("broken docx should be marked failed: %+v", idx)
	}
	hits = mustSearch(t, svc, "归档", 0)
	if len(hits) != 1 || hits[0].IndexStatus != domaindms.IndexFailed || hits[0].CurrentVersion != 3 {
		t.Fatalf("title should stay searchable for failed index: %+v", hits)
	}
	if got := mustSearch(t, svc, "损坏内容", 0); len(got) != 0 {
		t.Fatalf("failed extraction must not index raw bytes: %+v", got)
	}

	// 只有空白与标点的文本：empty。
	uploadSearchBlob(t, svc, doc.ID, "blank.txt", "text/plain", " \n\t ！！！ \n")
	hits = mustSearch(t, svc, "归档", 0)
	if len(hits) != 1 || hits[0].IndexStatus != domaindms.IndexEmpty || hits[0].CurrentVersion != 4 {
		t.Fatalf("blank text should be marked empty: %+v", hits)
	}
	if got := mustSearch(t, svc, "xyz", 0); len(got) != 0 {
		t.Fatalf("unexpected hit: %+v", got)
	}

	// 输入校验。
	if _, err := svc.SearchDocuments(ctx, "   ", 0, searchActor); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("blank query should be invalid, got %v", err)
	}
	if _, err := svc.SearchDocuments(ctx, "！？,.", 0, searchActor); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("punctuation query should be invalid, got %v", err)
	}
	if _, err := svc.SearchDocuments(ctx, strings.Repeat("长", 201), 0, searchActor); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("overlong query should be invalid, got %v", err)
	}
	if _, err := svc.SearchDocuments(ctx, strings.Repeat("长", 200), 0, searchActor); err != nil {
		t.Fatalf("200-rune query should be accepted: %v", err)
	}
}

func TestSearchPermissionAndReindex(t *testing.T) {
	ctx := context.Background()
	svc, _, audit := newService(t)
	node := searchProject(t, svc, "权限项目")
	doc := searchDocument(t, svc, node.ID, "权限检索文档", "")
	uploadSearchBlob(t, svc, doc.ID, "note.txt", "text/plain", "权限检索正文包含机密关键词")
	binDoc := searchDocument(t, svc, node.ID, "二进制附件", "")
	uploadSearchBlob(t, svc, binDoc.ID, "raw.bin", "application/octet-stream", "binary")
	searchDocument(t, svc, node.ID, "尚未上传版本", "")

	// 仅给读取权限：检索可用，重建索引被拒。
	svc.SetAuthorizer(actionAuthorizer{appdms.ActionRead: true})
	if got := mustSearch(t, svc, "机密关键词", 0); len(got) != 1 {
		t.Fatalf("read action should allow search, got %+v", got)
	}
	if _, err := svc.ReindexSearch(ctx, searchActor); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("reindex must require admin, got %v", err)
	}
	if audit.count("dms.search.reindex") != 0 {
		t.Fatalf("denied reindex must not write audit: %v", audit.actions())
	}

	// 无读取权限：检索被拒绝。
	svc.SetAuthorizer(actionAuthorizer{appdms.ActionWrite: true, appdms.ActionAdmin: true})
	if _, err := svc.SearchDocuments(ctx, "机密关键词", 0, searchActor); !errors.Is(err, domaindms.ErrForbidden) {
		t.Fatalf("search must require read action, got %v", err)
	}

	// 只有 admin：重建索引成功并写审计；统计跳过无版本文档并区分 unsupported。
	report, err := svc.ReindexSearch(ctx, searchActor)
	if err != nil {
		t.Fatalf("reindex: %v", err)
	}
	if report.Total != 3 || report.Indexed != 1 || report.Unsupported != 1 || report.Empty != 0 || report.Failed != 0 || report.Skipped != 1 {
		t.Fatalf("unexpected reindex report: %+v", report)
	}
	if audit.count("dms.search.reindex") != 1 {
		t.Fatalf("reindex should write one audit record, got %v", audit.actions())
	}
}

func TestSearchLimitDefaultsAndCap(t *testing.T) {
	svc, _, _ := newService(t)
	node := searchProject(t, svc, "数量项目")
	for i := 0; i < 55; i++ {
		searchDocument(t, svc, node.ID, fmt.Sprintf("预算方案 %02d", i), "")
	}
	if got := mustSearch(t, svc, "预算方案", 0); len(got) != 20 {
		t.Fatalf("limit 0 should default to 20, got %d", len(got))
	}
	if got := mustSearch(t, svc, "预算方案", -3); len(got) != 20 {
		t.Fatalf("negative limit should default to 20, got %d", len(got))
	}
	if got := mustSearch(t, svc, "预算方案", 5); len(got) != 5 {
		t.Fatalf("limit 5 should return 5, got %d", len(got))
	}
	if got := mustSearch(t, svc, "预算方案", 999); len(got) != 50 {
		t.Fatalf("limit above cap should be clamped to 50, got %d", len(got))
	}
}
