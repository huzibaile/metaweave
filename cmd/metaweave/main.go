// Command metaweave 运行 MetaWeave HTTP API 服务器。
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/huzibaile/metaweave/internal/adapter/ai/embedding"
	aigateway "github.com/huzibaile/metaweave/internal/adapter/ai/gateway"
	aitools "github.com/huzibaile/metaweave/internal/adapter/ai/tools"
	"github.com/huzibaile/metaweave/internal/adapter/httpapi"
	"github.com/huzibaile/metaweave/internal/adapter/httpapi/v1"
	outboxwebhook "github.com/huzibaile/metaweave/internal/adapter/outbox/webhook"
	"github.com/huzibaile/metaweave/internal/adapter/postgres"
	postgresaccount "github.com/huzibaile/metaweave/internal/adapter/postgres/account"
	postgresaction "github.com/huzibaile/metaweave/internal/adapter/postgres/action"
	postgresai "github.com/huzibaile/metaweave/internal/adapter/postgres/ai"
	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresautomation "github.com/huzibaile/metaweave/internal/adapter/postgres/automation"
	postgresdesign "github.com/huzibaile/metaweave/internal/adapter/postgres/design"
	postgresdms "github.com/huzibaile/metaweave/internal/adapter/postgres/dms"
	postgresdoc "github.com/huzibaile/metaweave/internal/adapter/postgres/document"
	postgresknowledge "github.com/huzibaile/metaweave/internal/adapter/postgres/knowledge"
	postgresmeta "github.com/huzibaile/metaweave/internal/adapter/postgres/metadata"
	postgresperm "github.com/huzibaile/metaweave/internal/adapter/postgres/permission"
	postgresregistry "github.com/huzibaile/metaweave/internal/adapter/postgres/registry"
	postgresretention "github.com/huzibaile/metaweave/internal/adapter/postgres/retention"
	postgresworkflow "github.com/huzibaile/metaweave/internal/adapter/postgres/workflow"
	"github.com/huzibaile/metaweave/internal/adapter/seeding"
	appaccount "github.com/huzibaile/metaweave/internal/app/account"
	actionsvc "github.com/huzibaile/metaweave/internal/app/action"
	aisvc "github.com/huzibaile/metaweave/internal/app/ai"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	appautomation "github.com/huzibaile/metaweave/internal/app/automation"
	appdesign "github.com/huzibaile/metaweave/internal/app/design"
	appdms "github.com/huzibaile/metaweave/internal/app/dms"
	docsvc "github.com/huzibaile/metaweave/internal/app/document"
	appknowledge "github.com/huzibaile/metaweave/internal/app/knowledge"
	appsvc "github.com/huzibaile/metaweave/internal/app/metadata"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	appregistry "github.com/huzibaile/metaweave/internal/app/registry"
	retentionsvc "github.com/huzibaile/metaweave/internal/app/retention"
	workflowsvc "github.com/huzibaile/metaweave/internal/app/workflow"
	domainai "github.com/huzibaile/metaweave/internal/domain/ai"
	domainknowledge "github.com/huzibaile/metaweave/internal/domain/knowledge"
	"github.com/huzibaile/metaweave/internal/domain/retention"
	"github.com/huzibaile/metaweave/internal/platform/auth"
	"github.com/huzibaile/metaweave/internal/platform/blob"
	"github.com/huzibaile/metaweave/internal/platform/config"
	"github.com/huzibaile/metaweave/internal/platform/metrics"
	"github.com/huzibaile/metaweave/internal/platform/telemetry"
)

// version 是进程版本；发布构建通过 -ldflags "-X main.version=..." 覆盖。
var version = "dev"

// dmsPermission 把文档管理动作映射到权限服务的 dms 资源判定。
type dmsPermission struct {
	permissions *permsvc.Service
}

// Authorize 在权限服务拒绝时返回错误。
func (p dmsPermission) Authorize(ctx context.Context, principalID, action string) error {
	decision, err := p.permissions.Decide(ctx, principalID, "dms", action)
	if err != nil {
		return err
	}
	if !decision.Allowed {
		return fmt.Errorf("permission %s denied", action)
	}
	return nil
}

