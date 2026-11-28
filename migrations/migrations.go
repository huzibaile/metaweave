// Package migrations exposes the immutable SQL migrations embedded in the binary.
package migrations

import "embed"

// FS contains versioned migrations. Callers must treat it as read-only.
//
//go:embed *.sql
var FS embed.FS
