// Package knowledge 提供文档切片、向量索引与按权限过滤的检索。
package knowledge

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/huzibaile/metaweave/internal/domain/document"
	domain "github.com/huzibaile/metaweave/internal/domain/knowledge"
	"github.com/huzibaile/metaweave/internal/domain/permission"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
)

// Access 解析主体在资源上的权限决策。
type Access interface {
	Decide(ctx context.Context, principalID, resourceID, action string) (permission.Decision, error)
}

// Embedder 将文本批量向量化。
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// Service 维护知识切片并提供检索。
type Service struct {
	store     domain.Store
	embed     Embedder
	access    Access
	metrics   *metrics.Registry
	dataClass func(ctx context.Context, resourceID string) string
}

// WithMetrics 注入指标登记表。
func WithMetrics(registry *metrics.Registry) func(*Service) {
	return func(s *Service) { s.metrics = registry }
}

// NewService 创建知识服务。
func NewService(store domain.Store, embedder Embedder, access Access, opts ...func(*Service)) *Service {
	s := &Service{store: store, embed: embedder, access: access}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *Service) observe(metric, result string) {
	if s.metrics != nil {
		s.metrics.Inc(metric, "AI 知识库操作计数", map[string]string{"result": result})
	}
}

// ChunkSize 是单个切片的最大字符数（rune）。
const ChunkSize = 800

// ChunkOverlap 是相邻切片的重叠字符数。
const ChunkOverlap = 120

// IndexDocument 重新索引一个文档；没有可索引文本时清空切片。
func (s *Service) IndexDocument(ctx context.Context, table *document.ResourceTable, rec *document.Record) error {
	if table == nil || rec == nil {
		return nil
	}
	specs := extractChunks(table, rec)
	texts := make([]string, len(specs))
	for i, spec := range specs {
		texts[i] = spec.content
	}
	if len(texts) == 0 {
		s.observe("metaweave_ai_knowledge_index_total", "empty")
		return s.store.DeleteDocument(ctx, rec.ResourceID, rec.ID)
	}
	vectors, err := s.embedFor(ctx, rec.ResourceID, texts)
	if err != nil {
		s.observe("metaweave_ai_knowledge_index_total", "error")
		return fmt.Errorf("embed document: %w", err)
	}
	if len(vectors) != len(texts) {
		return fmt.Errorf("embed document: got %d vectors for %d chunks", len(vectors), len(texts))
	}
	chunks := make([]domain.Chunk, len(texts))
	for i, content := range texts {
		chunks[i] = domain.Chunk{
			ResourceID:  rec.ResourceID,
			DocumentID:  rec.ID,
			TableName:   table.TableName,
			ChunkIndex:  i,
			Content:     content,
			Permissions: specs[i].permissions,
			Embedding:   vectors[i],
			OrgUnitID:   rec.OrgUnitID,
			CreatedBy:   rec.CreatedBy,
		}
	}
	if err := s.store.ReplaceDocument(ctx, rec.ResourceID, rec.ID, chunks); err != nil {
		s.observe("metaweave_ai_knowledge_index_total", "error")
		return err
	}
	s.observe("metaweave_ai_knowledge_index_total", "success")
	return nil
}

// RemoveDocument 删除一个文档的全部切片。
func (s *Service) RemoveDocument(ctx context.Context, resourceID, documentID string) error {
	return s.store.DeleteDocument(ctx, resourceID, documentID)
}

