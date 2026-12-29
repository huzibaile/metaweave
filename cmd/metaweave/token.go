package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/huzibaile/metaweave/internal/adapter/postgres"
	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/platform/auth"
	"github.com/huzibaile/metaweave/internal/platform/config"
)

// tokenAuditWriter 写入签发审计；单独抽出便于测试替换数据库写入。
var tokenAuditWriter = writeTokenAuditToDatabase

// writeTokenAuditToDatabase 连接审计库并写入一条运维审计记录。
func writeTokenAuditToDatabase(ctx context.Context, databaseURL string, record domainaudit.Record) error {
	database, err := postgres.Open(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("token issue: connect audit database: %w", err)
	}
	defer database.Close()
	if err := postgresaudit.NewRepository(database).Create(ctx, &record); err != nil {
		return fmt.Errorf("token issue: write audit: %w", err)
	}
	return nil
}

// usageToken 是 token 子命令的命令行用法提示。
const usageToken = "usage: metaweave token issue --subject <principal-id> [--kind user|service] [--ttl 12h] [--audience a,b]"

// runToken 执行 token 子命令。它读取与服务器相同的 JWT 配置
// （METAWEAVE_AUTH_MODE、METAWEAVE_AUTH_JWT_SECRET、METAWEAVE_AUTH_JWT_ISSUER、
// METAWEAVE_AUTH_AUDIENCE），签发绑定主体与过期时间的 HS256 令牌并只把令牌
// 写到 out，不写日志，方便运维脚本直接捕获。
func runToken(arguments []string, cfg config.Config, out io.Writer) error {
	if len(arguments) == 0 || arguments[0] != "issue" {
		return errors.New(usageToken)
	}
	fs := flag.NewFlagSet("token issue", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	subject := fs.String("subject", "", "主体 ID（principal UUID）")
	kind := fs.String("kind", string(auth.KindUser), "主体类型：user 或 service")
	ttl := fs.Duration("ttl", 12*time.Hour, "令牌有效期")
	audience := fs.String("audience", cfg.AuthAudience, "期望受众（逗号分隔）")
	if err := fs.Parse(arguments[1:]); err != nil {
		return fmt.Errorf("%w: %v", errors.New(usageToken), err)
	}
	if fs.NArg() > 0 {
		return errors.New(usageToken)
	}
	if cfg.AuthMode != "jwt" {
		return errors.New("token issue requires METAWEAVE_AUTH_MODE=jwt; oidc tokens are issued by the identity provider")
	}
	subject = trimStringPtr(subject)
	if *subject == "" {
		return errors.New("token issue: --subject is required")
	}
	if *ttl <= 0 {
		return errors.New("token issue: --ttl must be positive")
	}
	principalKind := auth.Kind(strings.TrimSpace(*kind))
	switch principalKind {
	case auth.KindUser, auth.KindService:
	default:
		return fmt.Errorf("token issue: --kind must be user or service, got %q", *kind)
	}
	expiresAt := time.Now().Add(*ttl)
	token, err := auth.NewTokenWithAudience([]byte(cfg.AuthJWTSecret), cfg.AuthJWTIssuer, *subject, principalKind, authAudience(*audience), expiresAt)
	if err != nil {
		return fmt.Errorf("token issue: %w", err)
	}
	record := domainaudit.Record{
		ID:           uuid.NewString(),
		Timestamp:    time.Now().UTC(),
		PrincipalID:  "system",
		Action:       "auth.token.issue",
		ResourceKind: "mw_principal",
		ResourceID:   *subject,
		Effect:       domainaudit.EffectAllow,
		After: map[string]any{
			"subject":    *subject,
			"kind":       string(principalKind),
			"audience":   authAudience(*audience),
			"ttlSeconds": int64(*ttl / time.Second),
			"expiresAt":  expiresAt.UTC().Format(time.RFC3339),
		},
		Message: "运维 CLI 签发用户令牌",
	}
	auditContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := tokenAuditWriter(auditContext, cfg.DatabaseURL, record); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, token); err != nil {
		return fmt.Errorf("token issue: %w", err)
	}
	return nil
}

// trimStringPtr 返回去除首尾空白后的字符串副本，避免验证后仍使用原始入参。
func trimStringPtr(value *string) *string {
	trimmed := strings.TrimSpace(*value)
	return &trimmed
}
