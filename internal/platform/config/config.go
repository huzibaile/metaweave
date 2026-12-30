// Package config 从环境变量加载进程配置。
package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	authModeHeader    = "header"
	authModeJWT       = "jwt"
	authModeOIDC      = "oidc"
	defaultAuthMode   = authModeHeader
	defaultAuthIssuer = "metaweave"
	envProduction     = "production"

	defaultHTTPAddr         = ":8080"
	defaultLogLevel         = "info"
	defaultConnectTimeout   = 5 * time.Second
	defaultShutdownTimeout  = 10 * time.Second
	defaultMigrationTimeout = 5 * time.Minute
	defaultActionTimeout    = 10 * time.Second
	defaultAITimeout        = 15 * time.Second
	defaultAICooldown       = 30 * time.Second
	defaultWebhookTimeout   = 10 * time.Second
	minWebhookSecretLength  = 16

	defaultDMSLockTTL   = 24 * time.Hour
	defaultDMSMaxUpload = int64(200 << 20)
)

// AIProviderConfig 描述一个 OpenAI 兼容的模型提供方。
type AIProviderConfig struct {
	Name               string
	BaseURL            string
	APIKey             string
	Models             map[string]string
	AllowedDataClasses []string
	Timeout            time.Duration
	MaxRetries         int
}

// LogLevel 是已识别的日志级别。
type LogLevel string

// LOG_LEVEL 可接受的日志级别。
const (
	LogLevelDebug LogLevel = "debug"
	LogLevelInfo  LogLevel = "info"
	LogLevelWarn  LogLevel = "warn"
	LogLevelError LogLevel = "error"
)

// Config 包含进程配置。DatabaseURL 绝不能被写入日志。
type Config struct {
	HTTPAddr         string
	LogLevel         LogLevel
	DatabaseURL      string
	ConnectTimeout   time.Duration
	ShutdownTimeout  time.Duration
	MigrationTimeout time.Duration
	// ActionTimeout 限定单次同步动作执行的时长。
	ActionTimeout time.Duration
	// OTELEndpoint 是 OTLP/gRPC 追踪导出地址（host:port）；为空时关闭追踪。
	OTELEndpoint string
	// OTELInsecure 表示 OTLP 连接不带 TLS，测试环境默认开启。
	OTELInsecure bool
	// AIProviders 是受控 AI 网关的提供方列表；为空时 AI 调用返回降级。
	AIProviders []AIProviderConfig
	// AIGatewayTimeout 是单次模型尝试的默认超时。
	AIGatewayTimeout time.Duration
	// AICircuitCooldown 是提供方熔断后的冷却时长。
	AICircuitCooldown time.Duration
	// AIEmbedding 是 RAG 向量化配置；为空时禁用知识检索。
	AIEmbedding *AIEmbeddingConfig
	// Env 是运行环境标识；production 下禁止可伪造主体的 header 模式。
	Env string
	// AuthMode 是 HTTP 主体认证模式：header（仅开发测试）、jwt 或 oidc。
	AuthMode string
	// AuthJWTSecret 是 HS256 令牌密钥；jwt 模式必填且至少 32 字节。
	AuthJWTSecret string
	// AuthJWTIssuer 是令牌签发方，必须与令牌 iss 一致。
	AuthJWTIssuer string
	// AuthAudience 是可选期望受众（逗号分隔）；非空时令牌 aud 必须包含其一。
	AuthAudience string
	// AuthJWKSURL 是 OIDC JWKS 端点；oidc 模式必填。
	AuthJWKSURL string
	// RetentionAuditDays 是审计记录保留天数；0 表示不清理。
	RetentionAuditDays int
	// RetentionExecutionDays 是执行记录保留天数；0 表示不清理。
	RetentionExecutionDays int
	// RetentionOutboxDays 是已投递 Outbox 事件保留天数；0 表示不清理。
	RetentionOutboxDays int
	// RetentionDocumentDays 是软删除文档保留天数；0 表示不清理。
	RetentionDocumentDays int
	// RetentionBatchSize 是单批删除条数。
	RetentionBatchSize int
	// RetentionMaxBatches 是单次运行每类最多批次。
	RetentionMaxBatches int
	// OutboxWebhookURL 是外部 Webhook 投递地址；为空时仅记录日志。
	OutboxWebhookURL string
	// OutboxWebhookSecret 是 Webhook HMAC-SHA256 签名密钥，至少 16 字节。
	OutboxWebhookSecret string
	// OutboxWebhookTimeout 是单次 Webhook 投递超时。
	OutboxWebhookTimeout time.Duration
	// OperationsToken 保护 /retention 与 /outbox 运维接口；为空时这些
	// 接口一律拒绝（fail-closed），不再依赖普通主体认证。
	OperationsToken string
	// PackageTrustedKeys 是清单签名信任公钥表：keyId → 标准 Base64
	// 的 32 字节 Ed25519 公钥（ADR-043）。
	PackageTrustedKeys map[string]string
	// RequirePackageSignature 为 true 时拒绝未签名清单。
	RequirePackageSignature bool
	// DMSBlobDir 是文档版本内容寻址存储的根目录。
	DMSBlobDir string
	// DMSMaxUploadBytes 是单个文档/模板文件的大小上限。
	DMSMaxUploadBytes int64
	// DMSLockTTL 是检出锁的默认有效期。
	DMSLockTTL time.Duration
	// DMSEnforcePermissions 为 true 时文档管理按权限服务判定读写动作。
	DMSEnforcePermissions bool
}

