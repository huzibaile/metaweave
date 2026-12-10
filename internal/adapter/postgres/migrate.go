// Package postgres provides PostgreSQL-backed repositories and schema migrations.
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

	"metaweave/migrations"
)

// migrationLockID is an application-specific PostgreSQL advisory lock key.
// It serializes MetaWeave migrations without locking business transactions.
const migrationLockID int64 = 0x4D45544156453031

var (
	configureGooseOnce sync.Once
	configureGooseErr  error
)

// Migrate applies pending migrations and returns the current applied version.
// It is intentionally separate from service startup.
func Migrate(ctx context.Context, databaseURL string) (version int64, returnErr error) {
	if err := configureGoose(); err != nil {
		return 0, err
	}

	// Parse explicitly so malformed URLs are not reflected in returned errors.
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
