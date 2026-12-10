// Package seeding installs package-declared runtime seeds: permission roles,
// grants and workflow definitions (ADR-026).
package seeding

import (
	"context"
	"fmt"
	"time"

	domainmeta "metaweave/internal/domain/metadata"
	domainperm "metaweave/internal/domain/permission"
	domainwf "metaweave/internal/domain/workflow"
	"metaweave/internal/platform/id"
)

// Sink implements metadata.SeedSink on top of the permission and workflow
// repositories. The repositories honour the ambient transaction carried by
// ctx, so seeds commit or roll back together with the metadata install.
type Sink struct {
	roles     domainperm.Repository
	workflows domainwf.Repository
	now       func() time.Time
}

// New creates a seed sink.
func New(roles domainperm.Repository, workflows domainwf.Repository) *Sink {
	return &Sink{roles: roles, workflows: workflows, now: time.Now}
}

// UpsertRole creates the role on first install and refreshes its description
// on later installs. Role name is the global identity: renaming a seed role in
// a new version creates a new role and leaves assignments on the old one.
func (s *Sink) UpsertRole(ctx context.Context, seed domainmeta.ManifestRole, actor string) (string, error) {
	existing, err := s.roles.GetRoleByName(ctx, seed.Name)
	if err != nil {
		return "", err
	}
	now := s.now()
	if existing == nil {
		role := &domainperm.Role{
			ID:          id.New(),
			Name:        seed.Name,
			Description: seed.Description,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := s.roles.CreateRole(ctx, role); err != nil {
			return "", fmt.Errorf("create seed role %q: %w", seed.Name, err)
		}
		return role.ID, nil
	}
	if existing.Description != seed.Description {
		existing.Description = seed.Description
		existing.UpdatedAt = now
		if err := s.roles.UpdateRole(ctx, existing); err != nil {
			return "", fmt.Errorf("update seed role %q: %w", seed.Name, err)
		}
	}
	return existing.ID, nil
}

// UpsertGrant creates or replaces the allow/deny grant for one role, resource
// and action.
func (s *Sink) UpsertGrant(ctx context.Context, roleID, resourceID string, seed domainmeta.ManifestGrant, actor string) error {
	effect := domainperm.EffectAllow
	if seed.Effect == domainmeta.ManifestEffectDeny {
		effect = domainperm.EffectDeny
	}
	grant := &domainperm.Grant{
		ID:         id.New(),
		RoleID:     roleID,
		ResourceID: resourceID,
		Action:     seed.Action,
		Effect:     effect,
		CreatedAt:  s.now(),
		CreatedBy:  actor,
	}
	if err := s.roles.CreateGrant(ctx, grant); err != nil {
		return fmt.Errorf("upsert seed grant %q: %w", seed.Action, err)
	}
	return nil
}

// UpsertWorkflow creates the definition on first install and replaces its
// states and transitions on upgrade. Existing instances keep their current
// state code; removed codes are not migrated (expand-only package upgrades
// should keep state codes stable).
func (s *Sink) UpsertWorkflow(ctx context.Context, resourceID string, seed domainmeta.ManifestWorkflow, actor string) error {
	def := domainwf.Definition{
		ResourceID:   resourceID,
		LogicalID:    seed.LogicalID,
		Name:         seed.Name,
		InitialState: seed.InitialState,
	}
	for _, st := range seed.States {
		def.States = append(def.States, domainwf.State{Code: st.Code, Name: st.Name, Final: st.Final})
	}
	for _, tr := range seed.Transitions {
		def.Transitions = append(def.Transitions, domainwf.Transition{
			Action: tr.Action, From: tr.From, To: tr.To, Permission: tr.Permission,
		})
	}
	if err := def.Validate(); err != nil {
		return fmt.Errorf("invalid seed workflow %q: %w", seed.LogicalID, err)
	}

	existing, err := s.workflows.GetDefinitionByResourceLogical(ctx, resourceID, seed.LogicalID)
	if err != nil {
		return err
	}
	if existing == nil {
		def.ID = id.New()
		def.CreatedAt = s.now()
		def.CreatedBy = actor
		if err := s.workflows.CreateDefinition(ctx, &def); err != nil {
			return fmt.Errorf("create seed workflow %q: %w", seed.LogicalID, err)
		}
		return nil
	}
	def.ID = existing.ID
	def.CreatedAt = existing.CreatedAt
	def.CreatedBy = existing.CreatedBy
	if err := s.workflows.UpdateDefinition(ctx, &def); err != nil {
		return fmt.Errorf("update seed workflow %q: %w", seed.LogicalID, err)
	}
	return nil
}
