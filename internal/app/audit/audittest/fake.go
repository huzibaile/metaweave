// Package audittest 提供用于单元测试的内存版假审计仓储。
package audittest

import (
	"context"
	"errors"

	domain "github.com/huzibaile/metaweave/internal/domain/audit"
)

// Repository 是假的审计仓储。
type Repository struct {
	Records []domain.Record
	// Fail 使后续写入返回错误，用于验证审计 fail-closed 语义。
	Fail bool
}

// NewRepository 返回一个新的假仓储。
func NewRepository() *Repository {
	return &Repository{}
}

// Create 追加一条记录。
func (r *Repository) Create(ctx context.Context, record *domain.Record) error {
	if r.Fail {
		return errors.New("audit repository unavailable")
	}
	r.Records = append(r.Records, *record)
	return nil
}

// Write 使用审计服务接口追加一条记录。
func (r *Repository) Write(ctx context.Context, record domain.Record) error {
	if r.Fail {
		return errors.New("audit repository unavailable")
	}
	r.Records = append(r.Records, record)
	return nil
}
