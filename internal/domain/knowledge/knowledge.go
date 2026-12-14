// Package knowledge 定义 AI 检索增强所需的切片、过滤与检索契约。
package knowledge

import (
	"context"
	"errors"
	"time"
)

// ErrForbidden 表示调用方无权检索目标资源。
var ErrForbidden = errors.New("knowledge: forbidden")

// Chunk 是一段可检索的文档切片及其向量。
type Chunk struct {
	ID          string
	ResourceID  string
	DocumentID  string
	TableName   string
	ChunkIndex  int
	Content     string
	Permissions []string
	Embedding   []float32
	OrgUnitID   string
	CreatedBy   string
	UpdatedAt   time.Time
}

// Filter 限定检索候选集；空组织列表且空主体表示全范围。
type Filter struct {
	ResourceID    string
	OrgIDs        []string
	SelfPrincipal string
}

// Store 持久化并检索知识切片。
type Store interface {
	ReplaceDocument(ctx context.Context, resourceID, documentID string, chunks []Chunk) error
	DeleteDocument(ctx context.Context, resourceID, documentID string) error
	Candidates(ctx context.Context, filter Filter, limit int) ([]Chunk, error)
}

// Passage 是一条命中切片。
type Passage struct {
	DocumentID string
	Content    string
	Score      float64
}

// Retriever 按主体权限检索与查询最相关的切片。
type Retriever interface {
	Retrieve(ctx context.Context, principalID, resourceID, query string, limit int) ([]Passage, error)
}

// HasTool 判断定义是否声明了知识检索工具。
func HasTool(tools []string) bool {
	for _, tool := range tools {
		if tool == "knowledge" {
			return true
		}
	}
	return false
}
