//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	postgresdms "github.com/huzibaile/metaweave/internal/adapter/postgres/dms"
	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	domaindms "github.com/huzibaile/metaweave/internal/domain/dms"
	"github.com/huzibaile/metaweave/internal/platform/blob"
)

const itestSearchActor = "11111111-1111-4111-8111-111111111111"

func newPostgresDMSService(t *testing.T) *appdms.Service {
	t.Helper()
	testURL := setupTestDatabase(t)
	pool := openPool(t, testURL)
	migrate(t, testURL)
	store, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("create blob store: %v", err)
	}
	svc := appdms.NewService(postgresdms.NewRepository(pool), store)
	svc.SetEnforcePermissions(false)
	return svc
}

func itestSearch(t *testing.T, svc *appdms.Service, query string) []domaindms.SearchHit {
	t.Helper()
	hits, err := svc.SearchDocuments(context.Background(), query, 0, itestSearchActor)
	if err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	return hits
}

func itestUpload(t *testing.T, svc *appdms.Service, docID, filename, contentType, content string) domaindms.Version {
	t.Helper()
	version, err := svc.UploadVersion(context.Background(), docID, appdms.UploadVersionInput{
		Actor: itestSearchActor, Filename: filename, ContentType: contentType, Label: "集成测试", Reader: strings.NewReader(content),
	})
	if err != nil {
		t.Fatalf("upload %s: %v", filename, err)
	}
	return *version
}

func TestDMSSearchTruthFollowsCurrentVersionOnPostgres(t *testing.T) {
	ctx := context.Background()
	svc := newPostgresDMSService(t)

	node, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: itestSearchActor, Type: domaindms.NodeProject, Name: "检索集成项目"})
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	tpl, err := svc.CreateTemplate(ctx, "需求规格说明书", "检索模板", itestSearchActor)
	if err != nil {
		t.Fatalf("create template: %v", err)
	}
	if _, err := svc.UploadTemplateVersion(ctx, tpl.ID, "tpl.md", "text/markdown", strings.NewReader("# 模板背景：客户需求范围与边界"), itestSearchActor); err != nil {
		t.Fatalf("upload template version: %v", err)
	}
	doc, err := svc.CreateDocument(ctx, appdms.CreateDocumentInput{
		Actor: itestSearchActor, NodeID: node.ID, DocType: "需求规格说明书", Title: "接口设计规格", TemplateID: tpl.ID,
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}

	// 1) 模板初始化版本即被索引。
	hits := itestSearch(t, svc, "模板背景")
	if len(hits) != 1 || hits[0].DocumentID != doc.ID || hits[0].CurrentVersion != 1 || hits[0].MatchedIn != appdms.MatchContent || !strings.Contains(hits[0].Snippet, "模板背景") {
		t.Fatalf("template initial version should be searchable: %+v", hits)
	}

	// 2) 上传新版本：当前版本正文可检索，旧版本正文立即失效。
	v2 := itestUpload(t, svc, doc.ID, "spec.md", "text/markdown", "# 第一章 项目验收标准\n接口设计回归验证，PostgreSQL 索引重建说明，验字单测。")
	if v2.VersionNo != 2 {
		t.Fatalf("expected v2, got v%d", v2.VersionNo)
	}
	if got := itestSearch(t, svc, "模板背景"); len(got) != 0 {
		t.Fatalf("template content should not hit after v2: %+v", got)
	}
	hits = itestSearch(t, svc, "项目验收")
	if len(hits) != 1 || hits[0].CurrentVersion != 2 || hits[0].MatchedIn != appdms.MatchContent || hits[0].IndexStatus != domaindms.IndexOK {
		t.Fatalf("v2 content should match contiguous han query: %+v", hits)
	}
	if got := itestSearch(t, svc, "postg"); len(got) != 1 || got[0].CurrentVersion != 2 {
		t.Fatalf("latin prefix query should match: %+v", got)
	}
	if got := itestSearch(t, svc, "验"); len(got) != 1 || got[0].MatchedIn != appdms.MatchContent {
		t.Fatalf("single-han fallback substring should match: %+v", got)
	}
	hits = itestSearch(t, svc, "规格")
	if len(hits) != 1 || hits[0].MatchedIn != appdms.MatchTitle || hits[0].Snippet != "" {
		t.Fatalf("title-only query mismatch: %+v", hits)
	}
	hits = itestSearch(t, svc, "接口设计")
	if len(hits) != 1 || hits[0].MatchedIn != appdms.MatchBoth {
		t.Fatalf("title+content query should be both: %+v", hits)
	}

	// 3) 不可提取类型的当前版本：正文不可命中，标题仍可命中且带索引状态。
	upload := itestUpload(t, svc, doc.ID, "scan.bin", "application/octet-stream", "不可提取的机密二进制内容")
	if upload.VersionNo != 3 {
		t.Fatalf("expected v3, got v%d", upload.VersionNo)
	}
	if got := itestSearch(t, svc, "验收标准"); len(got) != 0 {
		t.Fatalf("old v2 content must not hit when v3 is unsupported: %+v", got)
	}
	if got := itestSearch(t, svc, "机密二进制"); len(got) != 0 {
		t.Fatalf("binary payload must not hit: %+v", got)
	}
	hits = itestSearch(t, svc, "规格")
	if len(hits) != 1 || hits[0].CurrentVersion != 3 || hits[0].IndexStatus != domaindms.IndexUnsupported {
		t.Fatalf("title should hit with unsupported index status: %+v", hits)
	}

	// 4) 回滚到 v2 产生 v4：索引重新跟随回滚后的正文。
	rolled, err := svc.Rollback(ctx, doc.ID, 2, "恢复验收正文", itestSearchActor)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rolled.VersionNo != 4 {
		t.Fatalf("expected v4 after rollback, got v%d", rolled.VersionNo)
	}
	hits = itestSearch(t, svc, "验收标准")
	if len(hits) != 1 || hits[0].CurrentVersion != 4 || hits[0].IndexStatus != domaindms.IndexOK {
		t.Fatalf("rollback version should be indexed: %+v", hits)
	}

	// 5) 管理员重建索引后结果保持一致。
	report, err := svc.ReindexSearch(ctx, itestSearchActor)
	if err != nil {
		t.Fatalf("reindex: %v", err)
	}
	if report.Total != 1 || report.Indexed != 1 || report.Unsupported != 0 || report.Failed != 0 {
		t.Fatalf("unexpected reindex report: %+v", report)
	}
	if hits := itestSearch(t, svc, "验收标准"); len(hits) != 1 || hits[0].CurrentVersion != 4 {
		t.Fatalf("search after reindex mismatch: %+v", hits)
	}

	// 6) 检索输入校验在真实仓储下同样生效。
	if _, err := svc.SearchDocuments(ctx, "", 0, itestSearchActor); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("empty query should be invalid, got %v", err)
	}
	if _, err := svc.SearchDocuments(ctx, "！！", 0, itestSearchActor); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("punctuation query should be invalid, got %v", err)
	}
}

