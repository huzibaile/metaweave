package metadata

import (
	"fmt"
	"strings"
)

// ManifestSeeds declares runtime configuration that ships with a package and
// is installed in the same transaction as its metadata contract: permission
// roles, grants and workflow definitions (ADR-026). Seeds are deliberately
// additive: re-installing or upgrading re-applies declared seeds, but seeds
// that disappear from a later manifest are left in place so assignments made
// by operators are never silently destroyed.
type ManifestSeeds struct {
	Roles     []ManifestRole     `json:"roles,omitempty"`
	Grants    []ManifestGrant    `json:"grants,omitempty"`
	Workflows []ManifestWorkflow `json:"workflows,omitempty"`
}

// ManifestRole declares a permission role. Key is the manifest-local alias
// used by grants; Name is the globally unique role name stored in the
// permission store.
type ManifestRole struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ManifestGrant declares an allow/deny grant for a seeded role on a resource
// of the same package.
type ManifestGrant struct {
	Role     string         `json:"role"`
	Resource string         `json:"resource"`
	Action   string         `json:"action"`
	Effect   ManifestEffect `json:"effect,omitempty"`
}

// ManifestEffect is the grant effect; an empty effect defaults to allow.
type ManifestEffect string

// Manifest grant effects.
const (
	ManifestEffectAllow ManifestEffect = "allow"
	ManifestEffectDeny  ManifestEffect = "deny"
)

// ManifestWorkflow declares one workflow definition bound to a resource of
// the same package.
type ManifestWorkflow struct {
	LogicalID    string                       `json:"logicalId"`
	Name         string                       `json:"name"`
	Resource     string                       `json:"resource"`
	InitialState string                       `json:"initialState"`
	States       []ManifestWorkflowState      `json:"states"`
	Transitions  []ManifestWorkflowTransition `json:"transitions,omitempty"`
}

// ManifestWorkflowState declares one state of a seeded workflow.
type ManifestWorkflowState struct {
	Code  string `json:"code"`
	Name  string `json:"name,omitempty"`
	Final bool   `json:"final,omitempty"`
}

// ManifestWorkflowTransition declares one action-driven state change.
type ManifestWorkflowTransition struct {
	Action     string `json:"action"`
	From       string `json:"from"`
	To         string `json:"to"`
	Permission string `json:"permission,omitempty"`
}

// validateManifestSeeds checks seeds for internal consistency and that every
// seeded object resolves to a resource of the same package.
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