// designPermission 把设计工作台动作映射到权限服务的 design 资源判定（DEF-034）。
type designPermission struct {
	permissions *permsvc.Service
}

// Authorize 在权限服务拒绝时返回错误；设计草稿按 design.read/design.write（或兼容别名 design.manage）判定。
func (p designPermission) Authorize(ctx context.Context, principalID, action string) error {
	decision, err := p.permissions.Decide(ctx, principalID, "design", action)
	if err != nil {
		return err
	}
	if !decision.Allowed {
		return fmt.Errorf("permission %s denied", action)
	}
	return nil
}

// registryPermission 把私有包仓库动作映射到权限服务的 registry 资源判定（DEF-046）。
type registryPermission struct {
	permissions *permsvc.Service
}

// Authorize 按 registry.read/registry.publish/registry.yank/registry.key.manage 判定。
func (p registryPermission) Authorize(ctx context.Context, actor, action, namespace, name string) error {
	decision, err := p.permissions.Decide(ctx, actor, "registry", action)
	if err != nil {
		return err
	}
	if !decision.Allowed {
		return fmt.Errorf("permission %s denied", action)
	}
	return nil
}

// authAudience 把逗号分隔的受众配置拆成去空白的列表。
func authAudience(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("command failed", "error", err)
		os.Exit(1)
	}
}

