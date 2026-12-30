package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/huzibaile/metaweave/internal/adapter/postgres"
	postgresaccount "github.com/huzibaile/metaweave/internal/adapter/postgres/account"
	postgresaudit "github.com/huzibaile/metaweave/internal/adapter/postgres/audit"
	postgresperm "github.com/huzibaile/metaweave/internal/adapter/postgres/permission"
	appaccount "github.com/huzibaile/metaweave/internal/app/account"
	auditsvc "github.com/huzibaile/metaweave/internal/app/audit"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	"github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/platform/config"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

// usageAdmin 是 admin 运维子命令的命令行用法提示。
const usageAdmin = `usage:
  metaweave admin grant --username <username>`

// runAdmin 执行平台管理员运维授权命令（PRD Q-02、契约第 4 节），仅允许本地命令行调用，
// 不提供公开 HTTP 自举入口。
func runAdmin(arguments []string, cfg config.Config, out io.Writer) error {
	if len(arguments) == 0 || arguments[0] != "grant" {
		return errors.New(usageAdmin)
	}
	fs := flag.NewFlagSet("admin grant", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	username := fs.String("username", "", "本地登录用户名")
	if err := fs.Parse(arguments[1:]); err != nil || fs.NArg() > 0 || strings.TrimSpace(*username) == "" {
		return errors.New(usageAdmin)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	database, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer database.Close()

	var principalID, roleID string
	err = dbtx.RunInTx(ctx, database, func(txCtx context.Context) error {
		var innerErr error
		principalID, roleID, innerErr = grantPlatformAdminInTx(txCtx, database, *username)
		return innerErr
	})
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintf(out, "account %s granted %s; principal id: %s; role id: %s\n",
		appaccount.NormalizeUsername(*username), permsvc.PlatformAdminRoleName, principalID, roleID)
	return writeErr
}

// grantPlatformAdminInTx 在当前事务内校验目标本地账号存在且未禁用，绑定 platform_admin
// 角色（重复绑定幂等）并写入 permission.bootstrap_admin 审计；审计失败则事务回滚。
func grantPlatformAdminInTx(ctx context.Context, database *pgxpool.Pool, username string) (string, string, error) {
	accountRepo := postgresaccount.NewRepository(database)
	acct, err := accountRepo.GetByUsername(ctx, appaccount.NormalizeUsername(username))
	if err != nil {
		return "", "", err
	}
	if acct == nil {
		return "", "", fmt.Errorf("%w: 本地账号 %q 不存在", appaccount.ErrNotFound, username)
	}
	if acct.Disabled() {
		return "", "", fmt.Errorf("%w: 本地账号 %q 已被禁用", appaccount.ErrDisabled, acct.Username)
	}
	auditService := auditsvc.NewService(postgresaudit.NewRepository(database))
	permService := permsvc.NewService(postgresperm.NewRepository(database), permsvc.WithAudit(auditService))
	role, err := permService.GetRoleByName(ctx, permsvc.PlatformAdminRoleName)
	if err != nil {
		if errors.Is(err, permsvc.ErrNotFound) {
			return "", "", errors.New("内置角色 platform_admin 不存在，请先执行 metaweave migrate")
		}
		return "", "", err
	}
	if err := permService.AssignRole(ctx, acct.PrincipalID, role.ID, "system"); err != nil {
		return "", "", err
	}
	if err := auditService.Write(ctx, audit.Record{
		Timestamp:    time.Now().UTC(),
		PrincipalID:  "system",
		Action:       "permission.bootstrap_admin",
		ResourceKind: audit.ResourceKindRole,
		ResourceID:   role.ID,
		Effect:       audit.EffectAllow,
		Severity:     audit.SeverityWarning,
		Outcome:      "granted",
		Message:      "运维 CLI 授予平台管理员角色",
		After: map[string]any{
			"username":    acct.Username,
			"principalId": acct.PrincipalID,
			"roleName":    permsvc.PlatformAdminRoleName,
			"roleId":      role.ID,
		},
	}); err != nil {
		return "", "", err
	}
	return acct.PrincipalID, role.ID, nil
}
