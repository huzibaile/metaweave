package metadata

import (
	"fmt"
	"strings"
)

// ManifestSeeds 声明随包发布、并与其元数据契约在同一事务中
// 安装的运行时配置：权限角色、授权和工作流定义（ADR-026）。
// Seed 有意设计为增量的：重新安装或升级会重新应用已声明的 seed，
// 但后续 manifest 中消失的 seed 会保留在原处，
// 从而运维人员所做的分配
// 绝不会被静默销毁。
type ManifestSeeds struct {
	Roles     []ManifestRole     `json:"roles,omitempty"`
	Grants    []ManifestGrant    `json:"grants,omitempty"`
	Workflows []ManifestWorkflow `json:"workflows,omitempty"`
}

// ManifestRole 声明权限角色。Key 是授权所使用的
// manifest 本地别名；Name 是存储在权限库中的
// 全局唯一角色名。
type ManifestRole struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ManifestGrant 为同一包的资源声明针对某个 seed 角色的
// 允许/拒绝授权。
type ManifestGrant struct {
	Role     string         `json:"role"`
	Resource string         `json:"resource"`
	Action   string         `json:"action"`
	Effect   ManifestEffect `json:"effect,omitempty"`
}

// ManifestEffect 是授权效果；空效果默认为 allow。
type ManifestEffect string

// Manifest 授权效果。
const (
	ManifestEffectAllow ManifestEffect = "allow"
	ManifestEffectDeny  ManifestEffect = "deny"
)

// ManifestWorkflow 声明绑定到同一包某个资源的
// 一个工作流定义。
type ManifestWorkflow struct {
	LogicalID    string                       `json:"logicalId"`
	Name         string                       `json:"name"`
	Resource     string                       `json:"resource"`
	InitialState string                       `json:"initialState"`
	States       []ManifestWorkflowState      `json:"states"`
	Transitions  []ManifestWorkflowTransition `json:"transitions,omitempty"`
}

// ManifestWorkflowState 声明 seed 工作流的一个状态。
type ManifestWorkflowState struct {
	Code               string `json:"code"`
	Name               string `json:"name,omitempty"`
	Final              bool   `json:"final,omitempty"`
	AssigneePermission string `json:"assigneePermission,omitempty"`
	TimeoutMinutes     int    `json:"timeoutMinutes,omitempty"`
	EscalatePermission string `json:"escalatePermission,omitempty"`
}

// ManifestWorkflowTransition 声明一次由操作驱动的状态变更。
type ManifestWorkflowTransition struct {
	Action     string `json:"action"`
	From       string `json:"from"`
	To         string `json:"to"`
	Permission string `json:"permission,omitempty"`
}

// validateManifestSeeds 检查 seed 的内部一致性，以及每个
// seed 对象是否都解析到同一包的资源。
func validateManifestSeeds(seeds *ManifestSeeds, resourceIDs map[string]struct{}) error {
	if seeds == nil {
		return nil
	}
	roleKeys := make(map[string]struct{}, len(seeds.Roles))
	for i, r := range seeds.Roles {
		path := fmt.Sprintf("seeds.roles[%d]", i)
		if err := ValidateIdentifier(path+".key", r.Key); err != nil {
			return err
		}
		if _, dup := roleKeys[r.Key]; dup {
			return fmt.Errorf("%s: duplicate role key %q", path, r.Key)
		}
		roleKeys[r.Key] = struct{}{}
		if trimmed := strings.TrimSpace(r.Name); trimmed == "" {
			return fmt.Errorf("%s.name is required", path)
		}
	}

	grantSeen := make(map[string]struct{})
	for i, g := range seeds.Grants {
		path := fmt.Sprintf("seeds.grants[%d]", i)
		if _, ok := roleKeys[g.Role]; !ok {
			return fmt.Errorf("%s.role %q is not a role declared by this package", path, g.Role)
		}
		if _, ok := resourceIDs[g.Resource]; !ok {
			return fmt.Errorf("%s.resource %q is not a resource of this package", path, g.Resource)
		}
		if strings.TrimSpace(g.Action) == "" {
			return fmt.Errorf("%s.action is required", path)
		}
		switch g.Effect {
		case "", ManifestEffectAllow, ManifestEffectDeny:
		default:
			return fmt.Errorf("%s: unsupported effect %q", path, g.Effect)
		}
		key := g.Role + "\x00" + g.Resource + "\x00" + g.Action
		if _, dup := grantSeen[key]; dup {
			return fmt.Errorf("%s: duplicate grant for role %q action %q", path, g.Role, g.Action)
		}
		grantSeen[key] = struct{}{}
	}

	workflowSeen := make(map[string]struct{})
	for i, w := range seeds.Workflows {
		path := fmt.Sprintf("seeds.workflows[%d]", i)
		if err := ValidateIdentifier(path+".logicalId", w.LogicalID); err != nil {
			return err
		}
		if strings.TrimSpace(w.Name) == "" {
			return fmt.Errorf("%s.name is required", path)
		}
		if _, ok := resourceIDs[w.Resource]; !ok {
			return fmt.Errorf("%s.resource %q is not a resource of this package", path, w.Resource)
		}
		key := w.Resource + "\x00" + w.LogicalID
		if _, dup := workflowSeen[key]; dup {
			return fmt.Errorf("%s: duplicate workflow %q for resource %q", path, w.LogicalID, w.Resource)
		}
		workflowSeen[key] = struct{}{}

		states := make(map[string]ManifestWorkflowState, len(w.States))
		for j, s := range w.States {
			sp := fmt.Sprintf("%s.states[%d]", path, j)
			if strings.TrimSpace(s.Code) == "" {
				return fmt.Errorf("%s.code is required", sp)
			}
			if _, dup := states[s.Code]; dup {
				return fmt.Errorf("%s: duplicate state code %q", sp, s.Code)
			}
			states[s.Code] = s
		}
		if _, ok := states[w.InitialState]; !ok {
			return fmt.Errorf("%s.initialState %q is not a declared state", path, w.InitialState)
		}
		transitionSeen := make(map[string]struct{}, len(w.Transitions))
		for j, t := range w.Transitions {
			tp := fmt.Sprintf("%s.transitions[%d]", path, j)
			if strings.TrimSpace(t.Action) == "" {
				return fmt.Errorf("%s.action is required", tp)
			}
			from, ok := states[t.From]
			if !ok {
				return fmt.Errorf("%s.from %q is not a declared state", tp, t.From)
			}
			if _, ok := states[t.To]; !ok {
				return fmt.Errorf("%s.to %q is not a declared state", tp, t.To)
			}
			if from.Final {
				return fmt.Errorf("%s: final state %q cannot start a transition", tp, t.From)
			}
			key := t.Action + "\x00" + t.From
			if _, dup := transitionSeen[key]; dup {
				return fmt.Errorf("%s: duplicate transition %q from %q", tp, t.Action, t.From)
			}
			transitionSeen[key] = struct{}{}
		}
	}
	return nil
}
