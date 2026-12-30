//go:build integration

package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/huzibaile/metaweave/internal/adapter/postgres"
	postgresaccount "github.com/huzibaile/metaweave/internal/adapter/postgres/account"
	postgresperm "github.com/huzibaile/metaweave/internal/adapter/postgres/permission"
	permsvc "github.com/huzibaile/metaweave/internal/app/permission"
	"github.com/huzibaile/metaweave/internal/platform/config"
)

func t001CLITestDB(t *testing.T) string {
	t.Helper()
	baseURL := os.Getenv("METAWEAVE_TEST_DATABASE_URL")
	if baseURL == "" {
		t.Skip("METAWEAVE_TEST_DATABASE_URL 未设置")
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("解析测试库 URL 失败: %v", err)
	}
	name := fmt.Sprintf("metaweave_t001_cli_%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, baseURL)
	if err != nil {
		t.Fatalf("连接管理库失败: %v", err)
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = conn.Close(ctx)
		t.Fatalf("创建测试库失败: %v", err)
	}
	_ = conn.Close(ctx)
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		c, err := pgx.Connect(cctx, baseURL)
		if err != nil {
			t.Logf("清理连接失败: %v", err)
			return
		}
		defer c.Close(cctx)
		if _, err := c.Exec(cctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Logf("清理测试库 %s 失败: %v", name, err)
		}
	})

	u.Path = "/" + name
	dbURL := u.String()
	if _, err := postgres.Migrate(ctx, dbURL); err != nil {
		t.Fatalf("执行迁移失败: %v", err)
	}
	return dbURL
}

func t001OpenPool(t *testing.T, dbURL string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		t.Fatalf("打开连接池失败: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func t001CountQuery(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("统计查询失败: %v", err)
	}
	return n
}

