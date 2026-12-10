// Package pgerr 对 PostgreSQL 驱动错误进行分类。
package pgerr

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// IsUniqueViolation 报告 err 是否为 unique_violation（SQLSTATE 23505）。
// 当 constraints 非空时，被违反的约束必须是其中之一，
// 以免把主键冲突误判为业务唯一性冲突。
func IsUniqueViolation(err error, constraints ...string) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	if len(constraints) == 0 {
		return true
	}
	for _, c := range constraints {
		if pgErr.ConstraintName == c {
			return true
		}
	}
	return false
}
