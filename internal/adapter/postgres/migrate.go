// Package postgres 提供基于 PostgreSQL 的仓储与 schema 迁移。
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/huzibaile/metaweave/migrations"
)

// migrationLockID 是应用专用的 PostgreSQL advisory lock 键。
// 它使 MetaWeave 迁移串行执行，同时不会锁定业务事务。
const migrationLockID int64 = 0x4D45544156453031

var (
	configureGooseOnce sync.Once
	configureGooseErr  error
)

// Migrate 应用待执行的迁移并返回当前已应用的版本。
// 它有意与服务启动流程分离。
func Migrate(ctx context.Context, databaseURL string) (version int64, returnErr error) {
	if err := configureGoose(); err != nil {
		return 0, err
	}

	// 显式解析，避免格式错误的 URL 出现在返回的错误中。
	if _, err := pgx.ParseConfig(databaseURL); err != nil {
		return 0, errors.New("invalid PostgreSQL configuration")
	}

	lockConnection, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return 0, fmt.Errorf("connect for migration lock: %w", err)
	}
	defer func() {
		unlockContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = lockConnection.Exec(unlockContext, "SELECT pg_advisory_unlock($1)", migrationLockID)
		_ = lockConnection.Close(unlockContext)
	}()

	if _, err := lockConnection.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockID); err != nil {
		return 0, fmt.Errorf("acquire migration lock: %w", err)
	}

	database, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return 0, fmt.Errorf("open migration database: %w", err)
	}
	defer database.Close()
	database.SetMaxOpenConns(1)

	if err := goose.UpContext(ctx, database, "."); err != nil {
		return 0, fmt.Errorf("apply migrations: %w", err)
	}
	version, err = goose.GetDBVersionContext(ctx, database)
	if err != nil {
		return 0, fmt.Errorf("read migration version: %w", err)
	}
	return version, nil
}

func configureGoose() error {
	configureGooseOnce.Do(func() {
		goose.SetBaseFS(migrations.FS)
		configureGooseErr = goose.SetDialect("postgres")
	})
	if configureGooseErr != nil {
		return fmt.Errorf("configure migrations: %w", configureGooseErr)
	}
	return nil
}
