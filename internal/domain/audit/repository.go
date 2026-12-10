package audit

import "context"

// Repository 为审计记录提供持久化。
type Repository interface {
	Create(ctx context.Context, r *Record) error
}
