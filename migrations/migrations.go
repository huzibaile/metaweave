// Package migrations 暴露嵌入二进制的不可变 SQL 迁移。
package migrations

import "embed"

// FS 包含带版本的迁移。调用方必须将其视为只读。
//
//go:embed *.sql
var FS embed.FS