// TestDMSSearchConcurrentReadersSeeConsistentVersionIndex 在持续上传新版本的同时并发检索，
// 验证事务内「文档当前版本 + 当前版本索引」始终配套：摘要里的版本号必须等于命中的 CurrentVersion。
func TestDMSSearchConcurrentReadersSeeConsistentVersionIndex(t *testing.T) {
	ctx := context.Background()
	svc := newPostgresDMSService(t)
	node, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: itestSearchActor, Type: domaindms.NodeProject, Name: "并发检索项目"})
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	doc, err := svc.CreateDocument(ctx, appdms.CreateDocumentInput{Actor: itestSearchActor, NodeID: node.ID, DocType: "需求规格说明书", Title: "并发一致性"})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	first := itestUpload(t, svc, doc.ID, "seed.txt", "text/plain", "并发版本 1 唯一词标记")

	var done atomic.Bool
	var failures atomic.Int32
	var firstFailure sync.Once
	var failureText string
	var wg sync.WaitGroup
	for reader := 0; reader < 4; reader++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !done.Load() {
				hits, err := svc.SearchDocuments(ctx, "唯一词标记", 5, itestSearchActor)
				if err != nil {
					failures.Add(1)
					firstFailure.Do(func() { failureText = fmt.Sprintf("search error: %v", err) })
					return
				}
				for _, hit := range hits {
					if hit.DocumentID != doc.ID {
						failures.Add(1)
						firstFailure.Do(func() { failureText = fmt.Sprintf("unexpected document %s", hit.DocumentID) })
						return
					}
					want := fmt.Sprintf("并发版本 %d", hit.CurrentVersion)
					if !strings.Contains(hit.Snippet, want) {
						failures.Add(1)
						firstFailure.Do(func() {
							failureText = fmt.Sprintf("snippet/version mismatch: version=%d snippet=%q", hit.CurrentVersion, hit.Snippet)
						})
						return
					}
				}
			}
		}()
	}

	lastVersion := first.VersionNo
	for i := 0; i < 20; i++ {
		version, err := svc.UploadVersion(ctx, doc.ID, appdms.UploadVersionInput{
			Actor: itestSearchActor, Filename: fmt.Sprintf("iter-%d.txt", i), ContentType: "text/plain",
			Reader: strings.NewReader(fmt.Sprintf("并发版本 %d 唯一词标记 第 %d 次覆盖", lastVersion+1, i)),
		})
		if err != nil {
			done.Store(true)
			wg.Wait()
			t.Fatalf("upload iteration %d: %v", i, err)
		}
		lastVersion = version.VersionNo
	}
	done.Store(true)
	wg.Wait()
	if failures.Load() > 0 {
		t.Fatalf("%d concurrent search checks failed: %s", failures.Load(), failureText)
	}
	hits := itestSearch(t, svc, "唯一词标记")
	if len(hits) != 1 || hits[0].CurrentVersion != lastVersion || !strings.Contains(hits[0].Snippet, fmt.Sprintf("并发版本 %d", lastVersion)) {
		t.Fatalf("final hit should reflect last version %d: %+v", lastVersion, hits)
	}
}