func run(arguments []string) error {
	if len(arguments) == 0 {
		return errors.New("usage: metaweave <serve|migrate|token|account|admin>")
	}
	if arguments[0] != "token" && arguments[0] != "account" && arguments[0] != "admin" && len(arguments) != 1 {
		return errors.New("usage: metaweave <serve|migrate|token|account|admin>")
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	configureLogger(cfg.LogLevel)

	signalContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch arguments[0] {
	case "migrate":
		migrationContext, cancel := context.WithTimeout(signalContext, cfg.MigrationTimeout)
		defer cancel()
		version, err := postgres.Migrate(migrationContext, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		slog.Info("migration completed", "version", version)
		return nil
	case "serve":
		return serve(signalContext, cfg)
	case "token":
		return runToken(arguments[1:], cfg, os.Stdout)
	case "account":
		return runAccount(arguments[1:], cfg, os.Stdin, os.Stdout)
	case "admin":
		return runAdmin(arguments[1:], cfg, os.Stdout)
	default:
		return errors.New("usage: metaweave <serve|migrate|token|account|admin>")
	}
}

func serve(ctx context.Context, cfg config.Config) error {
	if cfg.Env == "production" && cfg.AuthMode == "header" {
		return errors.New("生产环境禁止启用 header 认证模式")
	}
	if cfg.AuthMode == "header" {
		slog.Warn("开发认证模式 header 严禁用于生产或公网", "authMode", cfg.AuthMode, "env", cfg.Env)
	}
	connectContext, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	database, err := postgres.Open(connectContext, cfg.DatabaseURL)
	cancel()
	if err != nil {
		return err
	}
	defer database.Close()

	metaRepo := postgresmeta.NewRepository(database)
	permRepo := postgresperm.NewRepository(database)
	auditRepo := postgresaudit.NewRepository(database)
	docSchemaRepo := postgresdoc.NewSchemaRepository(database)
	docRecordRepo := postgresdoc.NewRecordRepository(database)
	actionRepo := postgresaction.NewRepository(database)
	workflowRepo := postgresworkflow.NewRepository(database)
	aiRepo := postgresai.NewRepository(database)

	registry := metrics.NewRegistry()
	auditService := auditsvc.NewService(auditRepo, auditsvc.WithMetrics(registry))
	schemaApplier := docsvc.NewSchemaApplier(database, docSchemaRepo)
	seedSink := seeding.New(permRepo, workflowRepo)
	packageKeys := make(map[string]ed25519.PublicKey, len(cfg.PackageTrustedKeys))
	for keyID, encoded := range cfg.PackageTrustedKeys {
		raw, decodeErr := base64.StdEncoding.DecodeString(encoded)
		if decodeErr != nil || len(raw) != ed25519.PublicKeySize {
			return fmt.Errorf("decode package trusted key %q: invalid ed25519 public key", keyID)
		}
		packageKeys[keyID] = ed25519.PublicKey(raw)
	}
	metaService := appsvc.NewService(metaRepo, auditService, schemaApplier,
		appsvc.WithSeedSink(seedSink),
		appsvc.WithPackageTrust(packageKeys, cfg.RequirePackageSignature))
	permService := permsvc.NewService(permRepo, permsvc.WithAudit(auditService))
	docService := docsvc.NewService(docSchemaRepo, docRecordRepo, auditService)
	// 业务数据全环境统一按权限服务 Decide 默认拒绝与行级数据范围判定。
	docService.SetAccessResolver(permService)
	docService.SetFieldAuthorizer(permService)
	actionService := actionsvc.NewService(actionRepo, database, permService, docService, docSchemaRepo, auditService, actionsvc.WithTimeout(cfg.ActionTimeout))
	workflowService := workflowsvc.NewService(workflowRepo, permService, auditService)
	// 工作流启动/流转前校验关联业务行的行级范围。
	workflowService.SetDocumentAccess(docService)
	docService.SetLifecycleListener(workflowService)

	blobStore, err := blob.NewLocal(cfg.DMSBlobDir)
	if err != nil {
		return fmt.Errorf("init document blob store: %w", err)
	}
	// multipart 大文件会落到 os.TempDir；scratch 镜像与自定义 TMPDIR
	// 可能没有该目录，启动时补齐，避免大文件上传在临时文件阶段失败。
	if tempDir := os.TempDir(); tempDir != "" {
		if mkErr := os.MkdirAll(tempDir, 0o750); mkErr != nil {
			return fmt.Errorf("prepare temp dir: %w", mkErr)
		}
	}
	dmsService := appdms.NewService(postgresdms.NewRepository(database), blobStore)
	dmsService.SetAuditWriter(auditService)
	dmsService.SetMaxUpload(cfg.DMSMaxUploadBytes)
	dmsService.SetLockTTL(cfg.DMSLockTTL)
	dmsService.SetAuthorizer(dmsPermission{permissions: permService})
	dmsService.SetEnforcePermissions(cfg.DMSEnforcePermissions)
	slog.Info("document management enabled", "blobDir", blobStore.Root(), "enforcePermissions", cfg.DMSEnforcePermissions)

	// 设计工作台草稿（DEF-034）：按 design.read/design.write/design.manage 权限门控（ADR-058）。
	designService := appdesign.NewService(
		postgresdesign.NewRepository(database),
		appdesign.WithAuthorizer(designPermission{permissions: permService}),
		appdesign.WithAuditWriter(auditService),
	)

	aiGateway := aigateway.New(aiProviderSpecs(cfg.AIProviders),
		aigateway.WithMetrics(registry),
		aigateway.WithDefaultTimeout(cfg.AIGatewayTimeout),
		aigateway.WithCircuitCooldown(cfg.AICircuitCooldown),
	)
	var knowledgeRetriever domainknowledge.Retriever
	if cfg.AIEmbedding != nil {
		embedder, err := embedding.NewFromConfig(cfg.AIEmbedding, embedding.WithMetrics(registry))
		if err != nil {
			return fmt.Errorf("init embedding provider: %w", err)
		}
		knowledgeService := appknowledge.NewService(postgresknowledge.NewRepository(database), embedder, permService,
			appknowledge.WithMetrics(registry))
		docService.SetKnowledgeIndexer(knowledgeService)
		knowledgeRetriever = knowledgeService
		slog.Info("ai knowledge retrieval enabled", "provider", cfg.AIEmbedding.Provider,
			"model", embedder.Model(), "dim", embedder.Dimension())
	}
	aiOptions := []aisvc.Option{
		aisvc.WithMetrics(registry),
		aisvc.WithOperations(aiRepo),
		aisvc.WithTool(aitools.NewDocumentLookup(metaService, docSchemaRepo, docService)),
	}
	if knowledgeRetriever != nil {
		aiOptions = append(aiOptions, aisvc.WithRetriever(knowledgeRetriever))
	}
	aiService := aisvc.NewService(aiRepo, aiGateway, permService, auditService, aiOptions...)
	aiDesignService := aisvc.NewDesignService(aiRepo, aiGateway, metaService, auditService)

	var publisher actionsvc.EventHandler
	if cfg.OutboxWebhookURL != "" {
		publisher = outboxwebhook.New(cfg.OutboxWebhookURL, cfg.OutboxWebhookSecret, outboxwebhook.WithTimeout(cfg.OutboxWebhookTimeout))
		slog.Info("outbox webhook delivery enabled", "url", cfg.OutboxWebhookURL)
	}
	// 租约必须覆盖最坏情况的一批投递耗时（batch × 单次 Webhook
	// 超时），否则慢批会被其他实例重复抢占（S6-002 §3）。
	relayBatch := 100
	relayLease := time.Duration(relayBatch)*cfg.OutboxWebhookTimeout + time.Minute
	relay := actionsvc.NewRelay(actionRepo, publisher).WithRegistry(registry).WithBatch(relayBatch).WithLease(relayLease)
	relayContext, stopRelay := context.WithCancel(ctx)
	defer stopRelay()
	var background sync.WaitGroup
	defer background.Wait()
	background.Add(1)
	go func() {
		defer background.Done()
		if err := relay.Run(relayContext); err != nil {
			slog.Error("outbox relay stopped", "error", err)
		}
	}()
	background.Add(1)
	go func() {
		defer background.Done()
		if err := aiService.RunWorker(relayContext, aisvc.WorkerOptions{}); err != nil {
			slog.Error("ai async worker stopped", "error", err)
		}
	}()

	shutdownTracing, err := telemetry.Setup(ctx, cfg.OTELEndpoint, version, cfg.OTELInsecure)
	if err != nil {
		return fmt.Errorf("set up tracing: %w", err)
	}
	defer func() {
		shutdownContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownTracing(shutdownContext); err != nil {
			slog.Warn("shutdown tracing", "error", err)
		}
	}()

	retentionService := retentionsvc.NewService(postgresretention.NewStore(database), retention.Policy{
		AuditDays:     cfg.RetentionAuditDays,
		ExecutionDays: cfg.RetentionExecutionDays,
		OutboxDays:    cfg.RetentionOutboxDays,
		DocumentDays:  cfg.RetentionDocumentDays,
		BatchSize:     cfg.RetentionBatchSize,
		MaxBatches:    cfg.RetentionMaxBatches,
	}, retentionsvc.WithMetrics(registry))

	// 受控 DSL 异步 Job（DEF-022）：服务负责提交/取消，后台 worker 领取并执行。
	automationService := appautomation.NewService(postgresautomation.NewRepository(database), auditService, appautomation.Options{})
	background.Add(1)
	go func() {
		defer background.Done()
		if err := automationService.RunWorker(relayContext, appautomation.WorkerOptions{}); err != nil {
			slog.Error("automation worker stopped", "error", err)
		}
	}()

	// 私有包仓库与签名制品分发（DEF-046）：生产按 registry 资源授权。
	registryService := appregistry.NewService(postgresregistry.NewStore(database),
		appregistry.WithAuthorizer(registryPermission{permissions: permService}))

	services := httpapi.Services{
		Metadata:     metaService,
		Permission:   permService,
		Documents:    v1.DocumentServices{Schema: docSchemaRepo, Service: docService},
		Actions:      actionService,
		AI:           aiService,
		AIOps:        aiService,
		AIDesign:     aiDesignService,
		Workflows:    workflowService,
		Retention:    retentionService,
		DMS:          dmsService,
		DesignDrafts: designService,
		OpsAudit:     auditService,
		Automation:   automationService,
		Registry:     registryService,
	}

	apiOptions := []httpapi.Option{httpapi.WithRegistry(registry), httpapi.WithOperationsToken(cfg.OperationsToken), httpapi.WithCollectors(func(reg *metrics.Registry) {
		reg.GaugeFunc("metaweave_db_pool_conns", "数据库连接池连接数",
			map[string]string{"state": "acquired"}, func() float64 { return float64(database.Stat().AcquiredConns()) })
		reg.GaugeFunc("metaweave_db_pool_conns", "数据库连接池连接数",
			map[string]string{"state": "idle"}, func() float64 { return float64(database.Stat().IdleConns()) })
		reg.GaugeFunc("metaweave_db_pool_conns", "数据库连接池连接数",
			map[string]string{"state": "total"}, func() float64 { return float64(database.Stat().TotalConns()) })
		reg.GaugeFunc("metaweave_db_pool_max_conns", "数据库连接池上限",
			nil, func() float64 { return float64(database.Stat().MaxConns()) })
	})}
	switch cfg.AuthMode {
	case "jwt":
		authenticator, authErr := auth.NewJWTAuthenticator(auth.JWTConfig{
			Secret:   []byte(cfg.AuthJWTSecret),
			Issuer:   cfg.AuthJWTIssuer,
			Audience: authAudience(cfg.AuthAudience),
		})
		if authErr != nil {
			return fmt.Errorf("configure authenticator: %w", authErr)
		}
		// 本地账号口令登录（DEF-053）：登录令牌带 jti，登出/改密/禁用后会话立即失效。
		accountService := appaccount.NewService(
			postgresaccount.NewRepository(database),
			permService,
			func(principalID, sessionID string, expiresAt time.Time) (string, error) {
				return auth.NewSessionToken([]byte(cfg.AuthJWTSecret), cfg.AuthJWTIssuer, principalID, auth.KindUser, authAudience(cfg.AuthAudience), sessionID, expiresAt)
			},
			appaccount.WithAudit(auditService),
		)
		services.Accounts = accountService
		apiOptions = append(apiOptions, httpapi.WithAuthenticator(auth.NewSessionCheckingAuthenticator(authenticator, accountService)))
	case "oidc":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		authenticator, authErr := auth.NewJWKSAuthenticator(ctx, auth.JWKSConfig{
			URL:      cfg.AuthJWKSURL,
			Issuer:   cfg.AuthJWTIssuer,
			Audience: authAudience(cfg.AuthAudience),
		})
		cancel()
		if authErr != nil {
			return fmt.Errorf("configure authenticator: %w", authErr)
		}
		apiOptions = append(apiOptions, httpapi.WithAuthenticator(authenticator))
	}

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpapi.NewHandler(database, services, apiOptions...),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen for HTTP: %w", err)
	}

	serveErrors := make(chan error, 1)
	go func() {
		serveErrors <- server.Serve(listener)
	}()
	slog.Info("server started", "address", listener.Addr().String())

	select {
	case err := <-serveErrors:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP: %w", err)
		}
		return nil
	case <-ctx.Done():
		slog.Info("shutdown signal received", "timeout", cfg.ShutdownTimeout.String())
		shutdownContext, shutdownCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer shutdownCancel()
		if err := server.Shutdown(shutdownContext); err != nil {
			_ = server.Close()
			return fmt.Errorf("shut down HTTP server: %w", err)
		}
		if err := <-serveErrors; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP during shutdown: %w", err)
		}
		slog.Info("shutdown complete", "timeout", cfg.ShutdownTimeout.String())
		return nil
	}
}

