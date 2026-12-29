package embedding

import (
	"fmt"
	"os"
	"strings"

	"github.com/huzibaile/metaweave/internal/platform/config"
)

// newFromEnv 与 NewFromEnv 相同，供包内调用。
func newFromEnv(lookup func(string) (string, bool), opts ...RouterOption) (Embedder, error) {
	cfg, err := config.LoadEmbeddingFromEnv(lookup)
	if err != nil {
		return nil, err
	}
	return NewFromConfig(cfg, opts...)
}

// NewFromConfig 根据 config.AIEmbeddingConfig 构造 embedder：
//   - cfg == nil：未启用向量化，返回 (nil, nil)；
//   - len(cfg.Routes) == 0：保持旧的单提供方 New(Config{...}) 行为；
//   - len(cfg.Routes) > 0：构造分级路由 Router。
//
// main.go 中原本调用 embedding.New(embedding.Config{...}) 的块可直接替换为
// embedding.NewFromConfig(cfg.AIEmbedding)，其余接线不变。
// 路由形态可额外传入 WithMetrics(registry) 等 RouterOption；旧单提供方路径
// 会忽略这些选项，保持原有行为。
func NewFromConfig(cfg *config.AIEmbeddingConfig, opts ...RouterOption) (Embedder, error) {
	if cfg == nil {
		return nil, nil
	}
	if len(cfg.Routes) == 0 {
		if normalizeProvider(cfg.Provider) == "router" {
			return nil, fmt.Errorf("embedding: provider \"router\" requires METAWEAVE_AI_EMBEDDING_ROUTES")
		}
		return New(Config{
			Provider: cfg.Provider,
			BaseURL:  cfg.BaseURL,
			APIKey:   cfg.APIKey,
			Model:    cfg.Model,
			Dim:      cfg.Dim,
			Timeout:  cfg.Timeout,
		})
	}
	return NewRouter(RouterConfigFromConfig(cfg), opts...)
}

// RouterConfigFromConfig 把已解析的 config.AIEmbeddingConfig 转成 RouterConfig。
// APIKey 已在解析 apiKeyEnv 时填充，这里只做内存中的结构转换。
func RouterConfigFromConfig(cfg *config.AIEmbeddingConfig) RouterConfig {
	routerCfg := RouterConfig{
		DefaultDataClass:       cfg.DefaultDataClass,
		AllowExternalSensitive: cfg.AllowExternalSensitive,
	}
	if strings.TrimSpace(routerCfg.DefaultDataClass) == "" {
		routerCfg.DefaultDataClass = DataClassInternal
	}
	routerCfg.Providers = make([]ProviderConfig, 0, len(cfg.Routes))
	for _, route := range cfg.Routes {
		routerCfg.Providers = append(routerCfg.Providers, ProviderConfig{
			Name:               route.Name,
			Provider:           route.Provider,
			BaseURL:            route.BaseURL,
			APIKey:             route.APIKey,
			Model:              route.Model,
			EmbeddingSpace:     route.EmbeddingSpace,
			Dim:                route.Dim,
			Timeout:            route.Timeout,
			MaxRetries:         route.MaxRetries,
			RPM:                route.RPM,
			MaxConcurrency:     route.MaxConcurrency,
			AllowedDataClasses: append([]string(nil), route.AllowedDataClasses...),
			Priority:           route.Priority,
			Enabled:            route.Enabled,
			FailureThreshold:   route.FailureThreshold,
			Cooldown:           route.Cooldown,
		})
	}
	return routerCfg
}

// ConfigFromEnv 只解析路由配置：未配置 ROUTES/PROVIDERS（包括仅配置了旧的
// 单提供方环境变量）时返回 (nil, nil)。需要兼容旧单提供方时请用 NewFromEnv。
func ConfigFromEnv(lookup func(string) (string, bool)) (*RouterConfig, error) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	cfg, err := config.LoadEmbeddingFromEnv(lookup)
	if err != nil {
		return nil, err
	}
	if cfg == nil || len(cfg.Routes) == 0 {
		return nil, nil
	}
	routerCfg := RouterConfigFromConfig(cfg)
	return &routerCfg, nil
}
