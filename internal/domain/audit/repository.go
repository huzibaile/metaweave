package audit

import "context"

// Repository provides persistence for audit records.
type Repository interface {
	Create(ctx context.Context, r *Record) error
}