// aiProviderSpecs 把配置转换为 AI 网关的提供方描述。
func aiProviderSpecs(configs []config.AIProviderConfig) []aigateway.ProviderSpec {
	specs := make([]aigateway.ProviderSpec, 0, len(configs))
	for _, p := range configs {
		classes := make([]domainai.DataClassification, 0, len(p.AllowedDataClasses))
		for _, class := range p.AllowedDataClasses {
			classes = append(classes, domainai.DataClassification(class))
		}
		specs = append(specs, aigateway.ProviderSpec{
			Name:               p.Name,
			BaseURL:            p.BaseURL,
			APIKey:             p.APIKey,
			Models:             p.Models,
			AllowedDataClasses: classes,
			Timeout:            p.Timeout,
			MaxRetries:         p.MaxRetries,
		})
	}
	return specs
}

func configureLogger(level config.LogLevel) {
	var slogLevel slog.Level
	switch level {
	case config.LogLevelDebug:
		slogLevel = slog.LevelDebug
	case config.LogLevelInfo:
		slogLevel = slog.LevelInfo
	case config.LogLevelWarn:
		slogLevel = slog.LevelWarn
	case config.LogLevelError:
		slogLevel = slog.LevelError
	default:
		slogLevel = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: slogLevel}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, opts)))
}
