//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	domaindms "github.com/huzibaile/metaweave/internal/domain/dms"
)

func TestDMSDocumentMultiHomeLinksOnPostgres(t *testing.T) {
	ctx := context.Background()
	svc := newPostgresDMSService(t)

	home, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: itestSearchActor, Type: domaindms.NodeProject, Name: "多归属主项目"})
	if err != nil {
		t.Fatalf("create home: %v", err)
	}
	target, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: itestSearchActor, Type: domaindms.NodeModule, Name: "多归属引用模块"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	doc, err := svc.CreateDocument(ctx, appdms.CreateDocumentInput{
		Actor: itestSearchActor, NodeID: home.ID, DocType: "接口说明", Title: "共享接口说明",
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	itestUpload(t, svc, doc.ID, "v1.md", "text/markdown", "v1 内容")

	link, err := svc.LinkDocument(ctx, doc.ID, target.ID, itestSearchActor)
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if link.DocumentID != doc.ID || link.NodeID != target.ID || link.LinkedBy != itestSearchActor {
		t.Fatalf("unexpected link: %+v", link)
	}
	again, err := svc.LinkDocument(ctx, doc.ID, target.ID, itestSearchActor)
	if err != nil || !again.LinkedAt.Equal(link.LinkedAt.Truncate(time.Microsecond)) {
		t.Fatalf("repeat link should be idempotent: %+v err=%v", again, err)
	}
	linked, err := svc.ListDocuments(ctx, target.ID, itestSearchActor)
	if err != nil || len(linked) != 1 || !linked[0].Linked || linked[0].ID != doc.ID || linked[0].NodeID != home.ID {
		t.Fatalf("target should list linked doc with primary home: %+v err=%v", linked, err)
	}
	direct, err := svc.ListDocuments(ctx, home.ID, itestSearchActor)
	if err != nil || len(direct) != 1 || direct[0].Linked {
		t.Fatalf("home should list non-linked doc: %+v err=%v", direct, err)
	}
	itestUpload(t, svc, doc.ID, "v2.md", "text/markdown", "v2 内容")
	linked, _ = svc.ListDocuments(ctx, target.ID, itestSearchActor)
	if linked[0].CurrentVersion != 2 {
		t.Fatalf("linked view should share current version, got v%d", linked[0].CurrentVersion)
	}
	links, err := svc.ListDocumentLinks(ctx, doc.ID, itestSearchActor)
	if err != nil || len(links) != 1 || links[0].NodeID != target.ID {
		t.Fatalf("unexpected links: %+v err=%v", links, err)
	}
	if err := svc.DeleteNode(ctx, target.ID, itestSearchActor); !errors.Is(err, domaindms.ErrNodeNotEmpty) {
		t.Fatalf("node with references must not delete, got %v", err)
	}
	if err := svc.UnlinkDocument(ctx, doc.ID, target.ID, itestSearchActor); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if err := svc.UnlinkDocument(ctx, doc.ID, target.ID, itestSearchActor); !errors.Is(err, domaindms.ErrNotFound) {
		t.Fatalf("second unlink should be not found, got %v", err)
	}
	linked, _ = svc.ListDocuments(ctx, target.ID, itestSearchActor)
	if len(linked) != 0 {
		t.Fatalf("target list should be empty after unlink: %+v", linked)
	}
	if err := svc.DeleteNode(ctx, target.ID, itestSearchActor); err != nil {
		t.Fatalf("delete empty node after unlink: %v", err)
	}
	still, err := svc.GetDocument(ctx, doc.ID, itestSearchActor)
	if err != nil || still.NodeID != home.ID || still.CurrentVersion != 2 {
		t.Fatalf("document should survive unlink: %+v err=%v", still, err)
	}
	// 主归属节点不可被当作引用链接，空间节点也不可挂引用。
	if _, err := svc.LinkDocument(ctx, doc.ID, home.ID, itestSearchActor); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("home link should be invalid, got %v", err)
	}
	space, err := svc.CreateNode(ctx, appdms.CreateNodeInput{Actor: itestSearchActor, Type: domaindms.NodeSpace, Name: "多归属空间"})
	if err != nil {
		t.Fatalf("create space: %v", err)
	}
	if _, err := svc.LinkDocument(ctx, doc.ID, space.ID, itestSearchActor); !errors.Is(err, domaindms.ErrInvalidInput) {
		t.Fatalf("space link should be invalid, got %v", err)
	}
	_ = strings.Builder{}
}
