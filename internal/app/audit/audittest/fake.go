// Package audittest provides an in-memory fake audit repository for unit tests.
package audittest

import (
	"context"

	domain "metaweave/internal/domain/audit"
)

// Repository is a fake audit repository.
type Repository struct {
	Records []domain.Record
}

// NewRepository returns a new fake repository.
func NewRepository() *Repository {
	return &Repository{}
}

// Create appends a record.
func (r *Repository) Create(ctx context.Context, record *domain.Record) error {
	r.Records = append(r.Records, *record)
	return nil
}

// Write appends a record using the audit service interface.
func (r *Repository) Write(ctx context.Context, record domain.Record) error {
	r.Records = append(r.Records, record)
	return nil
}