// Retrieve 返回主体有权读取且与查询最相关的切片。
func (s *Service) Retrieve(ctx context.Context, principalID, resourceID, query string, limit int) ([]domain.Passage, error) {
	if s.access == nil || resourceID == "" || strings.TrimSpace(query) == "" {
		return nil, nil
	}
	decision, err := s.access.Decide(ctx, principalID, resourceID, "document.read")
	if err != nil {
		s.observe("metaweave_ai_knowledge_retrieval_total", "error")
		return nil, err
	}
	if !decision.Allowed {
		s.observe("metaweave_ai_knowledge_retrieval_total", "forbidden")
		return nil, domain.ErrForbidden
	}
	filter, err := scopeFilter(decision, resourceID, principalID)
	if err != nil {
		return nil, err
	}
	vectors, err := s.embedFor(ctx, resourceID, []string{query})
	if err != nil {
		s.observe("metaweave_ai_knowledge_retrieval_total", "error")
		return nil, fmt.Errorf("embed query: %w", err)
	}
	if len(vectors) != 1 {
		return nil, fmt.Errorf("embed query: got %d vectors", len(vectors))
	}
	candidates, err := s.store.Candidates(ctx, filter, 200)
	if err != nil {
		s.observe("metaweave_ai_knowledge_retrieval_total", "error")
		return nil, err
	}
	if limit <= 0 {
		limit = 5
	}
	if limit > 20 {
		limit = 20
	}
	type scored struct {
		chunk domain.Chunk
		score float64
	}
	ranked := make([]scored, 0, len(candidates))
	fieldCache := make(map[string]bool)
	for _, chunk := range candidates {
		if !s.canReadFields(ctx, principalID, resourceID, chunk.Permissions, fieldCache) {
			continue
		}
		score, ok := cosine(vectors[0], chunk.Embedding)
		if !ok {
			continue
		}
		ranked = append(ranked, scored{chunk: chunk, score: score})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score == ranked[j].score {
			return ranked[i].chunk.DocumentID < ranked[j].chunk.DocumentID
		}
		return ranked[i].score > ranked[j].score
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	passages := make([]domain.Passage, len(ranked))
	for i, item := range ranked {
		passages[i] = domain.Passage{DocumentID: item.chunk.DocumentID, Content: item.chunk.Content, Score: item.score}
	}
	s.observe("metaweave_ai_knowledge_retrieval_total", "success")
	return passages, nil
}

// HasKnowledgeTool 判断定义是否声明了知识检索工具。
func HasKnowledgeTool(tools []string) bool {
	for _, tool := range tools {
		if tool == "knowledge" {
			return true
		}
	}
	return false
}

func scopeFilter(decision permission.Decision, resourceID, principalID string) (domain.Filter, error) {
	filter := domain.Filter{ResourceID: resourceID}
	switch decision.DataScope {
	case permission.DataScopeAll, "":
		return filter, nil
	case permission.DataScopeSelf:
		if principalID == "" {
			return filter, fmt.Errorf("knowledge: self scope without principal")
		}
		filter.SelfPrincipal = principalID
	case permission.DataScopeOrg, permission.DataScopeOrgSubtree:
		if len(decision.ScopeOrgIDs) == 0 {
			return filter, fmt.Errorf("knowledge: org scope without org units")
		}
		filter.OrgIDs = decision.ScopeOrgIDs
	default:
		return filter, fmt.Errorf("knowledge: unsupported data scope %q", decision.DataScope)
	}
	return filter, nil
}

type chunkSpec struct {
	content     string
	permissions []string
}

// extractChunks 按字段生成切片，并记录读取该字段所需的权限。
// 按字段切分使检索结果可以按字段读权限整片过滤。
func extractChunks(table *document.ResourceTable, rec *document.Record) []chunkSpec {
	var specs []chunkSpec
	for _, column := range table.Columns {
		value, ok := rec.Data[column.FieldLogicalID]
		if !ok {
			continue
		}
		text, ok := value.(string)
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}
		prefix := column.FieldLogicalID + ": "
		for _, part := range chunkText(prefix + text) {
			spec := chunkSpec{content: part}
			if column.ReadPermission != "" {
				spec.permissions = []string{column.ReadPermission}
			}
			specs = append(specs, spec)
		}
	}
	return specs
}

// canReadFields 校验主体能否读取切片涉及的全部字段；判定错误按拒绝处理。
func (s *Service) canReadFields(ctx context.Context, principalID, resourceID string, permissions []string, cache map[string]bool) bool {
	if s.access == nil {
		return true
	}
	for _, permission := range permissions {
		if permission == "" {
			continue
		}
		allowed, ok := cache[permission]
		if !ok {
			decision, err := s.access.Decide(ctx, principalID, resourceID, permission)
			allowed = err == nil && decision.Allowed
			cache[permission] = allowed
		}
		if !allowed {
			return false
		}
	}
	return true
}

func chunkText(text string) []string {
	runes := []rune(text)
	if len(runes) == 0 {
		return nil
	}
	var chunks []string
	for start := 0; start < len(runes); start += ChunkSize - ChunkOverlap {
		end := start + ChunkSize
		if end > len(runes) {
			end = len(runes)
		}
		chunks = append(chunks, string(runes[start:end]))
		if end == len(runes) {
			break
		}
	}
	return chunks
}

func cosine(a, b []float32) (float64, bool) {
	if len(a) == 0 || len(a) != len(b) {
		return 0, false
	}
	var dot, normA, normB float64
	for i := range a {
		av, bv := float64(a[i]), float64(b[i])
		dot += av * bv
		normA += av * av
		normB += bv * bv
	}
	if normA == 0 || normB == 0 {
		return 0, false
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB)), true
}
