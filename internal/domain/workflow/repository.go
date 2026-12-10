package workflow

import (
	"context"
	"time"
)

// Repository persists workflow definitions, instances and history.
type Repository interface {
	CreateDefinition(ctx context.Context, d *Definition) error
	GetDefinition(ctx context.Context, id string) (*Definition, error)
	GetDefinitionByResourceLogical(ctx context.Context, resourceID, logicalID string) (*Definition, error)
	ListDefinitionsByResource(ctx context.Context, resourceID string) ([]Definition, error)
	UpdateDefinition(ctx context.Context, d *Definition) error

	CreateInstance(ctx context.Context, i *Instance) error
	GetInstance(ctx context.Context, id string) (*Instance, error)
	GetInstanceByDocument(ctx context.Context, workflowID, documentID string) (*Instance, error)
	UpdateInstanceState(ctx context.Context, id, fromState, toState string, version int, updatedAt time.Time) error

	AppendHistory(ctx context.Context, h *History, idempotencyKey string) error
	GetHistoryByKey(ctx context.Context, instanceID, idempotencyKey string) (*History, error)
	ListHistory(ctx context.Context, instanceID string) ([]History, error)
}
