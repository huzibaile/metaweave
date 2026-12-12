// Package audittest 提供用于单元测试的内存版假审计仓储。
package audittest

import (
	"context"

	domain "github.com/huzibaile/metaweave/internal/domain/audit"
)

// Repository 是假的审计仓储。
type Repository struct {
	Records []domain.Record
}

// NewRepository 返回一个新的假仓储。
func NewRepository() *Repository {
	return &Repository{}
}

// Create 追加一条记录。
func (r *Repository) Create(ctx context.Context, record *domain.Record) error {
	r.Records = append(r.Records, *record)
	return nil
}

// Write 使用审计服务接口追加一条记录。
func (r *Repository) Write(ctx context.Context, record domain.Record) error {
	r.Records = append(r.Records, record)
	return nil
}
