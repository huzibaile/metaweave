// Package workflow 定义工作流定义、实例和状态转换。
package workflow

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// 常见领域错误。
var (
	ErrDefinitionNotFound  = errors.New("workflow definition not found")
	ErrInstanceNotFound    = errors.New("workflow instance not found")
	ErrDefinitionExists    = errors.New("workflow definition already exists")
	ErrInstanceExists      = errors.New("workflow instance already exists")
	ErrInvalidTransition   = errors.New("transition not allowed from current state")
	ErrConcurrentUpdate    = errors.New("workflow instance was updated concurrently")
	ErrInstanceDisposed    = errors.New("workflow instance is disposed")
	ErrDuplicateTransition = errors.New("transition already applied with this idempotency key")
	ErrTaskRequired        = errors.New("workflow state requires an open task")
	ErrTaskNotFound        = errors.New("workflow task not found")
	ErrNotSigner           = errors.New("actor is not a designated countersigner")
	ErrAlreadySigned       = errors.New("signer has already signed this task")
)

// State 是一个工作流状态。
type State struct {
	Code               string `json:"code"`
	Name               string `json:"name"`
	Final              bool   `json:"final"`
	AssigneePermission string `json:"assigneePermission,omitempty"`
	TimeoutMinutes     int    `json:"timeoutMinutes,omitempty"`
	EscalatePermission string `json:"escalatePermission,omitempty"`
	// SignMode 为空或 single 表示单人处理；all 表示指定会签人全部通过才流转。
	SignMode string   `json:"signMode,omitempty"`
	Signers  []string `json:"signers,omitempty"`
}

// Signoff 是并行会签任务上一位会签人的意见。
type Signoff struct {
	TaskID    string    `json:"taskId"`
	SignerID  string    `json:"signerId"`
	Decision  string    `json:"decision"`
	CreatedAt time.Time `json:"createdAt"`
}

// Task 是某个实例进入待办状态后生成的一条审批任务。
// 任务归属以权限动作表达，不再单独引入角色体系。
type Task struct {
	ID                 string     `json:"id"`
	InstanceID         string     `json:"instanceId"`
	ResourceID         string     `json:"resourceId"`
	DocumentID         string     `json:"documentId"`
	State              string     `json:"state"`
	RequiredPermission string     `json:"requiredPermission"`
	EscalatePermission string     `json:"escalatePermission,omitempty"`
	DueAt              *time.Time `json:"dueAt,omitempty"`
	EscalatedAt        *time.Time `json:"escalatedAt,omitempty"`
	SignMode           string     `json:"signMode,omitempty"`
	Signers            []string   `json:"signers,omitempty"`
	Signoffs           []Signoff  `json:"signoffs,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

// Transition 是由操作触发的一次允许的状态变更。
type Transition struct {
	Action     string `json:"action"`
	From       string `json:"from"`
	To         string `json:"to"`
	Permission string `json:"permission,omitempty"`
	// Veto 为 true 时，会签状态下的该动作可被任一有权限会签人直接触发（如驳回）。
	Veto bool `json:"veto,omitempty"`
}

// Definition 是为一个资源注册的工作流。
type Definition struct {
	ID           string       `json:"id"`
	ResourceID   string       `json:"resourceId"`
	LogicalID    string       `json:"logicalId"`
	Name         string       `json:"name"`
	InitialState string       `json:"initialState"`
	Version      int          `json:"version"`
	States       []State      `json:"states"`
	Transitions  []Transition `json:"transitions"`
	CreatedAt    time.Time    `json:"createdAt"`
	CreatedBy    string       `json:"createdBy"`
}

// Instance 是流经某个工作流定义的一个文档。
type Instance struct {
	ID              string     `json:"id"`
	WorkflowID      string     `json:"workflowId"`
	WorkflowVersion int        `json:"workflowVersion"`
	DocumentID      string     `json:"documentId"`
	CurrentState    string     `json:"currentState"`
	Version         int        `json:"version"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	CreatedBy       string     `json:"createdBy"`
	DisposedAt      *time.Time `json:"disposedAt,omitempty"`
	DisposeReason   string     `json:"disposeReason,omitempty"`
}

