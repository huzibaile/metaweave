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
	"github.com/huzibaile/metaweave/internal/platform/config"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

// usageAccount 是 account 子命令的命令行用法提示。
const usageAccount = `usage:
  metaweave account create --username <name> [--display-name <n>] [--email <e>] [--admin]   (初始口令从 stdin 读取；--admin 同时授予 platform_admin)
  metaweave account set-password --username <name>                                    (新口令从 stdin 读取)
  metaweave account disable --username <name>
  metaweave account enable --username <name>
  metaweave account unlock --username <name>
  metaweave account revoke-sessions --username <name>`

// runAccount 执行本地账号运维子命令（DEF-053）。
// 口令只从 stdin 读取（一行，末尾换行会被去掉），避免出现在 shell 历史与进程列表。
func runAccount(arguments []string, cfg config.Config, in io.Reader, out io.Writer) error {
	if len(arguments) == 0 {
		return errors.New(usageAccount)
	}
	sub := arguments[0]
	switch sub {
	case "create", "set-password", "disable", "enable", "unlock", "revoke-sessions":
	default:
		return fmt.Errorf("unknown account subcommand %q\n%s", sub, usageAccount)
	}
	fs := flag.NewFlagSet("account "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	username := fs.String("username", "", "登录用户名")
	displayName := fs.String("display-name", "", "显示名（默认同用户名）")
	email := fs.String("email", "", "邮箱")
	adminFlag := fs.Bool("admin", false, "创建账号时同时授予 platform_admin 角色")
	if err := fs.Parse(arguments[1:]); err != nil {
		return fmt.Errorf("%w: %v", errors.New(usageAccount), err)
	}
	if fs.NArg() > 0 || strings.TrimSpace(*username) == "" {
		return errors.New(usageAccount)
	}
	if *adminFlag && sub != "create" {
		return errors.New(usageAccount)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return withAccountService(ctx, cfg, func(service *appaccount.Service, database *pgxpool.Pool) error {
		switch sub {
		case "create":
			password, err := readAccountPassword(in)
			if err != nil {
				return err
			}
			var principalID string
			err = dbtx.RunInTx(ctx, database, func(txCtx context.Context) error {
				principal, createErr := service.CreateAccount(txCtx, *username, *displayName, *email, password)
				if createErr != nil {
					return createErr
				}
				principalID = principal.ID
				if !*adminFlag {
					return nil
				}
				_, _, grantErr := grantPlatformAdminInTx(txCtx, database, *username)
				return grantErr
			})
			if err != nil {
				return err
			}
			_, writeErr := fmt.Fprintf(out, "account %s created; principal id: %s\n", appaccount.NormalizeUsername(*username), principalID)
			return writeErr
		case "set-password":
			password, err := readAccountPassword(in)
			if err != nil {
				return err
			}
			if err := service.SetPassword(ctx, *username, password); err != nil {
				return err
			}
			_, writeErr := fmt.Fprintf(out, "password updated for %s; all sessions revoked\n", appaccount.NormalizeUsername(*username))
			return writeErr
		case "disable", "enable":
			disabled := sub == "disable"
			if err := service.SetDisabled(ctx, *username, disabled); err != nil {
				return err
			}
			_, writeErr := fmt.Fprintf(out, "account %s %sd\n", appaccount.NormalizeUsername(*username), sub)
			return writeErr
		case "unlock":
			if err := service.Unlock(ctx, *username); err != nil {
				return err
			}
			_, writeErr := fmt.Fprintf(out, "account %s unlocked\n", appaccount.NormalizeUsername(*username))
			return writeErr
		case "revoke-sessions":
			n, err := service.RevokeSessions(ctx, *username)
			if err != nil {
				return err
			}
			_, writeErr := fmt.Fprintf(out, "revoked %d session(s) for %s\n", n, appaccount.NormalizeUsername(*username))
			return writeErr
		}
		return errors.New(usageAccount)
	})
}

// withAccountService 连接数据库并构造账号服务。
func withAccountService(ctx context.Context, cfg config.Config, fn func(*appaccount.Service, *pgxpool.Pool) error) error {
	database, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer database.Close()
	auditService := auditsvc.NewService(postgresaudit.NewRepository(database))
	permissionService := permsvc.NewService(postgresperm.NewRepository(database), permsvc.WithAudit(auditService))
	service := appaccount.NewService(postgresaccount.NewRepository(database), permissionService, nil, appaccount.WithAudit(auditService))
	return fn(service, database)
}

// readAccountPassword 从 stdin 读取一行口令，去掉末尾换行。
func readAccountPassword(in io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(in, 4096))
	if err != nil {
		return "", fmt.Errorf("read password from stdin: %w", err)
	}
	password := strings.TrimRight(string(data), "\r\n")
	if password == "" {
		return "", errors.New("password must be provided on stdin")
	}
	return password, nil
}
