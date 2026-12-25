package knowledge

import (
	"context"
	"strings"
)

// ClassifiedEmbedder 是向量化实现可选提供的分级调用扩展接口。
// internal/adapter/ai/embedding.Router 实现了它；knowledge 不依赖具体适配器包。
type ClassifiedEmbedder interface {
	EmbedClass(ctx context.Context, texts []string, dataClass string) ([][]float32, error)
}

// WithDataClassResolver 注入资源级数据分级解析器，返回 public/internal/sensitive。
// 仅当解析结果非空且底层 embedder 实现了 ClassifiedEmbedder 时，索引与检索才会
// 改用 EmbedClass；否则完全保持旧的 Embed 调用行为。解析器抛出的任何分类都会交给
// 路由校验并拒绝未知值（不会静默降级到公开/外部提供方）。
func WithDataClassResolver(resolver func(ctx context.Context, resourceID string) string) func(*Service) {
	return func(s *Service) { s.dataClass = resolver }
}

func (s *Service) embedFor(ctx context.Context, resourceID string, texts []string) ([][]float32, error) {
	if s.dataClass == nil {
		return s.embed.Embed(ctx, texts)
	}
	class := strings.ToLower(strings.TrimSpace(s.dataClass(ctx, resourceID)))
	if class == "" {
		return s.embed.Embed(ctx, texts)
	}
	if classified, ok := s.embed.(ClassifiedEmbedder); ok {
		return classified.EmbedClass(ctx, texts, class)
	}
	return s.embed.Embed(ctx, texts)
}
