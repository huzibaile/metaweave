// Package action 提供受控业务动作的应用服务。
package action

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/action"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// 常见错误。
var (
	ErrActionNotFound      = errors.New("action not found")
	ErrForbidden           = errors.New("action forbidden")
	ErrAlreadyExists       = domain.ErrAlreadyExists
	ErrInvalidInput        = errors.New("invalid action input")
	ErrUnknownKind         = errors.New("unknown action kind")
	ErrNoPhysicalTable     = errors.New("resource has no published physical table")
	ErrIdempotencyConflict = domain.ErrIdempotencyConflict
	ErrDeadLetterNotFound  = errors.New("outbox dead letter not found")
)

// PermissionDecider 为某主体对某资源执行某动作进行授权判定。
type PermissionDecider interface {
	Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error)
}

// AuditWriter 记录审计事件。
type AuditWriter interface {
	Write(ctx context.Context, record domainaudit.Record) error
}

// ErrActionTimeout 表示某次执行超出了服务端截止时间。
var ErrActionTimeout = errors.New("action execution timed out")

// Option 用于定制动作服务。
type Option func(*Service)

// WithTimeout 限制单次动作执行的时长。零表示禁用截止时间。
func WithTimeout(timeout time.Duration) Option {
	return func(s *Service) { s.timeout = timeout }
}

// DocumentWriter 执行受控的文档写入。
type DocumentWriter interface {
	Create(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.CreateInput) (*domaindoc.Record, error)
	Update(ctx context.Context, table *domaindoc.ResourceTable, input domaindoc.UpdateInput) (*domaindoc.Record, error)
	Delete(ctx context.Context, table *domaindoc.ResourceTable, id, actor string) error
}

// Service 注册并执行受控业务动作。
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

// NewService 创建一个动作服务。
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

// RegisterAction 持久化一个新的动作定义。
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
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateAction(ctx, &a); err != nil {
			return err
		}
		return s.writeAudit(ctx, actor, "action.register", a.ResourceID, domainaudit.EffectAllow, "", map[string]any{"name": a.Name, "kind": string(a.Kind)})
	}); err != nil {
		return nil, err
	}
	return &a, nil
}

// GetAction 按名称返回动作。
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

// ListActions 返回动作定义；resourceID 非空时只返回该资源的动作。
func (s *Service) ListActions(ctx context.Context, resourceID string) ([]domain.Action, error) {
	actions, err := s.repo.ListActions(ctx, strings.TrimSpace(resourceID))
	if err != nil {
		return nil, err
	}
	if actions == nil {
		return []domain.Action{}, nil
	}
	return actions, nil
}

// Execute 授权与幂等查重在事务外完成，随后把创建执行记录、
// 运行动作、追加 outbox 与审计放入同一事务；并发同 key 由唯一
// 索引兜底（后到者得到 ErrIdempotencyConflict 或既有成功结果）。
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
		// 拒绝类审计是 best-effort：操作已被拒绝，审计失败
		// 不能把 403 改写成 500；失败由审计服务记录日志与指标。
		_ = s.writeAudit(ctx, principalID, "action.execute", action.ResourceID, domainaudit.EffectDeny, "forbidden", map[string]any{"name": action.Name})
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
		// 将审计记录与执行一并提交，确保一次成功的动作
		// 绝不会缺少审计轨迹（ADR-031）。
		return s.writeAudit(txCtx, principalID, "action.execute", action.ResourceID, domainaudit.EffectAllow, "", map[string]any{"name": action.Name, "executionId": execution.ID})
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			// 执行记录会随事务一起回滚，因此
			// 审计记录不得引用它。
			// 事务已回滚，补偿记录只能 best-effort。
			_ = s.writeAudit(context.WithoutCancel(ctx), principalID, "action.execute", action.ResourceID, domainaudit.EffectTimeout, "deadline exceeded", map[string]any{"name": action.Name})
			return nil, fmt.Errorf("%w: %w", ErrActionTimeout, context.DeadlineExceeded)
		}
		if errors.Is(err, domain.ErrIdempotencyConflict) && idempotencyKey != "" {
			existing, gerr := s.repo.GetExecutionByKey(ctx, action.ID, idempotencyKey)
			if gerr == nil && existing != nil && existing.Status == domain.StatusSucceeded {
				return existing, nil
			}
			return nil, ErrIdempotencyConflict
		}
		// 事务已回滚，失败记录 best-effort。
		_ = s.writeAudit(ctx, principalID, "action.execute", action.ResourceID, domainaudit.EffectError, err.Error(), map[string]any{"name": action.Name})
		return nil, err
	}

	return execution, nil
}

// ListUnpublished 返回等待发布的 outbox 事件（不含死信）。
func (s *Service) ListUnpublished(ctx context.Context, limit int) ([]domain.Event, error) {
	return s.repo.ListUnpublished(ctx, limit)
}

// ListDeadLettered 返回超过重试上限、等待人工处理的 outbox 事件。
func (s *Service) ListDeadLettered(ctx context.Context, limit int) ([]domain.Event, error) {
	return s.repo.ListDeadLettered(ctx, limit)
}

// ReplayDeadLetter 重置死信事件，让其重新进入中继队列。
func (s *Service) ReplayDeadLetter(ctx context.Context, id string) error {
	ok, err := s.repo.ReplayDeadLettered(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrDeadLetterNotFound
	}
	return nil
}

func (s *Service) dispatch(ctx context.Context, action *domain.Action, principalID string, input map[string]any) (map[string]any, error) {
	ctx = domaindoc.WithPrincipal(ctx, principalID)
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

func (s *Service) writeAudit(ctx context.Context, principalID, action, resourceID, effect, message string, after map[string]any) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Write(ctx, domainaudit.Record{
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

// intField 返回整数输入值。格式错误的值会被报告，
// 而不是静默变成零，从而绕过乐观锁。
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