// Load 从进程环境读取配置。
func Load() (Config, error) {
	return load(os.LookupEnv)
}

func load(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		HTTPAddr:              defaultHTTPAddr,
		LogLevel:              defaultLogLevel,
		ConnectTimeout:        defaultConnectTimeout,
		ShutdownTimeout:       defaultShutdownTimeout,
		MigrationTimeout:      defaultMigrationTimeout,
		ActionTimeout:         defaultActionTimeout,
		OTELInsecure:          true,
		AIGatewayTimeout:      defaultAITimeout,
		AICircuitCooldown:     defaultAICooldown,
		AuthMode:              defaultAuthMode,
		AuthJWTIssuer:         defaultAuthIssuer,
		Env:                   "development",
		RetentionBatchSize:    1000,
		RetentionMaxBatches:   10,
		OutboxWebhookTimeout:  defaultWebhookTimeout,
		DMSBlobDir:            "./data/blobs",
		DMSMaxUploadBytes:     defaultDMSMaxUpload,
		DMSLockTTL:            defaultDMSLockTTL,
		DMSEnforcePermissions: true,
	}

	if value, ok := lookup("METAWEAVE_HTTP_ADDR"); ok && value != "" {
		cfg.HTTPAddr = value
	}
	if err := validateHTTPAddr(cfg.HTTPAddr); err != nil {
		return Config{}, err
	}

	if value, ok := lookup("METAWEAVE_LOG_LEVEL"); ok && value != "" {
		if err := validateLogLevel(value); err != nil {
			return Config{}, err
		}
		cfg.LogLevel = LogLevel(value)
	}

	databaseURL, ok := lookup("METAWEAVE_DATABASE_URL")
	if !ok || databaseURL == "" {
		return Config{}, errors.New("METAWEAVE_DATABASE_URL is required")
	}
	if err := validateDatabaseURL(databaseURL); err != nil {
		return Config{}, err
	}
	cfg.DatabaseURL = databaseURL

	var err error
	if cfg.ConnectTimeout, err = duration(lookup, "METAWEAVE_DB_CONNECT_TIMEOUT", cfg.ConnectTimeout); err != nil {
		return Config{}, err
	}
	if cfg.ShutdownTimeout, err = duration(lookup, "METAWEAVE_SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout); err != nil {
		return Config{}, err
	}
	if cfg.MigrationTimeout, err = duration(lookup, "METAWEAVE_MIGRATION_TIMEOUT", cfg.MigrationTimeout); err != nil {
		return Config{}, err
	}
	if cfg.ActionTimeout, err = duration(lookup, "METAWEAVE_ACTION_TIMEOUT", cfg.ActionTimeout); err != nil {
		return Config{}, err
	}
	if cfg.ActionTimeout < time.Second || cfg.ActionTimeout > time.Minute {
		return Config{}, errors.New("METAWEAVE_ACTION_TIMEOUT must be between 1s and 1m")
	}
	if cfg.AIGatewayTimeout, err = duration(lookup, "METAWEAVE_AI_GATEWAY_TIMEOUT", cfg.AIGatewayTimeout); err != nil {
		return Config{}, err
	}
	if cfg.AICircuitCooldown, err = duration(lookup, "METAWEAVE_AI_CIRCUIT_COOLDOWN", cfg.AICircuitCooldown); err != nil {
		return Config{}, err
	}
	if value, ok := lookup("METAWEAVE_AI_PROVIDERS"); ok && strings.TrimSpace(value) != "" {
		cfg.AIProviders, err = parseAIProviders(value)
		if err != nil {
			return Config{}, err
		}
	}

	if cfg.AIEmbedding, err = loadEmbedding(lookup); err != nil {
		return Config{}, err
	}

	if value, ok := lookup("METAWEAVE_AUTH_MODE"); ok && strings.TrimSpace(value) != "" {
		cfg.AuthMode = strings.ToLower(strings.TrimSpace(value))
	}
	if cfg.AuthMode != authModeHeader && cfg.AuthMode != authModeJWT && cfg.AuthMode != authModeOIDC {
		return Config{}, fmt.Errorf("METAWEAVE_AUTH_MODE must be %q, %q or %q", authModeHeader, authModeJWT, authModeOIDC)
	}
	if value, ok := lookup("METAWEAVE_ENV"); ok && strings.TrimSpace(value) != "" {
		cfg.Env = strings.ToLower(strings.TrimSpace(value))
	}
	if cfg.Env == envProduction && cfg.AuthMode == authModeHeader {
		return Config{}, errors.New("METAWEAVE_AUTH_MODE=header is not allowed when METAWEAVE_ENV=production")
	}
	if value, ok := lookup("METAWEAVE_AUTH_JWT_SECRET"); ok {
		cfg.AuthJWTSecret = strings.TrimSpace(value)
	}
	if value, ok := lookup("METAWEAVE_AUTH_JWT_ISSUER"); ok && strings.TrimSpace(value) != "" {
		cfg.AuthJWTIssuer = strings.TrimSpace(value)
	}
	if value, ok := lookup("METAWEAVE_AUTH_AUDIENCE"); ok {
		cfg.AuthAudience = strings.TrimSpace(value)
	}
	if value, ok := lookup("METAWEAVE_AUTH_JWKS_URL"); ok {
		cfg.AuthJWKSURL = strings.TrimSpace(value)
	}
	if cfg.AuthMode == authModeJWT && len(cfg.AuthJWTSecret) < 32 {
		return Config{}, errors.New("METAWEAVE_AUTH_JWT_SECRET must be at least 32 bytes in jwt mode")
	}
	if cfg.AuthMode == authModeOIDC {
		if cfg.AuthJWKSURL == "" {
			return Config{}, errors.New("METAWEAVE_AUTH_JWKS_URL is required in oidc mode")
		}
		parsed, err := url.Parse(cfg.AuthJWKSURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return Config{}, errors.New("METAWEAVE_AUTH_JWKS_URL must be an absolute http(s) URL")
		}
		if cfg.Env == envProduction && parsed.Scheme != "https" {
			return Config{}, errors.New("METAWEAVE_AUTH_JWKS_URL must use https when METAWEAVE_ENV=production")
		}
		if cfg.AuthJWTIssuer == "" {
			return Config{}, errors.New("METAWEAVE_AUTH_JWT_ISSUER is required in oidc mode")
		}
	}

	for key, target := range map[string]*int{
		"METAWEAVE_RETENTION_AUDIT_DAYS":     &cfg.RetentionAuditDays,
		"METAWEAVE_RETENTION_EXECUTION_DAYS": &cfg.RetentionExecutionDays,
		"METAWEAVE_RETENTION_OUTBOX_DAYS":    &cfg.RetentionOutboxDays,
		"METAWEAVE_RETENTION_DOCUMENT_DAYS":  &cfg.RetentionDocumentDays,
		"METAWEAVE_RETENTION_BATCH_SIZE":     &cfg.RetentionBatchSize,
		"METAWEAVE_RETENTION_MAX_BATCHES":    &cfg.RetentionMaxBatches,
	} {
		if value, ok := lookup(key); ok && strings.TrimSpace(value) != "" {
			parsed, parseErr := strconv.Atoi(strings.TrimSpace(value))
			if parseErr != nil {
				return Config{}, fmt.Errorf("%s must be an integer", key)
			}
			*target = parsed
		}
	}
	if cfg.RetentionAuditDays < 0 || cfg.RetentionExecutionDays < 0 || cfg.RetentionOutboxDays < 0 || cfg.RetentionDocumentDays < 0 {
		return Config{}, errors.New("METAWEAVE_RETENTION_*_DAYS must not be negative")
	}
	if cfg.RetentionBatchSize < 1 || cfg.RetentionBatchSize > 10000 {
		return Config{}, errors.New("METAWEAVE_RETENTION_BATCH_SIZE must be between 1 and 10000")
	}
	if cfg.RetentionMaxBatches < 1 || cfg.RetentionMaxBatches > 1000 {
		return Config{}, errors.New("METAWEAVE_RETENTION_MAX_BATCHES must be between 1 and 1000")
	}

	if value, ok := lookup("METAWEAVE_OUTBOX_WEBHOOK_URL"); ok {
		cfg.OutboxWebhookURL = strings.TrimSpace(value)
	}
	if cfg.OutboxWebhookURL != "" {
		parsed, err := url.Parse(cfg.OutboxWebhookURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return Config{}, errors.New("METAWEAVE_OUTBOX_WEBHOOK_URL must be an absolute http(s) URL")
		}
	}
	if value, ok := lookup("METAWEAVE_OUTBOX_WEBHOOK_SECRET"); ok {
		cfg.OutboxWebhookSecret = strings.TrimSpace(value)
	}
	if cfg.OutboxWebhookURL != "" && len(cfg.OutboxWebhookSecret) < minWebhookSecretLength {
		return Config{}, errors.New("METAWEAVE_OUTBOX_WEBHOOK_SECRET must be at least 16 bytes when webhook delivery is enabled")
	}
	if cfg.OutboxWebhookTimeout, err = duration(lookup, "METAWEAVE_OUTBOX_WEBHOOK_TIMEOUT", cfg.OutboxWebhookTimeout); err != nil {
		return Config{}, err
	}
	if cfg.OutboxWebhookTimeout < time.Second || cfg.OutboxWebhookTimeout > time.Minute {
		return Config{}, errors.New("METAWEAVE_OUTBOX_WEBHOOK_TIMEOUT must be between 1s and 1m")
	}

	if value, ok := lookup("METAWEAVE_OPERATIONS_TOKEN"); ok {
		cfg.OperationsToken = strings.TrimSpace(value)
	}
	if cfg.OperationsToken != "" && len(cfg.OperationsToken) < 16 {
		return Config{}, errors.New("METAWEAVE_OPERATIONS_TOKEN must be at least 16 bytes when set")
	}

	if value, ok := lookup("METAWEAVE_PACKAGE_TRUSTED_KEYS"); ok && strings.TrimSpace(value) != "" {
		cfg.PackageTrustedKeys, err = parseTrustedKeys(value)
		if err != nil {
			return Config{}, err
		}
	}
	if value, ok := lookup("METAWEAVE_REQUIRE_PACKAGE_SIGNATURE"); ok && strings.TrimSpace(value) != "" {
		parsed, parseErr := strconv.ParseBool(strings.TrimSpace(value))
		if parseErr != nil {
			return Config{}, errors.New("METAWEAVE_REQUIRE_PACKAGE_SIGNATURE must be a boolean")
		}
		cfg.RequirePackageSignature = parsed
	}
	if cfg.RequirePackageSignature && len(cfg.PackageTrustedKeys) == 0 {
		return Config{}, errors.New("METAWEAVE_REQUIRE_PACKAGE_SIGNATURE requires METAWEAVE_PACKAGE_TRUSTED_KEYS")
	}

	if value, ok := lookup("METAWEAVE_DMS_BLOB_DIR"); ok && strings.TrimSpace(value) != "" {
		cfg.DMSBlobDir = strings.TrimSpace(value)
	}
	if value, ok := lookup("METAWEAVE_DMS_MAX_UPLOAD_BYTES"); ok && strings.TrimSpace(value) != "" {
		parsed, parseErr := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if parseErr != nil || parsed < 1<<20 {
			return Config{}, errors.New("METAWEAVE_DMS_MAX_UPLOAD_BYTES must be an integer of at least 1 MiB")
		}
		cfg.DMSMaxUploadBytes = parsed
	}
	if cfg.DMSLockTTL, err = duration(lookup, "METAWEAVE_DMS_LOCK_TTL", cfg.DMSLockTTL); err != nil {
		return Config{}, err
	}
	if value, ok := lookup("METAWEAVE_DMS_ENFORCE_PERMISSIONS"); ok && strings.TrimSpace(value) != "" {
		parsed, parseErr := strconv.ParseBool(strings.TrimSpace(value))
		if parseErr != nil {
			return Config{}, errors.New("METAWEAVE_DMS_ENFORCE_PERMISSIONS must be a boolean")
		}
		cfg.DMSEnforcePermissions = parsed
	}
	if !cfg.DMSEnforcePermissions && cfg.Env == envProduction {
		return Config{}, errors.New("METAWEAVE_DMS_ENFORCE_PERMISSIONS cannot be false when METAWEAVE_ENV=production")
	}

	if value, ok := lookup("METAWEAVE_OTEL_ENDPOINT"); ok {
		value = strings.TrimSpace(value)
		if value != "" {
			if _, _, err := net.SplitHostPort(value); err != nil {
				return Config{}, fmt.Errorf("METAWEAVE_OTEL_ENDPOINT must be host:port: %w", err)
			}
		}
		cfg.OTELEndpoint = value
	}
	if value, ok := lookup("METAWEAVE_OTEL_INSECURE"); ok && value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("METAWEAVE_OTEL_INSECURE must be a boolean: %w", err)
		}
		cfg.OTELInsecure = parsed
	}

	return cfg, nil
}

