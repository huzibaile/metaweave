// Package action provides the controlled business action application service.
package action

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	domain "metaweave/internal/domain/action"
	domainaudit "metaweave/internal/domain/audit"
	domaindoc "metaweave/internal/domain/document"
	domainperm "metaweave/internal/domain/permission"
	"metaweave/internal/platform/dbtx"
	"metaweave/internal/platform/id"
)

// Common errors.
var (
	ErrActionNotFound      = errors.New("action not found")
	ErrForbidden           = errors.New("action forbidden")
	ErrAlreadyExists       = domain.ErrAlreadyExists
	ErrInvalidInput        = errors.New("invalid action input")
	ErrUnknownKind         = errors.New("unknown action kind")
	ErrNoPhysicalTable     = errors.New("resource has no published physical table")
	ErrIdempotencyConflict = domain.ErrIdempotencyConflict
)

// PermissionDecider authorizes a principal for an action on a resource.
type PermissionDecider interface {
	Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error)
}

// AuditWriter records audit events.
type AuditWriter interface {
	Write(ctx context.Context, record domainaudit.Record) error
}

// ErrActionTimeout reports that an execution exceeded its server-side deadline.
var ErrActionTimeout = errors.New("action execution timed out")

// Option customizes the action service.
type Option func(*Service)

// WithTimeout bounds a single action execution. Zero disables the deadline.
func WithTimeout(timeout time.Duration) Option {
	return func(s *Service) { s.timeout = timeout }
}

// DocumentWriter performs controlled document writes.
type DocumentWriter interface {
	Create(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.CreateInput) (*domaindoc.Record, error)
	Update(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.UpdateInput) (*domaindoc.Record, error)
	Delete(ctx context.Context, table *domaindoc.ResourceTable, id, actor string) error
}

// Service registers and executes controlled business actions.
type Service struct {
	repo       domain.Repository
	pool       *pgxpool.Pool
	permission PermissionDecider
	documents  DocumentWriter
	schema     domaindoc.SchemaRepository
	audit      AuditWriter
	timeout    time.Duration
	now        func() time.Time
	runInTx    func(ctx context.Context, fn func(ctx context.Context) error) error
}

// NewService creates an action service.
func NewService(
	repo domain.Repository,
	pool *pgxpool.Pool,
	permission PermissionDecider,
	documents DocumentWriter,
	schema domaindoc.SchemaRepository,
	audit AuditWriter,
	opts ...Option,
) *Service {
	s := &Service{
		repo:       repo,
		pool:       pool,
		permission: permission,
		documents:  documents,
		schema:     schema,
		audit:      audit,
		timeout:    0,
		now:        time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	s.runInTx = func(ctx context.Context, fn func(ctx context.Context) error) error {
		return dbtx.RunInTx(ctx, s.pool, fn)
	}
	return s
}

// RegisterAction persists a new action definition.
func (s *Service) RegisterAction(ctx context.Context, a domain.Action, actor string) (*domain.Action, error) {
	if strings.TrimSpace(a.Name) == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	if strings.TrimSpace(a.ResourceID) == "" {
		return nil, fmt.Errorf("%w: resourceId is required", ErrInvalidInput)
	}
	if strings.TrimSpace(a.Permission) == "" {
		return nil, fmt.Errorf("%w: permission is required", ErrInvalidInput)
	}
	switch a.Kind {
	case domain.KindDocumentCreate, domain.KindDocumentUpdate, domain.KindDocumentDelete:
	default:
		return nil, fmt.Errorf("%w: kind %q", ErrInvalidInput, a.Kind)
	}

	a.ID = id.New()
	a.Enabled = true
	a.CreatedAt = s.now()
	a.UpdatedAt = a.CreatedAt
	if err := s.repo.CreateAction(ctx, &a); err != nil {
		return nil, err
	}
	s.writeAudit(ctx, actor, "action.register", a.ResourceID, domainaudit.EffectAllow, "", map[string]any{"name": a.Name, "kind": string(a.Kind)})
	return &a, nil
}

// GetAction returns an action by name.
func (s *Service) GetAction(ctx context.Context, name string) (*domain.Action, error) {
	a, err := s.repo.GetActionByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, ErrActionNotFound
	}
	return a, nil
}

