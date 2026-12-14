package tools

import (
	"context"
	"errors"
	"strings"
	"testing"

	appdoc "github.com/huzibaile/metaweave/internal/app/document"
	appmeta "github.com/huzibaile/metaweave/internal/app/metadata"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
)

const testDocumentID = "33333333-3333-4333-8333-333333333333"

type fakeMetadata struct{}

func (fakeMetadata) GetPublishedResourceSchema(context.Context, string, string) (*appmeta.UISchema, error) {
	return &appmeta.UISchema{ResourceID: "resource-1", Name: "ticket"}, nil
}

type fakeSchema struct{}

func (fakeSchema) GetTable(context.Context, string, string) (*domaindoc.ResourceTable, error) {
	return &domaindoc.ResourceTable{ID: "table-1", ResourceID: "resource-1", TableName: "mw_doc_ticket"}, nil
}

type fakeDocuments struct {
	record *domaindoc.Record
	err    error
}

func (f fakeDocuments) Get(context.Context, *domaindoc.ResourceTable, string) (*domaindoc.Record, error) {
	return f.record, f.err
}

func TestDocumentLookupReturnsRecordAndCitation(t *testing.T) {
	tool := NewDocumentLookup(fakeMetadata{}, fakeSchema{}, fakeDocuments{record: &domaindoc.Record{
		ID: testDocumentID, Version: 3, Data: map[string]any{"title": "打印机卡纸"},
	}})
	result, err := tool.Execute(context.Background(), "user-1", map[string]any{
		"namespace": "demo", "resource": "ticket", "documentId": testDocumentID,
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(result.Text, "打印机卡纸") || !strings.Contains(result.Text, `"version":3`) {
		t.Fatalf("unexpected tool output: %s", result.Text)
	}
	if len(result.Citations) != 1 || result.Citations[0] != testDocumentID {
		t.Fatalf("unexpected citations: %v", result.Citations)
	}
}

func TestDocumentLookupMapsForbiddenAndNotFound(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{name: "forbidden", err: appdoc.ErrForbidden, want: domainai.ErrForbidden},
		{name: "not found", err: appdoc.ErrRecordNotFound, want: domainai.ErrNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := NewDocumentLookup(fakeMetadata{}, fakeSchema{}, fakeDocuments{err: tc.err})
			_, err := tool.Execute(context.Background(), "user-1", map[string]any{
				"namespace": "demo", "resource": "ticket", "documentId": testDocumentID,
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestDocumentLookupValidatesArguments(t *testing.T) {
	tool := NewDocumentLookup(fakeMetadata{}, fakeSchema{}, fakeDocuments{})
	for _, args := range []map[string]any{
		{"namespace": "", "resource": "ticket", "documentId": testDocumentID},
		{"namespace": "demo", "resource": "bad name", "documentId": testDocumentID},
		{"namespace": "demo", "resource": "ticket", "documentId": "not-a-uuid"},
	} {
		if _, err := tool.Execute(context.Background(), "user-1", args); !errors.Is(err, domainai.ErrInvalidInput) {
			t.Fatalf("expected invalid input for %v, got %v", args, err)
		}
	}
}