// parseTrustedKeys 解析签名信任公钥表，拒绝空键、重复键、
// 非法 Base64 与非 32 字节公钥。
func parseTrustedKeys(raw string) (map[string]string, error) {
	var keys map[string]string
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&keys); err != nil {
		return nil, fmt.Errorf("METAWEAVE_PACKAGE_TRUSTED_KEYS must be a JSON object of keyId to base64 public key: %w", err)
	}
	if len(keys) == 0 {
		return nil, errors.New("METAWEAVE_PACKAGE_TRUSTED_KEYS must not be empty")
	}
	seen := make(map[string]struct{}, len(keys))
	for keyID, encoded := range keys {
		if strings.TrimSpace(keyID) == "" || strings.TrimSpace(encoded) == "" {
			return nil, errors.New("METAWEAVE_PACKAGE_TRUSTED_KEYS must not contain empty keyId or value")
		}
		if _, dup := seen[keyID]; dup {
			return nil, fmt.Errorf("METAWEAVE_PACKAGE_TRUSTED_KEYS contains duplicate keyId %q", keyID)
		}
		seen[keyID] = struct{}{}
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("METAWEAVE_PACKAGE_TRUSTED_KEYS[%q] must be base64 of a 32-byte ed25519 public key", keyID)
		}
	}
	return keys, nil
}