// Execute authorizes, de-duplicates and runs an action inside one transaction.
func (s *Service) Execute(ctx context.Context, name, idempotencyKey, principalID string, input map[string]any) (*domain.Execution, error) {
	if s.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.timeout)
		defer cancel()
	}
	action, err := s.repo.GetActionByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if action == nil || !action.Enabled {
		return nil, ErrActionNotFound
	}

	decision, err := s.permission.Decide(ctx, principalID, action.ResourceID, action.Permission)
	if err != nil {
		return nil, fmt.Errorf("authorize action: %w", err)
	}
	if !decision.Allowed {
		s.writeAudit(ctx, principalID, "action.execute", action.ResourceID, domainaudit.EffectDeny, "forbidden", map[string]any{"name": action.Name})
		return nil, ErrForbidden
	}

	if idempotencyKey != "" {
		existing, err := s.repo.GetExecutionByKey(ctx, action.ID, idempotencyKey)
		if err != nil {
			return nil, err
		}
		if existing != nil {
			if existing.Status == domain.StatusSucceeded {
				return existing, nil
			}
			return nil, ErrIdempotencyConflict
		}
	}

	execution := &domain.Execution{
		ID:             id.New(),
		ActionID:       action.ID,
		IdempotencyKey: idempotencyKey,
		PrincipalID:    principalID,
		Input:          input,
		Status:         domain.StatusSucceeded,
		CreatedAt:      s.now(),
	}

	err = s.runInTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.CreateExecution(txCtx, execution); err != nil {
			return err
		}
		result, err := s.dispatch(txCtx, action, principalID, input)
		if err != nil {
			return err
		}
		execution.Result = result
		if err := s.repo.AppendEvent(txCtx, &domain.Event{
			ID:            id.New(),
			EventType:     string(action.Kind) + ".completed",
			AggregateType: "resource",
			AggregateID:   action.ResourceID,
			Payload: map[string]any{
				"action":    action.Name,
				"principal": principalID,
				"result":    result,
			},
			OccurredAt: s.now(),
		}); err != nil {
			return err
		}
		if err := s.repo.CompleteExecution(txCtx, execution); err != nil {
			return err
		}
		// Commit the audit record with the execution so a successful action can
		// never lack its audit trail.
		s.writeAudit(txCtx, principalID, "action.execute", action.ResourceID, domainaudit.EffectAllow, "", map[string]any{"name": action.Name, "executionId": execution.ID})
		return nil
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			// The execution row is rolled back with the transaction, so the
			// audit record must not reference it.
			s.writeAudit(context.WithoutCancel(ctx), principalID, "action.execute", action.ResourceID, domainaudit.EffectTimeout, "deadline exceeded", map[string]any{"name": action.Name})
			return nil, fmt.Errorf("%w: %w", ErrActionTimeout, context.DeadlineExceeded)
		}
		if errors.Is(err, domain.ErrIdempotencyConflict) && idempotencyKey != "" {
			existing, gerr := s.repo.GetExecutionByKey(ctx, action.ID, idempotencyKey)
			if gerr == nil && existing != nil && existing.Status == domain.StatusSucceeded {
				return existing, nil
			}
			return nil, ErrIdempotencyConflict
		}
		s.writeAudit(ctx, principalID, "action.execute", action.ResourceID, domainaudit.EffectError, err.Error(), map[string]any{"name": action.Name})
		return nil, err
	}

	return execution, nil
}

// ListUnpublished returns outbox events awaiting publication.
func (s *Service) ListUnpublished(ctx context.Context, limit int) ([]domain.Event, error) {
	return s.repo.ListUnpublished(ctx, limit)
}

func (s *Service) dispatch(ctx context.Context, action *domain.Action, principalID string, input map[string]any) (map[string]any, error) {
	table, err := s.schema.GetTable(ctx, action.ResourceID, "")
	if err != nil {
		return nil, fmt.Errorf("resolve physical table: %w", err)
	}
	if table == nil {
		return nil, ErrNoPhysicalTable
	}

	switch action.Kind {
	case domain.KindDocumentCreate:
		data, err := dataField(input)
		if err != nil {
			return nil, err
		}
		rec, err := s.documents.Create(ctx, table, domaindoc.CreateInput{Data: data, Actor: principalID})
		if err != nil {
			return nil, err
		}
		return map[string]any{"id": rec.ID, "version": rec.Version, "data": rec.Data}, nil

	case domain.KindDocumentUpdate:
		recordID, err := stringField(input, "id")
		if err != nil {
			return nil, err
		}
		data, err := dataField(input)
		if err != nil {
			return nil, err
		}
		version, err := intField(input, "version")
		if err != nil {
			return nil, err
		}
		if version <= 0 {
			return nil, fmt.Errorf("%w: version is required and must be positive", ErrInvalidInput)
		}
		rec, err := s.documents.Update(ctx, table, domaindoc.UpdateInput{
			ID:      recordID,
			Data:    data,
			Version: version,
			Actor:   principalID,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"id": rec.ID, "version": rec.Version, "data": rec.Data}, nil

	case domain.KindDocumentDelete:
		recordID, err := stringField(input, "id")
		if err != nil {
			return nil, err
		}
		if err := s.documents.Delete(ctx, table, recordID, principalID); err != nil {
			return nil, err
		}
		return map[string]any{"id": recordID, "deleted": true}, nil
	}
	return nil, ErrUnknownKind
}

func (s *Service) writeAudit(ctx context.Context, principalID, action, resourceID, effect, message string, after map[string]any) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Write(ctx, domainaudit.Record{
		PrincipalID:  principalID,
		Action:       action,
		ResourceKind: domainaudit.ResourceKindAction,
		ResourceID:   resourceID,
		Effect:       effect,
		After:        after,
		Severity:     domainaudit.SeverityInfo,
		Outcome:      effect,
		Message:      message,
	})
}

func dataField(input map[string]any) (map[string]any, error) {
	raw, ok := input["data"]
	if !ok {
		return nil, fmt.Errorf("%w: data is required", ErrInvalidInput)
	}
	data, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: data must be an object", ErrInvalidInput)
	}
	return data, nil
}

func stringField(input map[string]any, key string) (string, error) {
	raw, ok := input[key]
	if !ok {
		return "", fmt.Errorf("%w: %s is required", ErrInvalidInput, key)
	}
	s, ok := raw.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("%w: %s must be a non-empty string", ErrInvalidInput, key)
	}
	return s, nil
}

// intField returns an integer input value. A malformed value is reported
// instead of silently becoming zero, which would bypass optimistic locking.
func intField(input map[string]any, key string) (int64, error) {
	switch v := input[key].(type) {
	case nil:
		return 0, nil
	case int64:
		return v, nil
	case int:
		return int64(v), nil
	case float64:
		if v != float64(int64(v)) {
			return 0, fmt.Errorf("%w: %s must be an integer", ErrInvalidInput, key)
		}
		return int64(v), nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: %s must be an integer", ErrInvalidInput, key)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("%w: %s must be an integer", ErrInvalidInput, key)
	}
}
