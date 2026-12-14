package workflow

import (
	"context"
	"time"
)

// Repository 持久化工作流定义、实例和历史。
type Repository interface {
	CreateDefinition(ctx context.Context, d *Definition) error
	CreateDefinitionVersion(ctx context.Context, d *Definition, previousID string) error
	GetDefinition(ctx context.Context, id string) (*Definition, error)
	GetDefinitionByResourceLogical(ctx context.Context, resourceID, logicalID string) (*Definition, error)
	ListDefinitionsByResource(ctx context.Context, resourceID string) ([]Definition, error)

	CreateInstance(ctx context.Context, i *Instance) error
	GetInstance(ctx context.Context, id string) (*Instance, error)
	GetInstanceByDocument(ctx context.Context, workflowID, documentID string) (*Instance, error)
	ListInstancesByDocument(ctx context.Context, documentID string) ([]Instance, error)
	UpdateInstanceState(ctx context.Context, id, fromState, toState string, version int, updatedAt time.Time) error
	SetInstanceDisposed(ctx context.Context, id string, version int, disposedAt *time.Time, reason string) error

	AppendHistory(ctx context.Context, h *History, idempotencyKey string) error
	GetHistoryByKey(ctx context.Context, instanceID, idempotencyKey string) (*History, error)
	ListHistory(ctx context.Context, instanceID string) ([]History, error)
}
