// Package dbtx 提供基于 context 传递的数据库事务抽象，使仓储
// 无需修改方法签名即可参与由服务启动的环境事务。
package dbtx

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Querier 是仓储使用的 pgxpool.Pool 与 pgx.Tx 的子集。
type Querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type txKey struct{}

// WithTx 返回携带 tx 的 context。
func WithTx(ctx context.Context, tx pgx.Tx) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

// From 在存在环境事务时返回该事务，否则返回 pool。
func From(ctx context.Context, pool *pgxpool.Pool) Querier {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok && tx != nil {
		return tx
	}
	return pool
}

// InTx 报告 ctx 是否已携带事务。
func InTx(ctx context.Context) bool {
	tx, ok := ctx.Value(txKey{}).(pgx.Tx)
	return ok && tx != nil
}

// TxRunner 由能够开启事务的仓储实现。
type TxRunner interface {
	RunInTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// RunInTxOn 在 repo 支持时于其拥有的事务中运行 fn，
// 否则直接运行。服务借此让事务处理保持可选。
func RunInTxOn(ctx context.Context, repo any, fn func(ctx context.Context) error) error {
	if tx, ok := repo.(TxRunner); ok {
		return tx.RunInTx(ctx, fn)
	}
	return fn(ctx)
}

// RunInTx 在事务中运行 fn。当 ctx 已携带事务时，
// fn 在该事务中运行，不会开启嵌套事务。
func RunInTx(ctx context.Context, pool *pgxpool.Pool, fn func(ctx context.Context) error) error {
	if InTx(ctx) {
		return fn(ctx)
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	txCtx := WithTx(ctx, tx)
	if err := fn(txCtx); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	return tx.Commit(ctx)
}
