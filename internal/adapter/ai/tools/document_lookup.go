// Package tools 提供受控 AI 动作可调用的服务端工具适配器。
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	aisvc "github.com/huzibaile/metaweave/internal/app/ai"
	appdoc "github.com/huzibaile/metaweave/internal/app/document"
	appmeta "github.com/huzibaile/metaweave/internal/app/metadata"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// MetadataSchema 解析已发布资源。
type MetadataSchema interface {
	GetPublishedResourceSchema(ctx context.Context, packageNamespace, resourceLogicalID string) (*appmeta.UISchema, error)
}

// SchemaResolver 解析已发布资源的运行时表映射。
type SchemaResolver interface {
	GetTable(ctx context.Context, resourceID, revisionID string) (*domaindoc.ResourceTable, error)
}

// DocumentReader 读取单篇文档；实现需按主体执行动作权限与数据范围校验。
type DocumentReader interface {
	Get(ctx context.Context, table *domaindoc.ResourceTable, id string) (*domaindoc.Record, error)
}

// DocumentLookup 是只读的 document_lookup 工具：按命名空间/资源/文档 ID
// 读取一篇业务文档，并把结果作为事实资料返回给模型。
type DocumentLookup struct {
	metadata MetadataSchema
	schema   SchemaResolver
	docs     DocumentReader
}

// NewDocumentLookup 创建文档查询工具。
func NewDocumentLookup(metadata MetadataSchema, schema SchemaResolver, docs DocumentReader) *DocumentLookup {
	return &DocumentLookup{metadata: metadata, schema: schema, docs: docs}
}

// Name 返回工具白名单名称。
func (t *DocumentLookup) Name() string { return aisvc.ToolDocumentLookup }

// Execute 校验参数并读取文档；越权统一映射为 AI 动作禁止。
func (t *DocumentLookup) Execute(ctx context.Context, principalID string, args map[string]any) (aisvc.ToolResult, error) {
	namespace, _ := args["namespace"].(string)
	resource, _ := args["resource"].(string)
	documentID, _ := args["documentId"].(string)
	if err := domainmeta.ValidateIdentifier("namespace", strings.TrimSpace(namespace)); err != nil {
		return aisvc.ToolResult{}, fmt.Errorf("%w: %v", domainai.ErrInvalidInput, err)
	}
	if err := domainmeta.ValidateIdentifier("resource", strings.TrimSpace(resource)); err != nil {
		return aisvc.ToolResult{}, fmt.Errorf("%w: %v", domainai.ErrInvalidInput, err)
	}
	if !uuidPattern.MatchString(documentID) {
		return aisvc.ToolResult{}, fmt.Errorf("%w: documentId must be a UUID", domainai.ErrInvalidInput)
	}

	schema, err := t.metadata.GetPublishedResourceSchema(ctx, namespace, resource)
	if err != nil {
		return aisvc.ToolResult{}, err
	}
	table, err := t.schema.GetTable(ctx, schema.ResourceID, "")
	if err != nil {
		return aisvc.ToolResult{}, err
	}
	if table == nil {
		return aisvc.ToolResult{}, fmt.Errorf("%w: resource table not found", domainai.ErrNotFound)
	}

	rec, err := t.docs.Get(domaindoc.WithPrincipal(ctx, principalID), table, documentID)
	switch {
	case errors.Is(err, appdoc.ErrForbidden):
		return aisvc.ToolResult{}, domainai.ErrForbidden
	case errors.Is(err, appdoc.ErrRecordNotFound):
		return aisvc.ToolResult{}, fmt.Errorf("%w: document not found", domainai.ErrNotFound)
	case err != nil:
		return aisvc.ToolResult{}, err
	}
	payload, err := json.Marshal(map[string]any{
		"id":      rec.ID,
		"version": rec.Version,
		"data":    rec.Data,
	})
	if err != nil {
		return aisvc.ToolResult{}, err
	}
	return aisvc.ToolResult{Text: string(payload), Citations: []string{rec.ID}}, nil
}
