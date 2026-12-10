// Package workflow provides the workflow application service.
package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"metaweave/internal/domain/audit"
	domainperm "metaweave/internal/domain/permission"
	domain "metaweave/internal/domain/workflow"
	"metaweave/internal/platform/dbtx"
	"metaweave/internal/platform/id"
)

// Common application errors.
var (
	ErrInvalidInput = errors.New("invalid workflow input")
	ErrForbidden    = errors.New("workflow transition forbidden")
	ErrNotFound     = domain.ErrDefinitionNotFound
)

// PermissionDecider authorizes a principal for a resource action.
type PermissionDecider interface {
	Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error)
}

// AuditWriter records audit events.
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// Service registers workflows and drives document instances.
type Service struct {
	repo       domain.Repository
	permission PermissionDecider
	audit      AuditWriter
	now        func() time.Time
	runInTx    func(ctx context.Context, fn func(context.Context) error) error
}

// NewService creates a workflow service.
func NewService(repo domain.Repository, permission PermissionDecider, audit AuditWriter) *Service {
	s := &Service{
		repo:       repo,
		permission: permission,
		audit:      audit,
		now:        time.Now,
	}
	s.runInTx = func(ctx context.Context, fn func(context.Context) error) error {
		return dbtx.RunInTxOn(ctx, s.repo, fn)
	}
	return s
}

// RegisterDefinition validates and stores a workflow definition.
func (s *Service) RegisterDefinition(ctx context.Context, def domain.Definition, actor string) (*domain.Definition, error) {
	def.LogicalID = strings.TrimSpace(def.LogicalID)
	def.ResourceID = strings.TrimSpace(def.ResourceID)
	if err := def.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	def.ID = id.New()
	def.CreatedAt = s.now()
	def.CreatedBy = actor

	err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateDefinition(ctx, &def); err != nil {
			return err
		}
		return s.writeAudit(ctx, actor, "workflow.register", def.ResourceID, def.LogicalID, nil, map[string]any{
			"workflowId": def.ID,
			"states":     len(def.States),
		})
	})
	if err != nil {
		return nil, err
	}
	return &def, nil
}

// ListDefinitionsByResource returns the workflows bound to one resource.
func (s *Service) ListDefinitionsByResource(ctx context.Context, resourceID string) ([]domain.Definition, error) {
	if strings.TrimSpace(resourceID) == "" {
		return nil, fmt.Errorf("%w: resourceId is required", ErrInvalidInput)
	}
	return s.repo.ListDefinitionsByResource(ctx, resourceID)
}

// Start creates an instance for a document. Starting twice returns the existing
// instance so callers can retry safely.
func (s *Service) Start(ctx context.Context, workflowID, documentID, actor string) (*domain.Instance, error) {
	if strings.TrimSpace(workflowID) == "" || strings.TrimSpace(documentID) == "" {
		return nil, fmt.Errorf("%w: workflowId and documentId are required", ErrInvalidInput)
	}
	def, err := s.repo.GetDefinition(ctx, workflowID)
	if err != nil {
		return nil, err
	}
	if def == nil {
		return nil, domain.ErrDefinitionNotFound
	}

	now := s.now()
	inst := domain.Instance{
		ID:           id.New(),
		WorkflowID:   def.ID,
		DocumentID:   documentID,
		CurrentState: def.InitialState,
		Version:      1,
		CreatedAt:    now,
		UpdatedAt:    now,
		CreatedBy:    actor,
	}
	err = s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateInstance(ctx, &inst); err != nil {
			return err
		}
		return s.writeAudit(ctx, actor, "workflow.start", def.ResourceID, documentID, nil, map[string]any{
			"instanceId": inst.ID,
			"state":      inst.CurrentState,
		})
	})
	if errors.Is(err, domain.ErrInstanceExists) {
		existing, getErr := s.repo.GetInstanceByDocument(ctx, workflowID, documentID)
		if getErr != nil {
			return nil, getErr
		}
		if existing != nil {
			return existing, nil
		}
	}
	if err != nil {
		return nil, err
	}
	return &inst, nil
}