func TestT001CLIGrantAdminFlow(t *testing.T) {
	dbURL := t001CLITestDB(t)
	pool := t001OpenPool(t, dbURL)
	ctx := context.Background()
	cfg := config.Config{DatabaseURL: dbURL, Env: "development"}

	createOut := &strings.Builder{}
	if err := runAccount([]string{"create", "--username", "operator01"}, cfg, strings.NewReader("Passw0rd!2026\n"), createOut); err != nil {
		t.Fatalf("创建普通本地账号失败: %v", err)
	}
	acctRepo := postgresaccount.NewRepository(pool)
	operator, err := acctRepo.GetByUsername(ctx, "operator01")
	if err != nil || operator == nil {
		t.Fatalf("读取 operator01 失败: %v", err)
	}

	permService := permsvc.NewService(postgresperm.NewRepository(pool))
	dec, err := permService.Decide(ctx, operator.PrincipalID, permsvc.PlatformResource, permsvc.ActionPermissionManage)
	if err != nil || dec.Allowed {
		t.Fatalf("未授权账号不应有 permission.manage: dec=%+v err=%v", dec, err)
	}

	if err := runAdmin([]string{"grant", "--username", "ghost_missing"}, cfg, io.Discard); err == nil {
		t.Fatal("对不存在账号执行 admin grant 必须报错")
	}
	if err := runAdmin([]string{"grant"}, cfg, io.Discard); err == nil {
		t.Fatal("缺少 --username 必须报错")
	}

	t.Setenv("METAWEAVE_DATABASE_URL", dbURL)
	if err := run([]string{"admin", "grant", "--username", "operator01"}); err != nil {
		t.Fatalf("run 入口执行 admin grant 失败: %v", err)
	}

	roleID := t001CountQuery(t, pool, `SELECT COUNT(*) FROM mw_role WHERE name = 'platform_admin' AND system = true`)
	if roleID != 1 {
		t.Fatalf("内置 platform_admin 角色应恰好 1 个，实际 %d", roleID)
	}
	for _, action := range []string{permsvc.ActionPermissionManage, permsvc.ActionPackageManage} {
		d, err := permService.Decide(ctx, operator.PrincipalID, permsvc.PlatformResource, action)
		if err != nil || !d.Allowed || d.Effect != "allow" || d.DataScope != "all" {
			t.Fatalf("授权后主体对 %s 应有 DataScope=all 的 allow，实际 %+v err=%v", action, d, err)
		}
	}
	assignCount := func() int {
		return t001CountQuery(t, pool, `SELECT COUNT(*) FROM mw_role_assignment ra JOIN mw_role r ON r.id=ra.role_id WHERE ra.principal_id=$1 AND r.name='platform_admin'`, operator.PrincipalID)
	}
	if n := assignCount(); n != 1 {
		t.Fatalf("角色分配记录应为 1 条，实际 %d", n)
	}
	bootstrapAudit := t001CountQuery(t, pool, `SELECT COUNT(*) FROM mw_audit WHERE action='permission.bootstrap_admin' AND after->>'principalId'=$1`, operator.PrincipalID)
	if bootstrapAudit < 1 {
		t.Fatalf("同事务应写入 permission.bootstrap_admin 审计，实际 %d 条", bootstrapAudit)
	}

	// 重复执行幂等成功。
	if err := runAdmin([]string{"grant", "--username", "operator01"}, cfg, io.Discard); err != nil {
		t.Fatalf("重复 admin grant 应幂等成功，实际 %v", err)
	}
	if n := assignCount(); n != 1 {
		t.Fatalf("重复授权后角色分配仍应为 1 条，实际 %d", n)
	}

	// 管理员手动追加的 deny 与额外 grant 不得被初始化/迁移清理或重复插入。
	roleUUID := t001CountQuery(t, pool, `SELECT COUNT(*) FROM mw_role WHERE name='platform_admin'`)
	if roleUUID != 1 {
		t.Fatalf("角色数异常: %d", roleUUID)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mw_grant (id, role_id, resource_id, action, effect, data_scope, created_at, created_by)
		SELECT gen_random_uuid(), id, 'dms', 'dms.admin', 'deny', 'all', now(), 'manual_admin' FROM mw_role WHERE name='platform_admin'
		UNION ALL
		SELECT gen_random_uuid(), id, 'custom_res', 'read', 'allow', 'self', now(), 'manual_admin' FROM mw_role WHERE name='platform_admin'`); err != nil {
		t.Fatalf("插入手动规则失败: %v", err)
	}

	rawSQL, err := os.ReadFile("../../migrations/000040_platform_admin_role.sql")
	if err != nil {
		t.Fatalf("读取迁移 SQL 失败: %v", err)
	}
	upPart := strings.Split(string(rawSQL), "-- +goose Down")[0]
	var stmts []string
	inStmt := false
	for _, line := range strings.Split(upPart, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "-- +goose StatementBegin" {
			inStmt = true
			continue
		}
		if trimmed == "-- +goose StatementEnd" {
			inStmt = false
			continue
		}
		if inStmt {
			stmts = append(stmts, line)
		}
	}
	if len(stmts) == 0 {
		t.Fatal("迁移 SQL 未使用 StatementBegin/End 包裹")
	}
	if _, err := pool.Exec(ctx, strings.Join(stmts, "\n")); err != nil {
		t.Fatalf("迁移 SQL 重复执行失败: %v", err)
	}
	if err := runAdmin([]string{"grant", "--username", "operator01"}, cfg, io.Discard); err != nil {
		t.Fatalf("手动规则存在时 admin grant 仍应成功: %v", err)
	}

	platformGrants := t001CountQuery(t, pool, `SELECT COUNT(*) FROM mw_grant g JOIN mw_role r ON r.id=g.role_id WHERE r.name='platform_admin'`)
	if platformGrants != 4 {
		t.Fatalf("重跑迁移后 platform_admin 应保留 2 条内置 allow + 2 条手动规则且无重复，实际 %d 条", platformGrants)
	}
	manualDeny := t001CountQuery(t, pool, `SELECT COUNT(*) FROM mw_grant g JOIN mw_role r ON r.id=g.role_id WHERE r.name='platform_admin' AND g.resource_id='dms' AND g.action='dms.admin' AND g.effect='deny'`)
	if manualDeny != 1 {
		t.Fatalf("手动 deny 规则不得被删除，实际 %d", manualDeny)
	}

	// 已禁用账号拒绝授予且角色数不变。
	if err := runAccount([]string{"create", "--username", "disabled01"}, cfg, strings.NewReader("Passw0rd!2026\n"), io.Discard); err != nil {
		t.Fatalf("创建 disabled01 失败: %v", err)
	}
	if err := runAccount([]string{"disable", "--username", "disabled01"}, cfg, strings.NewReader(""), io.Discard); err != nil {
		t.Fatalf("禁用 disabled01 失败: %v", err)
	}
	if err := runAdmin([]string{"grant", "--username", "disabled01"}, cfg, io.Discard); err == nil {
		t.Fatal("已禁用账号执行 admin grant 必须返回错误")
	}
	disAcct, _ := acctRepo.GetByUsername(ctx, "disabled01")
	if n := t001CountQuery(t, pool, `SELECT COUNT(*) FROM mw_role_assignment WHERE principal_id=$1`, disAcct.PrincipalID); n != 0 {
		t.Fatalf("已禁用账号不得分配角色，实际分配 %d 个", n)
	}
}

func TestT001AccountCreateAdminAndAtomicRollback(t *testing.T) {
	dbURL := t001CLITestDB(t)
	pool := t001OpenPool(t, dbURL)
	cfg := config.Config{DatabaseURL: dbURL, Env: "development"}
	ctx := context.Background()

	out := &strings.Builder{}
	if err := runAccount([]string{"create", "--username", "rootboss", "--admin"}, cfg, strings.NewReader("RootPass!2026\n"), out); err != nil {
		t.Fatalf("account create --admin 失败: %v", err)
	}
	if !strings.Contains(out.String(), "principal id:") {
		t.Fatalf("输出应包含 principal id，实际 %q", out.String())
	}
	acctRepo := postgresaccount.NewRepository(pool)
	acct, err := acctRepo.GetByUsername(ctx, "rootboss")
	if err != nil || acct == nil || acct.PasswordHash == "" || acct.Disabled() {
		t.Fatalf("新管理员账号状态异常: %+v err=%v", acct, err)
	}
	permService := permsvc.NewService(postgresperm.NewRepository(pool))
	for _, action := range []string{permsvc.ActionPermissionManage, permsvc.ActionPackageManage} {
		d, err := permService.Decide(ctx, acct.PrincipalID, permsvc.PlatformResource, action)
		if err != nil || !d.Allowed {
			t.Fatalf("create --admin 创建的主体应拥有 %s，实际 %+v err=%v", action, d, err)
		}
	}
	if n := t001CountQuery(t, pool, `SELECT COUNT(*) FROM mw_audit WHERE action='permission.bootstrap_admin' AND after->>'principalId'=$1`, acct.PrincipalID); n != 1 {
		t.Fatalf("create --admin 应写 1 条 bootstrap_admin 审计，实际 %d", n)
	}
	if err := runAccount([]string{"create", "--username", "weakpass", "--admin"}, cfg, strings.NewReader("123\n"), io.Discard); err == nil {
		t.Fatal("弱口令 create 必须失败")
	}

	// 在缺少内置角色的库上，create --admin 授角色失败必须整体回滚账号与主体创建。
	pool.Exec(ctx, `DELETE FROM mw_role WHERE name = 'platform_admin'`)
	if err := runAccount([]string{"create", "--username", "rollback01", "--admin"}, cfg, strings.NewReader("Passw0rd!2026\n"), io.Discard); err == nil {
		t.Fatal("内置角色缺失时 create --admin 必须报错")
	}
	rbAcct, err := acctRepo.GetByUsername(ctx, "rollback01")
	if err != nil || rbAcct != nil {
		t.Fatalf("事务回滚后本地账号 rollback01 不应存在，实际 %+v err=%v", rbAcct, err)
	}
	if n := t001CountQuery(t, pool, `SELECT COUNT(*) FROM mw_principal WHERE name = 'rollback01'`); n != 0 {
		t.Fatalf("事务回滚后主体 rollback01 不应残留，实际 %d 条", n)
	}
}
