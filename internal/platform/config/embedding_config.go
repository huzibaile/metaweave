package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 数据分级：public 可外发，internal/sensitive 默认只允许本机提供方。
const (
	EmbeddingDataClassPublic    = "public"
	EmbeddingDataClassInternal  = "internal"
	EmbeddingDataClassSensitive = "sensitive"
)

const (
	defaultEmbeddingDataClass = EmbeddingDataClassInternal
	defaultEmbeddingTimeout   = 20 * time.Second
	defaultEmbeddingRetries   = 1
	defaultEmbeddingRPM       = 600
	defaultEmbeddingConc      = 4
	defaultEmbeddingThreshold = 3
	defaultEmbeddingCooldown  = 30 * time.Second
)

var (
	embeddingProviderName = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,31}$`)
	embeddingRouteName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

// AIEmbeddingProviderConfig 是分级路由中一个向量化提供方的解析结果。
// APIKey 在 LoadEmbeddingFromEnv 时已从 apiKeyEnv 解析，任何日志都不得输出它。
type AIEmbeddingProviderConfig struct {
	Name               string
	Provider           string
	BaseURL            string
	APIKey             string
	Model              string
	EmbeddingSpace     string
	Dim                int
	Timeout            time.Duration
	MaxRetries         int
	RPM                int
	MaxConcurrency     int
	AllowedDataClasses []string
	Priority           int
	Enabled            bool
	FailureThreshold   int
	Cooldown           time.Duration
}

// LoadEmbeddingFromEnv 按 METAWEAVE_AI_EMBEDDING_* 解析 embedding 配置。
// 未配置任何 embedding env 时返回 (nil, nil)；兼容旧单提供方的全部默认值。
func LoadEmbeddingFromEnv(lookup func(string) (string, bool)) (*AIEmbeddingConfig, error) {
	if lookup == nil {
		return nil, errors.New("embedding config: environment lookup must not be nil")
	}
	return loadEmbedding(lookup)
}

type aiEmbeddingRouteJSON struct {
	Name               string   `json:"name"`
	Provider           string   `json:"provider"`
	BaseURL            string   `json:"baseUrl"`
	APIKey             string   `json:"apiKey"`
	APIKeyEnv          string   `json:"apiKeyEnv"`
	Model              string   `json:"model"`
	EmbeddingSpace     string   `json:"embeddingSpace"`
	Dim                int      `json:"dim"`
	Timeout            string   `json:"timeout"`
	MaxRetries         *int     `json:"maxRetries"`
	RPM                *int     `json:"rpm"`
	MaxConcurrency     *int     `json:"maxConcurrency"`
	AllowedDataClasses []string `json:"allowedDataClasses"`
	Priority           int      `json:"priority"`
	Enabled            *bool    `json:"enabled"`
	FailureThreshold   *int     `json:"failureThreshold"`
	Cooldown           string   `json:"cooldown"`
}

// loadEmbeddingRouter 处理 METAWEAVE_AI_EMBEDDING_ROUTES（别名 PROVIDERS）与
// METAWEAVE_AI_EMBEDDING_PROVIDER=router。返回 (nil, nil) 表示未启用路由，
// 由 loadEmbedding 继续走旧的单提供方解析；旧环境变量行为保持不变。
func loadEmbeddingRouter(lookup func(string) (string, bool)) (*AIEmbeddingConfig, error) {
	routesRaw := strings.TrimSpace(getenv(lookup, "METAWEAVE_AI_EMBEDDING_ROUTES"))
	aliasRaw := strings.TrimSpace(getenv(lookup, "METAWEAVE_AI_EMBEDDING_PROVIDERS"))
	if routesRaw != "" && aliasRaw != "" && routesRaw != aliasRaw {
		return nil, errors.New("METAWEAVE_AI_EMBEDDING_ROUTES and METAWEAVE_AI_EMBEDDING_PROVIDERS are both set with different values")
	}
	if routesRaw == "" {
		routesRaw = aliasRaw
	}
	providerName := strings.ToLower(strings.TrimSpace(getenv(lookup, "METAWEAVE_AI_EMBEDDING_PROVIDER")))
	if routesRaw == "" {
		if providerName == "router" {
			return nil, errors.New("METAWEAVE_AI_EMBEDDING_PROVIDER=router requires METAWEAVE_AI_EMBEDDING_ROUTES (JSON array of providers)")
		}
		return nil, nil
	}
	if providerName != "" && providerName != "router" {
		return nil, errors.New("METAWEAVE_AI_EMBEDDING_PROVIDER must be \"router\" (or unset) when METAWEAVE_AI_EMBEDDING_ROUTES is set")
	}
	for _, legacy := range []string{
		"METAWEAVE_AI_EMBEDDING_BASE_URL",
		"METAWEAVE_AI_EMBEDDING_MODEL",
		"METAWEAVE_AI_EMBEDDING_API_KEY",
		"METAWEAVE_AI_EMBEDDING_DIM",
		"METAWEAVE_AI_EMBEDDING_TIMEOUT",
	} {
		if strings.TrimSpace(getenv(lookup, legacy)) != "" {
			return nil, fmt.Errorf("%s cannot be combined with METAWEAVE_AI_EMBEDDING_ROUTES; configure baseUrl/model/apiKeyEnv/dim/timeout per route instead", legacy)
		}
	}

	providers, err := parseEmbeddingRoutes(routesRaw, lookup)
	if err != nil {
		return nil, err
	}
	defaultClass := strings.ToLower(strings.TrimSpace(getenv(lookup, "METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS")))
	if defaultClass == "" {
		defaultClass = strings.ToLower(strings.TrimSpace(getenv(lookup, "METAWEAVE_DATA_CLASSIFICATION")))
	}
	if defaultClass == "" {
		defaultClass = defaultEmbeddingDataClass
	}
	if !validEmbeddingDataClass(defaultClass) {
		return nil, errors.New("METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS / METAWEAVE_DATA_CLASSIFICATION must be one of public, internal, sensitive")
	}
	allowExternalSensitive := false
	if raw := strings.TrimSpace(getenv(lookup, "METAWEAVE_AI_EMBEDDING_ALLOW_EXTERNAL_SENSITIVE")); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, errors.New("METAWEAVE_AI_EMBEDDING_ALLOW_EXTERNAL_SENSITIVE must be true or false")
		}
		allowExternalSensitive = value
	}
	return &AIEmbeddingConfig{
		Provider:               "router",
		Routes:                 providers,
		DefaultDataClass:       defaultClass,
		AllowExternalSensitive: allowExternalSensitive,
	}, nil
}

func validEmbeddingDataClass(class string) bool {
	switch class {
	case EmbeddingDataClassPublic, EmbeddingDataClassInternal, EmbeddingDataClassSensitive:
		return true
	default:
		return false
	}
}

func parseEmbeddingRoutes(raw string, lookup func(string) (string, bool)) ([]AIEmbeddingProviderConfig, error) {
	const prefix = "METAWEAVE_AI_EMBEDDING_ROUTES"
	var items []aiEmbeddingRouteJSON
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, fmt.Errorf("%s must be a valid JSON array: %v", prefix, err)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%s must contain at least one provider", prefix)
	}
	providers := make([]AIEmbeddingProviderConfig, 0, len(items))
	seen := make(map[string]bool, len(items))
	for index, item := range items {
		at := fmt.Sprintf("%s[%d]", prefix, index)
		name := strings.TrimSpace(item.Name)
		if name == "" {
			return nil, fmt.Errorf("%s.name is required", at)
		}
		if !embeddingRouteName.MatchString(name) {
			return nil, fmt.Errorf("%s.name must match %s", at, embeddingRouteName)
		}
		if seen[strings.ToLower(name)] {
			return nil, fmt.Errorf("%s.name %q is duplicated", at, name)
		}
		seen[strings.ToLower(name)] = true

		provider := strings.ToLower(strings.TrimSpace(item.Provider))
		if provider == "" {
			provider = "openai"
		}
		if !embeddingProviderName.MatchString(provider) {
			return nil, fmt.Errorf("%s.provider must match %s (for example openai, openai-compatible or ollama)", at, embeddingProviderName)
		}

		baseURL := strings.TrimRight(strings.TrimSpace(item.BaseURL), "/")
		if baseURL == "" {
			return nil, fmt.Errorf("%s.baseUrl is required", at)
		}
		parsed, err := url.ParseRequestURI(baseURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, fmt.Errorf("%s.baseUrl must be an absolute http(s) URL", at)
		}
		model := strings.TrimSpace(item.Model)
		if model == "" {
			return nil, fmt.Errorf("%s.model is required", at)
		}
		if item.Dim < 64 || item.Dim > 4096 {
			return nil, fmt.Errorf("%s.dim must be an integer between 64 and 4096", at)
		}
		space := strings.TrimSpace(item.EmbeddingSpace)
		if space == "" {
			space = model
		}

		timeout, err := parseEmbeddingDuration(item.Timeout, defaultEmbeddingTimeout, time.Second, 2*time.Minute)
		if err != nil {
			return nil, fmt.Errorf("%s.timeout: %w", at, err)
		}
		maxRetries := defaultEmbeddingRetries
		if item.MaxRetries != nil {
			maxRetries = *item.MaxRetries
		}
		if maxRetries < 0 || maxRetries > 5 {
			return nil, fmt.Errorf("%s.maxRetries must be between 0 and 5", at)
		}
		rpm := defaultEmbeddingRPM
		if item.RPM != nil {
			rpm = *item.RPM
		}
		if rpm < 0 || rpm > 60000 {
			return nil, fmt.Errorf("%s.rpm must be between 0 (unlimited) and 60000", at)
		}
		maxConcurrency := defaultEmbeddingConc
		if item.MaxConcurrency != nil {
			maxConcurrency = *item.MaxConcurrency
		}
		if maxConcurrency < 1 || maxConcurrency > 256 {
			return nil, fmt.Errorf("%s.maxConcurrency must be between 1 and 256", at)
		}
		failureThreshold := defaultEmbeddingThreshold
		if item.FailureThreshold != nil {
			failureThreshold = *item.FailureThreshold
		}
		if failureThreshold < 1 || failureThreshold > 100 {
			return nil, fmt.Errorf("%s.failureThreshold must be between 1 and 100", at)
		}
		cooldown, err := parseEmbeddingDuration(item.Cooldown, defaultEmbeddingCooldown, time.Second, 10*time.Minute)
		if err != nil {
			return nil, fmt.Errorf("%s.cooldown: %w", at, err)
		}
		enabled := true
		if item.Enabled != nil {
			enabled = *item.Enabled
		}

		apiKey := strings.TrimSpace(item.APIKey)
		apiKeyEnv := strings.TrimSpace(item.APIKeyEnv)
		if apiKey != "" && apiKeyEnv != "" {
			return nil, fmt.Errorf("%s: apiKey and apiKeyEnv are mutually exclusive; prefer apiKeyEnv", at)
		}
		if apiKeyEnv != "" {
			value, ok := lookup(apiKeyEnv)
			if !ok || strings.TrimSpace(value) == "" {
				return nil, fmt.Errorf("%s.apiKeyEnv references %s, but that environment variable is empty or unset", at, apiKeyEnv)
			}
			apiKey = strings.TrimSpace(value)
		}

		var allowed []string
		allowedSeen := make(map[string]bool, len(item.AllowedDataClasses))
		for _, rawClass := range item.AllowedDataClasses {
			class := strings.ToLower(strings.TrimSpace(rawClass))
			if !validEmbeddingDataClass(class) {
				return nil, fmt.Errorf("%s.allowedDataClasses contains unknown class %q (allowed: public, internal, sensitive)", at, strings.TrimSpace(rawClass))
			}
			allowedSeen[class] = true
		}
		// 规范化输出顺序，避免同一集合因输入顺序不同产生不同的快照/指标标签。
		for _, class := range []string{EmbeddingDataClassPublic, EmbeddingDataClassInternal, EmbeddingDataClassSensitive} {
			if allowedSeen[class] {
				allowed = append(allowed, class)
			}
		}

		providers = append(providers, AIEmbeddingProviderConfig{
			Name:               name,
			Provider:           provider,
			BaseURL:            baseURL,
			APIKey:             apiKey,
			Model:              model,
			EmbeddingSpace:     space,
			Dim:                item.Dim,
			Timeout:            timeout,
			MaxRetries:         maxRetries,
			RPM:                rpm,
			MaxConcurrency:     maxConcurrency,
			AllowedDataClasses: allowed,
			Priority:           item.Priority,
			Enabled:            enabled,
			FailureThreshold:   failureThreshold,
			Cooldown:           cooldown,
		})
	}
	return providers, nil
}

func parseEmbeddingDuration(raw string, fallback, minimum, maximum time.Duration) (time.Duration, error) {
	value := fallback
	if trimmed := strings.TrimSpace(raw); trimmed != "" {
		parsed, err := time.ParseDuration(trimmed)
		if err != nil {
			return 0, fmt.Errorf("must be a duration string such as \"20s\" or \"1m\"")
		}
		value = parsed
	}
	if value < minimum || value > maximum {
		return 0, fmt.Errorf("must be between %s and %s", minimum, maximum)
	}
	return value, nil
}