func duration(lookup func(string) (string, bool), name string, fallback time.Duration) (time.Duration, error) {
	value, ok := lookup(name)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return parsed, nil
}

func validateLogLevel(value string) error {
	switch LogLevel(value) {
	case LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError:
		return nil
	default:
		return fmt.Errorf("METAWEAVE_LOG_LEVEL must be one of debug, info, warn, error")
	}
}

func validateDatabaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil || parsed.Host == "" || parsed.Path == "" || parsed.Path == "/" {
		return errors.New("METAWEAVE_DATABASE_URL must be a valid PostgreSQL URL with host and database")
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return errors.New("METAWEAVE_DATABASE_URL must use postgres or postgresql scheme")
	}
	return nil
}

func validateHTTPAddr(address string) error {
	_, portText, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("METAWEAVE_HTTP_ADDR must use host:port form")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 0 || port > 65535 {
		return errors.New("METAWEAVE_HTTP_ADDR must contain a valid port")
	}
	return nil
}

// aiProviderJSON 是 METAWEAVE_AI_PROVIDERS 中单个提供方的 JSON 形态。
type aiProviderJSON struct {
	Name               string            `json:"name"`
	BaseURL            string            `json:"baseUrl"`
	APIKey             string            `json:"apiKey"`
	Models             map[string]string `json:"models"`
	AllowedDataClasses []string          `json:"allowedDataClasses"`
	Timeout            string            `json:"timeout"`
	MaxRetries         int               `json:"maxRetries"`
}

var aiCapabilityPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{1,63}$`)

func parseAIProviders(raw string) ([]AIProviderConfig, error) {
	var decoded []aiProviderJSON
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil, fmt.Errorf("METAWEAVE_AI_PROVIDERS must be valid JSON: %w", err)
	}
	if len(decoded) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(decoded))
	providers := make([]AIProviderConfig, 0, len(decoded))
	for index, item := range decoded {
		name := strings.TrimSpace(item.Name)
		if name == "" || len(name) > 64 {
			return nil, fmt.Errorf("METAWEAVE_AI_PROVIDERS[%d].name is required", index)
		}
		if seen[name] {
			return nil, fmt.Errorf("METAWEAVE_AI_PROVIDERS contains duplicate provider %q", name)
		}
		seen[name] = true

		parsed, err := url.Parse(strings.TrimSpace(item.BaseURL))
		if err != nil || parsed == nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, fmt.Errorf("METAWEAVE_AI_PROVIDERS[%d].baseUrl must be an http(s) URL with host", index)
		}
		if len(item.Models) == 0 {
			return nil, fmt.Errorf("METAWEAVE_AI_PROVIDERS[%d].models must not be empty", index)
		}
		models := make(map[string]string, len(item.Models))
		for capability, model := range item.Models {
			if !aiCapabilityPattern.MatchString(capability) {
				return nil, fmt.Errorf("METAWEAVE_AI_PROVIDERS[%d].models contains invalid capability %q", index, capability)
			}
			model = strings.TrimSpace(model)
			if model == "" || len(model) > 128 {
				return nil, fmt.Errorf("METAWEAVE_AI_PROVIDERS[%d].models[%q] must be non-empty", index, capability)
			}
			models[capability] = model
		}

		var allowed []string
		seenClass := map[string]bool{}
		for _, class := range item.AllowedDataClasses {
			class = strings.TrimSpace(class)
			switch class {
			case "public", "internal", "sensitive":
			default:
				return nil, fmt.Errorf("METAWEAVE_AI_PROVIDERS[%d].allowedDataClasses contains unknown class %q", index, class)
			}
			if !seenClass[class] {
				seenClass[class] = true
				allowed = append(allowed, class)
			}
		}

		var timeout time.Duration
		if strings.TrimSpace(item.Timeout) != "" {
			timeout, err = time.ParseDuration(item.Timeout)
			if err != nil || timeout <= 0 || timeout > 2*time.Minute {
				return nil, fmt.Errorf("METAWEAVE_AI_PROVIDERS[%d].timeout must be a positive duration up to 2m", index)
			}
		}
		if item.MaxRetries < 0 || item.MaxRetries > 5 {
			return nil, fmt.Errorf("METAWEAVE_AI_PROVIDERS[%d].maxRetries must be between 0 and 5", index)
		}

		providers = append(providers, AIProviderConfig{
			Name:               name,
			BaseURL:            strings.TrimSpace(item.BaseURL),
			APIKey:             item.APIKey,
			Models:             models,
			AllowedDataClasses: allowed,
			Timeout:            timeout,
			MaxRetries:         item.MaxRetries,
		})
	}
	return providers, nil
}

// AIEmbeddingConfig 描述向量化服务；Provider 选择已注册的实现。
type AIEmbeddingConfig struct {
	Provider string
	BaseURL  string
	APIKey   string
	Model    string
	Dim      int
	Timeout  time.Duration
	// Routes 非空时启用分级路由（DEF-047）；此时 Provider 为 "router"，
	// 旧的 BaseURL/Model/Dim/Timeout 仅作为未配置 Routes 时的兼容路径。
	Routes                 []AIEmbeddingProviderConfig
	DefaultDataClass       string
	AllowExternalSensitive bool
}

func loadEmbedding(lookup func(string) (string, bool)) (*AIEmbeddingConfig, error) {
	if routed, err := loadEmbeddingRouter(lookup); err != nil || routed != nil {
		return routed, err
	}
	baseURL := strings.TrimSpace(getenv(lookup, "METAWEAVE_AI_EMBEDDING_BASE_URL"))
	model := strings.TrimSpace(getenv(lookup, "METAWEAVE_AI_EMBEDDING_MODEL"))
	if baseURL == "" && model == "" {
		return nil, nil
	}
	if baseURL == "" || model == "" {
		return nil, errors.New("METAWEAVE_AI_EMBEDDING_BASE_URL and METAWEAVE_AI_EMBEDDING_MODEL must be set together")
	}
	if _, err := url.ParseRequestURI(baseURL); err != nil {
		return nil, fmt.Errorf("METAWEAVE_AI_EMBEDDING_BASE_URL is invalid: %w", err)
	}
	cfg := &AIEmbeddingConfig{
		Provider: strings.ToLower(strings.TrimSpace(getenv(lookup, "METAWEAVE_AI_EMBEDDING_PROVIDER"))),
		BaseURL:  baseURL,
		APIKey:   strings.TrimSpace(getenv(lookup, "METAWEAVE_AI_EMBEDDING_API_KEY")),
		Model:    model,
		Dim:      1024,
		Timeout:  20 * time.Second,
	}
	if cfg.Provider == "" {
		cfg.Provider = "openai"
	}
	if raw := strings.TrimSpace(getenv(lookup, "METAWEAVE_AI_EMBEDDING_DIM")); raw != "" {
		dim, err := strconv.Atoi(raw)
		if err != nil || dim < 64 || dim > 4096 {
			return nil, errors.New("METAWEAVE_AI_EMBEDDING_DIM must be an integer between 64 and 4096")
		}
		cfg.Dim = dim
	}
	var err error
	if cfg.Timeout, err = duration(lookup, "METAWEAVE_AI_EMBEDDING_TIMEOUT", cfg.Timeout); err != nil {
		return nil, err
	}
	if cfg.Timeout < time.Second || cfg.Timeout > 2*time.Minute {
		return nil, errors.New("METAWEAVE_AI_EMBEDDING_TIMEOUT must be between 1s and 2m")
	}
	return cfg, nil
}

func getenv(lookup func(string) (string, bool), key string) string {
	if value, ok := lookup(key); ok {
		return value
	}
	return ""
}