// Transition applies one transition to an instance after authorization.
func (s *Service) Transition(ctx context.Context, instanceID, action, actor, idempotencyKey string) (*domain.Instance, *domain.History, error) {
	if strings.TrimSpace(instanceID) == "" || strings.TrimSpace(action) == "" {
		return nil, nil, fmt.Errorf("%w: instanceId and action are required", ErrInvalidInput)
	}
	inst, err := s.repo.GetInstance(ctx, instanceID)
	if err != nil {
		return nil, nil, err
	}
	if inst == nil {
		return nil, nil, domain.ErrInstanceNotFound
	}
	def, err := s.repo.GetDefinition(ctx, inst.WorkflowID)
	if err != nil {
		return nil, nil, err
	}
	if def == nil {
		return nil, nil, domain.ErrDefinitionNotFound
	}

	// An idempotent replay returns the recorded outcome even when the instance
	// has advanced since the original request.
	if idempotencyKey != "" {
		existing, err := s.repo.GetHistoryByKey(ctx, inst.ID, idempotencyKey)
		if err != nil {
			return nil, nil, err
		}
		if existing != nil {
			return inst, existing, nil
		}
	}

	if def.IsFinal(inst.CurrentState) {
		return nil, nil, fmt.Errorf("%w: state %q is final", domain.ErrInvalidTransition, inst.CurrentState)
	}
	tr, ok := def.FindTransition(action, inst.CurrentState)
	if !ok {
		return nil, nil, fmt.Errorf("%w: %q from %q", domain.ErrInvalidTransition, action, inst.CurrentState)
	}
	if err := s.authorize(ctx, actor, def.ResourceID, tr.Permission); err != nil {
		return nil, nil, err
	}

	now := s.now()
	history := domain.History{
		ID:         id.New(),
		InstanceID: inst.ID,
		Action:     action,
		FromState:  inst.CurrentState,
		ToState:    tr.To,
		Actor:      actor,
		CreatedAt:  now,
	}
	err = s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.UpdateInstanceState(ctx, inst.ID, inst.CurrentState, tr.To, inst.Version, now); err != nil {
			return err
		}
		if err := s.repo.AppendHistory(ctx, &history, idempotencyKey); err != nil {
			return err
		}
		return s.writeAudit(ctx, actor, "workflow.transition", def.ResourceID, inst.DocumentID,
			map[string]any{"state": inst.CurrentState},
			map[string]any{"state": tr.To, "action": action, "instanceId": inst.ID},
		)
	})
	if errors.Is(err, domain.ErrDuplicateTransition) {
		// A concurrent request committed the same idempotent transition first.
		existing, getErr := s.repo.GetHistoryByKey(ctx, inst.ID, idempotencyKey)
		if getErr == nil && existing != nil {
			fresh, instErr := s.repo.GetInstance(ctx, inst.ID)
			if instErr != nil {
				return nil, nil, instErr
			}
			return fresh, existing, nil
		}
	}
	if err != nil {
		return nil, nil, err
	}

	inst.CurrentState = tr.To
	inst.Version++
	inst.UpdatedAt = now
	return inst, &history, nil
}

// GetInstance returns one instance.
func (s *Service) GetInstance(ctx context.Context, instanceID string) (*domain.Instance, error) {
	inst, err := s.repo.GetInstance(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, domain.ErrInstanceNotFound
	}
	return inst, nil
}

// History returns applied transitions for an instance in order.
func (s *Service) History(ctx context.Context, instanceID string) ([]domain.History, error) {
	if _, err := s.GetInstance(ctx, instanceID); err != nil {
		return nil, err
	}
	return s.repo.ListHistory(ctx, instanceID)
}

func (s *Service) authorize(ctx context.Context, principalID, resourceID, permission string) error {
	if strings.TrimSpace(permission) == "" {
		if strings.TrimSpace(principalID) == "" {
			return fmt.Errorf("%w: principal is required", ErrForbidden)
		}
		return nil
	}
	if s.permission == nil {
		return fmt.Errorf("%w: permission %q", ErrForbidden, permission)
	}
	decision, err := s.permission.Decide(ctx, principalID, resourceID, permission)
	if err != nil {
		return fmt.Errorf("authorize transition: %w", err)
	}
	if !decision.Allowed {
		return fmt.Errorf("%w: permission %q", ErrForbidden, permission)
	}
	return nil
}

// writeAudit records a best-effort management action. Audit failures are
// logged by the audit service and never abort the business operation.
func (s *Service) writeAudit(ctx context.Context, principalID, action, resourceID, targetID string, before, after map[string]any) error {
	if s.audit == nil {
		return nil
	}
	_ = s.audit.Write(ctx, audit.Record{
		Timestamp:    s.now(),
		PrincipalID:  principalID,
		Action:       action,
		ResourceKind: audit.ResourceKindWorkflow,
		ResourceID:   resourceID,
		Effect:       audit.EffectAllow,
		Before:       before,
		After:        after,
		Message:      targetID,
	})
	return nil
}
