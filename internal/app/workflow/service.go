// Package workflow 提供工作流应用服务。
package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	domain "github.com/huzibaile/metaweave/internal/domain/workflow"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// 常见应用错误。
var (
	ErrInvalidInput = errors.New("invalid workflow input")
	ErrForbidden    = errors.New("workflow transition forbidden")
	ErrNotFound     = domain.ErrDefinitionNotFound
)

// PermissionDecider 为某主体对某资源的动作进行授权判定。
type PermissionDecider interface {
	Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error)
}

// AuditWriter 记录审计事件。
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// DocumentAccess 在工作流入口校验关联业务行是否在主体数据范围内。
type DocumentAccess interface {
	AuthorizeDocument(ctx context.Context, resourceID, documentID, action, principalID string) error
}

// Service 注册工作流并驱动文档实例。
type Service struct {
	repo       domain.Repository
	permission PermissionDecider
	documents  DocumentAccess
	audit      AuditWriter
	now        func() time.Time
	runInTx    func(ctx context.Context, fn func(context.Context) error) error
}

// SetDocumentAccess 注册业务行范围校验器。未注册时保持兼容模式。
func (s *Service) SetDocumentAccess(d DocumentAccess) {
	s.documents = d
}

// NewService 创建一个工作流服务。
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

// RegisterDefinition 校验并存储工作流定义。
func (s *Service) RegisterDefinition(ctx context.Context, def domain.Definition, actor string) (*domain.Definition, error) {
	def.LogicalID = strings.TrimSpace(def.LogicalID)
	def.ResourceID = strings.TrimSpace(def.ResourceID)
	if err := def.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	def.ID = id.New()
	if def.Version == 0 {
		def.Version = 1
	}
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

// ListDefinitionsByResource 返回绑定到某个资源的工作流。
func (s *Service) ListDefinitionsByResource(ctx context.Context, resourceID string) ([]domain.Definition, error) {
	if strings.TrimSpace(resourceID) == "" {
		return nil, fmt.Errorf("%w: resourceId is required", ErrInvalidInput)
	}
	return s.repo.ListDefinitionsByResource(ctx, resourceID)
}

// Start 为文档创建一个实例。重复启动会返回已存在的
// 实例，以便调用方安全重试。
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
	if s.documents != nil {
		if err := s.documents.AuthorizeDocument(ctx, def.ResourceID, documentID, "document.update", actor); err != nil {
			return nil, err
		}
	}

	now := s.now()
	inst := domain.Instance{
		ID:              id.New(),
		WorkflowID:      def.ID,
		WorkflowVersion: def.Version,
		DocumentID:      documentID,
		CurrentState:    def.InitialState,
		Version:         1,
		CreatedAt:       now,
		UpdatedAt:       now,
		CreatedBy:       actor,
	}
	err = s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateInstance(ctx, &inst); err != nil {
			return err
		}
		if err := s.createTask(ctx, *def, &inst, inst.CurrentState, actor, now); err != nil {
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

// Transition 在授权后对实例应用一个流转。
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

	// 幂等重放会返回已记录的结果，即使实例
	// 自原始请求以来已向前推进。
	if idempotencyKey != "" {
		existing, err := s.repo.GetHistoryByKey(ctx, inst.ID, idempotencyKey)
		if err != nil {
			return nil, nil, err
		}
		if existing != nil {
			return inst, existing, nil
		}
	}

	if inst.DisposedAt != nil {
		return nil, nil, fmt.Errorf("%w: document %s is deleted", domain.ErrInstanceDisposed, inst.DocumentID)
	}

	if def.IsFinal(inst.CurrentState) {
		return nil, nil, fmt.Errorf("%w: state %q is final", domain.ErrInvalidTransition, inst.CurrentState)
	}
	tr, ok := def.FindTransition(action, inst.CurrentState)
	if !ok {
		return nil, nil, fmt.Errorf("%w: %q from %q", domain.ErrInvalidTransition, action, inst.CurrentState)
	}
	if err := s.enforceTask(ctx, *def, inst, actor); err != nil {
		return nil, nil, err
	}
	stateMeta, _ := def.StateByCode(inst.CurrentState)
	countersign := stateMeta.SignMode == "all"
	var csTask *domain.Task
	if countersign {
		csTask, err = s.repo.GetTask(ctx, inst.ID, inst.CurrentState)
		if err != nil {
			return nil, nil, err
		}
		if csTask == nil {
			return nil, nil, fmt.Errorf("%w: state %q", domain.ErrTaskRequired, inst.CurrentState)
		}
		isSigner := false
		for _, signer := range csTask.Signers {
			if signer == actor {
				isSigner = true
				break
			}
		}
		if !isSigner {
			return nil, nil, fmt.Errorf("%w: %q", domain.ErrNotSigner, actor)
		}
	}
	if err := s.authorize(ctx, actor, def.ResourceID, tr.Permission); err != nil {
		return nil, nil, err
	}
	if s.documents != nil {
		if err := s.documents.AuthorizeDocument(ctx, def.ResourceID, inst.DocumentID, "document.update", actor); err != nil {
			return nil, nil, err
		}
	}

	now := s.now()
	fromState := inst.CurrentState
	history := domain.History{
		ID:         id.New(),
		InstanceID: inst.ID,
		Action:     action,
		FromState:  inst.CurrentState,
		ToState:    tr.To,
		Actor:      actor,
		CreatedAt:  now,
	}
	pendingSignoff := false
	err = s.runInTx(ctx, func(ctx context.Context) error {
		if countersign {
			decision := "approve"
			if tr.Veto {
				decision = "veto"
			}
			if err := s.repo.AppendSignoff(ctx, &domain.Signoff{
				TaskID: csTask.ID, SignerID: actor, Decision: decision, CreatedAt: now,
			}); err != nil {
				return err
			}
			signoffs, err := s.repo.ListSignoffs(ctx, csTask.ID)
			if err != nil {
				return err
			}
			approved := make(map[string]bool, len(signoffs))
			for _, signoff := range signoffs {
				if signoff.Decision == "approve" {
					approved[signoff.SignerID] = true
				}
			}
			complete := tr.Veto
			if !complete {
				complete = true
				for _, signer := range csTask.Signers {
					if !approved[signer] {
						complete = false
						break
					}
				}
			}
			if err := s.writeAudit(ctx, actor, "workflow.task.signoff", def.ResourceID, csTask.ID,
				nil, map[string]any{
					"taskId": csTask.ID, "instanceId": inst.ID, "decision": decision,
					"approved": len(approved), "required": len(csTask.Signers), "complete": complete,
				}); err != nil {
				return err
			}
			if !complete {
				// 会签尚未集齐：记录本次意见并占用幂等键，但状态机不推进。
				history.ToState = fromState
				if err := s.repo.AppendHistory(ctx, &history, idempotencyKey); err != nil {
					return err
				}
				pendingSignoff = true
				return nil
			}
		}
		if err := s.repo.UpdateInstanceState(ctx, inst.ID, fromState, tr.To, inst.Version, now); err != nil {
			return err
		}
		if err := s.repo.AppendHistory(ctx, &history, idempotencyKey); err != nil {
			return err
		}
		if err := s.repo.CompleteTask(ctx, inst.ID, fromState); err != nil {
			return err
		}
		if err := s.createTask(ctx, *def, inst, tr.To, actor, now); err != nil {
			return err
		}
		return s.writeAudit(ctx, actor, "workflow.transition", def.ResourceID, inst.DocumentID,
			map[string]any{"state": fromState},
			map[string]any{"state": tr.To, "action": action, "instanceId": inst.ID},
		)
	})
	if errors.Is(err, domain.ErrDuplicateTransition) {
		// 一个并发请求先提交了相同的幂等流转。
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
	if pendingSignoff {
		// 已记录本轮会签意见，但尚未满足全部会签人，不推进状态机。
		return inst, &history, nil
	}

	inst.CurrentState = tr.To
	inst.Version++
	inst.UpdatedAt = now
	return inst, &history, nil
}

// DisposeDocument 处置文档关联的所有流程实例。它由文档软删除
// 在同一事务中调用，失败会使删除回滚。
func (s *Service) DisposeDocument(ctx context.Context, documentID, actor, reason string) error {
	instances, err := s.repo.ListInstancesByDocument(ctx, documentID)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	return s.runInTx(ctx, func(ctx context.Context) error {
		for i := range instances {
			inst := &instances[i]
			if inst.DisposedAt != nil {
				continue
			}
			if err := s.repo.SetInstanceDisposed(ctx, inst.ID, inst.Version, &now, reason); err != nil {
				return err
			}
			if err := s.repo.AppendHistory(ctx, &domain.History{
				ID:         id.New(),
				InstanceID: inst.ID,
				Action:     "dispose",
				FromState:  inst.CurrentState,
				ToState:    inst.CurrentState,
				Actor:      actor,
				CreatedAt:  now,
			}, ""); err != nil {
				return err
			}
		}
		return nil
	})
}

// RestoreDocument 在文档恢复时重新开放其流程实例。
func (s *Service) RestoreDocument(ctx context.Context, documentID, actor string) error {
	instances, err := s.repo.ListInstancesByDocument(ctx, documentID)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	return s.runInTx(ctx, func(ctx context.Context) error {
		for i := range instances {
			inst := &instances[i]
			if inst.DisposedAt == nil {
				continue
			}
			if err := s.repo.SetInstanceDisposed(ctx, inst.ID, inst.Version, nil, ""); err != nil {
				return err
			}
			if err := s.repo.AppendHistory(ctx, &domain.History{
				ID:         id.New(),
				InstanceID: inst.ID,
				Action:     "restore",
				FromState:  inst.CurrentState,
				ToState:    inst.CurrentState,
				Actor:      actor,
				CreatedAt:  now,
			}, ""); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetInstance 返回一个实例。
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

// History 按顺序返回实例已应用的流转。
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

// enforceTask 在离开有待办策略的状态前校验任务存在且操作者
// 持有任务当前要求的权限。升级后要求的是升级权限。
func (s *Service) enforceTask(ctx context.Context, def domain.Definition, inst *domain.Instance, actor string) error {
	state, ok := def.StateByCode(inst.CurrentState)
	if !ok || state.AssigneePermission == "" {
		return nil
	}
	task, err := s.repo.GetTask(ctx, inst.ID, inst.CurrentState)
	if err != nil {
		return err
	}
	if task == nil {
		return fmt.Errorf("%w: state %q", domain.ErrTaskRequired, inst.CurrentState)
	}
	if err := s.authorize(ctx, actor, task.ResourceID, task.RequiredPermission); err != nil {
		return err
	}
	return nil
}

// createTask 在进入有待办策略的状态时生成唯一任务。
func (s *Service) createTask(ctx context.Context, def domain.Definition, inst *domain.Instance, stateCode, actor string, now time.Time) error {
	state, ok := def.StateByCode(stateCode)
	if !ok || state.AssigneePermission == "" {
		return nil
	}
	task := domain.Task{
		ID:                 id.New(),
		InstanceID:         inst.ID,
		ResourceID:         def.ResourceID,
		DocumentID:         inst.DocumentID,
		State:              stateCode,
		RequiredPermission: state.AssigneePermission,
		EscalatePermission: state.EscalatePermission,
		SignMode:           state.SignMode,
		Signers:            append([]string(nil), state.Signers...),
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if state.TimeoutMinutes > 0 {
		due := now.Add(time.Duration(state.TimeoutMinutes) * time.Minute)
		task.DueAt = &due
	}
	if err := s.repo.CreateTask(ctx, &task); err != nil {
		return err
	}
	return s.writeAudit(ctx, actor, "workflow.task.assign", def.ResourceID, inst.DocumentID, nil, map[string]any{
		"taskId": task.ID, "state": stateCode, "permission": task.RequiredPermission,
	})
}

// ListMyTasks 返回当前主体有权处理的待办任务。
func (s *Service) ListMyTasks(ctx context.Context, principalID string, limit int) ([]domain.Task, error) {
	tasks, err := s.repo.ListOpenTasks(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Task, 0, len(tasks))
	for _, task := range tasks {
		if s.permission == nil {
			continue
		}
		decision, err := s.permission.Decide(ctx, principalID, task.ResourceID, task.RequiredPermission)
		if err != nil {
			return nil, err
		}
		if decision.Allowed {
			signoffs, err := s.repo.ListSignoffs(ctx, task.ID)
			if err != nil {
				return nil, err
			}
			task.Signoffs = signoffs
			out = append(out, task)
		}
	}
	return out, nil
}

// EscalateOverdue 把已到期且尚未升级的任务切换到升级权限。
// 返回本轮实际升级的任务数，供定时任务记录。
func (s *Service) EscalateOverdue(ctx context.Context, limit int) (int, error) {
	tasks, err := s.repo.ListOpenTasks(ctx, limit)
	if err != nil {
		return 0, err
	}
	now := s.now()
	escalated := 0
	for _, task := range tasks {
		if task.EscalatedAt != nil || task.DueAt == nil || task.EscalatePermission == "" || now.Before(*task.DueAt) {
			continue
		}
		err := s.runInTx(ctx, func(ctx context.Context) error {
			if err := s.repo.EscalateTask(ctx, task.ID, task.EscalatePermission, now); err != nil {
				return err
			}
			return s.writeAudit(ctx, "system", "workflow.task.escalate", task.ResourceID, task.DocumentID,
				map[string]any{"permission": task.RequiredPermission},
				map[string]any{"taskId": task.ID, "permission": task.EscalatePermission, "state": task.State},
			)
		})
		if err != nil {
			return escalated, err
		}
		escalated++
	}
	return escalated, nil
}

// writeAudit 在调用方的事务内记录一次管理动作；审计失败返回
// 错误并回滚业务变更（ADR-031 的 fail-closed 语义）。
func (s *Service) writeAudit(ctx context.Context, principalID, action, resourceID, targetID string, before, after map[string]any) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Write(ctx, audit.Record{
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
}
