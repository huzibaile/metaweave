// Package workflow defines workflow definitions, instances and state transitions.
package workflow

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Common domain errors.
var (
	ErrDefinitionNotFound  = errors.New("workflow definition not found")
	ErrInstanceNotFound    = errors.New("workflow instance not found")
	ErrDefinitionExists    = errors.New("workflow definition already exists")
	ErrInstanceExists      = errors.New("workflow instance already exists")
	ErrInvalidTransition   = errors.New("transition not allowed from current state")
	ErrConcurrentUpdate    = errors.New("workflow instance was updated concurrently")
	ErrDuplicateTransition = errors.New("transition already applied with this idempotency key")
)

// State is one workflow state.
type State struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Final bool   `json:"final"`
}

// Transition is one allowed state change triggered by an action.
type Transition struct {
	Action     string `json:"action"`
	From       string `json:"from"`
	To         string `json:"to"`
	Permission string `json:"permission,omitempty"`
}

// Definition is a registered workflow for one resource.
type Definition struct {
	ID           string       `json:"id"`
	ResourceID   string       `json:"resourceId"`
	LogicalID    string       `json:"logicalId"`
	Name         string       `json:"name"`
	InitialState string       `json:"initialState"`
	States       []State      `json:"states"`
	Transitions  []Transition `json:"transitions"`
	CreatedAt    time.Time    `json:"createdAt"`
	CreatedBy    string       `json:"createdBy"`
}

// Instance is one document flowing through a workflow definition.
type Instance struct {
	ID           string    `json:"id"`
	WorkflowID   string    `json:"workflowId"`
	DocumentID   string    `json:"documentId"`
	CurrentState string    `json:"currentState"`
	Version      int       `json:"version"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
	CreatedBy    string    `json:"createdBy"`
}

// History records one applied transition.
type History struct {
	ID         string    `json:"id"`
	InstanceID string    `json:"instanceId"`
	Action     string    `json:"action"`
	FromState  string    `json:"fromState"`
	ToState    string    `json:"toState"`
	Actor      string    `json:"actor"`
	CreatedAt  time.Time `json:"createdAt"`
}

// Validate checks that a definition is internally consistent.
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
		key := t.Action + "\x00" + t.From
		if _, dup := seen[key]; dup {
			return fmt.Errorf("duplicate transition %q from state %q", t.Action, t.From)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// FindTransition returns the transition for an action in a state.
func (d Definition) FindTransition(action, fromState string) (Transition, bool) {
	for _, t := range d.Transitions {
		if t.Action == action && t.From == fromState {
			return t, true
		}
	}
	return Transition{}, false
}

// IsFinal reports whether a state is declared final.
func (d Definition) IsFinal(state string) bool {
	for _, s := range d.States {
		if s.Code == state {
			return s.Final
		}
	}
	return false
}
