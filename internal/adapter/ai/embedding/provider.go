package embedding

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Embedder 是提供方必须实现的向量化能力。
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	Dimension() int
	Model() string
}

// Config 是构造向量化提供方的统一配置。
type Config struct {
	// Provider 是注册的提供方名称；为空时使用 openai。
	Provider string
	BaseURL  string
	APIKey   string
	Model    string
	Dim      int
	Timeout  time.Duration
}

// Factory 根据配置构造向量化实现。新增提供方只需注册工厂，
// 上层服务与 main 接线保持不变。
type Factory func(Config) (Embedder, error)

var providers = struct {
	sync.RWMutex
	factories map[string]Factory
}{factories: map[string]Factory{}}

// Register 注册提供方工厂；重复注册会 panic，便于启动期发现冲突。
func Register(name string, factory Factory) {
	name = normalizeProvider(name)
	if name == "" || factory == nil {
		panic("embedding: provider name and factory are required")
	}
	providers.Lock()
	defer providers.Unlock()
	if _, exists := providers.factories[name]; exists {
		panic("embedding: duplicate provider " + name)
	}
	providers.factories[name] = factory
}

// New 按配置选择提供方。未指定时默认 openai（OpenAI 兼容 /embeddings）。
func New(cfg Config) (Embedder, error) {
	name := normalizeProvider(cfg.Provider)
	if name == "" {
		name = "openai"
	}
	providers.RLock()
	factory, ok := providers.factories[name]
	providers.RUnlock()
	if !ok {
		return nil, fmt.Errorf("embedding: unknown provider %q", cfg.Provider)
	}
	if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("embedding: base URL and model are required")
	}
	if cfg.Dim <= 0 {
		return nil, fmt.Errorf("embedding: dimension must be positive")
	}
	return factory(cfg)
}

func normalizeProvider(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func init() {
	openAI := func(cfg Config) (Embedder, error) {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = 20 * time.Second
		}
		return NewClient(cfg.BaseURL, cfg.APIKey, cfg.Model, cfg.Dim, &http.Client{Timeout: timeout}), nil
	}
	Register("openai", openAI)
	// 多数国内服务商提供 OpenAI 兼容接口，使用同一工厂。
	Register("openai-compatible", openAI)
}