// History 记录一次已应用的转换。
type History struct {
	ID         string    `json:"id"`
	InstanceID string    `json:"instanceId"`
	Action     string    `json:"action"`
	FromState  string    `json:"fromState"`
	ToState    string    `json:"toState"`
	Actor      string    `json:"actor"`
	CreatedAt  time.Time `json:"createdAt"`
}

// Validate 检查定义内部是否一致。
func (d Definition) Validate() error {
	if strings.TrimSpace(d.LogicalID) == "" {
		return errors.New("logicalId is required")
	}
	if strings.TrimSpace(d.Name) == "" {
		return errors.New("name is required")
	}
	if strings.TrimSpace(d.ResourceID) == "" {
		return errors.New("resourceId is required")
	}
	if len(d.States) == 0 {
		return errors.New("at least one state is required")
	}

	states := make(map[string]State, len(d.States))
	for _, s := range d.States {
		if strings.TrimSpace(s.Code) == "" {
			return errors.New("state code is required")
		}
		if _, exists := states[s.Code]; exists {
			return fmt.Errorf("duplicate state %q", s.Code)
		}
		states[s.Code] = s
	}
	if _, ok := states[d.InitialState]; !ok {
		return fmt.Errorf("initial state %q is not defined", d.InitialState)
	}
	for code, s := range states {
		if s.TimeoutMinutes < 0 || s.TimeoutMinutes > 525600 {
			return fmt.Errorf("state %q timeoutMinutes must be between 0 and 525600", code)
		}
		if s.EscalatePermission != "" && (s.AssigneePermission == "" || s.TimeoutMinutes == 0) {
			return fmt.Errorf("state %q escalatePermission requires assigneePermission and timeoutMinutes", code)
		}
		mode := s.SignMode
		if mode == "" {
			mode = "single"
		}
		if mode != "single" && mode != "all" {
			return fmt.Errorf("state %q signMode must be single or all", code)
		}
		if mode == "all" {
			if s.Final {
				return fmt.Errorf("final state %q cannot require countersign", code)
			}
			if s.AssigneePermission == "" {
				return fmt.Errorf("state %q countersign requires assigneePermission", code)
			}
			if len(s.Signers) == 0 {
				return fmt.Errorf("state %q countersign requires at least one signer", code)
			}
			seenSigner := map[string]struct{}{}
			for _, signer := range s.Signers {
				if strings.TrimSpace(signer) == "" {
					return fmt.Errorf("state %q signer id must not be empty", code)
				}
				if _, dup := seenSigner[signer]; dup {
					return fmt.Errorf("state %q has duplicate signer %q", code, signer)
				}
				seenSigner[signer] = struct{}{}
			}
		} else if len(s.Signers) > 0 {
			return fmt.Errorf("state %q signers require signMode=all", code)
		}
	}

	seen := make(map[string]struct{}, len(d.Transitions))
	for _, t := range d.Transitions {
		if strings.TrimSpace(t.Action) == "" {
			return errors.New("transition action is required")
		}
		from, ok := states[t.From]
		if !ok {
			return fmt.Errorf("transition %q starts from undefined state %q", t.Action, t.From)
		}
		if _, ok := states[t.To]; !ok {
			return fmt.Errorf("transition %q targets undefined state %q", t.Action, t.To)
		}
		if from.Final {
			return fmt.Errorf("final state %q cannot start transition %q", t.From, t.Action)
		}
		if t.Veto {
			mode := from.SignMode
			if mode == "" {
				mode = "single"
			}
			if mode != "all" {
				return fmt.Errorf("transition %q veto requires countersign source state", t.Action)
			}
		}
		key := t.Action + "\x00" + t.From
		if _, dup := seen[key]; dup {
			return fmt.Errorf("duplicate transition %q from state %q", t.Action, t.From)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// FindTransition 返回某状态下由某操作触发的转换。
func (d Definition) FindTransition(action, fromState string) (Transition, bool) {
	for _, t := range d.Transitions {
		if t.Action == action && t.From == fromState {
			return t, true
		}
	}
	return Transition{}, false
}

// StateByCode 返回状态定义。
func (d Definition) StateByCode(code string) (State, bool) {
	for _, s := range d.States {
		if s.Code == code {
			return s, true
		}
	}
	return State{}, false
}

// IsFinal 报告某状态是否声明为最终状态。
func (d Definition) IsFinal(state string) bool {
	for _, s := range d.States {
		if s.Code == state {
			return s.Final
		}
	}
	return false
}
