package metadata

import (
	"context"
	"encoding/json"
	"fmt"

	domain "metaweave/internal/domain/metadata"
)

// SeedSink installs runtime seed objects (permission roles, grants, workflow
// definitions) in the ambient install transaction. Implementations must be
// idempotent: installing the same manifest twice must not duplicate seeds or
// fail on existing rows.
type SeedSink interface {
	// UpsertRole creates or updates the role and returns its stored ID.
	UpsertRole(ctx context.Context, role domain.ManifestRole, actor string) (string, error)
	// UpsertGrant creates or updates the grant for roleID on resourceID.
	UpsertGrant(ctx context.Context, roleID, resourceID string, grant domain.ManifestGrant, actor string) error
	// UpsertWorkflow creates or replaces the workflow definition.
	UpsertWorkflow(ctx context.Context, resourceID string, def domain.ManifestWorkflow, actor string) error
}

// syncSeeds resolves manifest-local aliases and hands every seed to the sink.
// Reference resolution failures are impossible for validated manifests, but
// are reported explicitly so a broken installer cannot silently skip seeds.
func (s *Service) syncSeeds(ctx context.Context, seeds *domain.ManifestSeeds, resourceIDs map[string]string, actor string) error {
	roles, grants, workflows := seedCounts(seeds)
	if roles+grants+workflows == 0 {
		return nil
	}
	if s.seedSink == nil {
		return fmt.Errorf("%w: manifest declares seeds but no seed installer is configured", ErrInvalidInput)
	}
	roleIDs := make(map[string]string, len(seeds.Roles))
	for _, r := range seeds.Roles {
		id, err := s.seedSink.UpsertRole(ctx, r, actor)
		if err != nil {
			return fmt.Errorf("install seed role %q: %w", r.Key, err)
		}
		roleIDs[r.Key] = id
	}
	for _, g := range seeds.Grants {
		roleID, ok := roleIDs[g.Role]
		if !ok {
			return fmt.Errorf("%w: seed grant references unknown role %q", ErrInvalidInput, g.Role)
		}
		resourceID, ok := resourceIDs[g.Resource]
		if !ok || resourceID == "" {
			return fmt.Errorf("%w: seed grant references unknown resource %q", ErrInvalidInput, g.Resource)
		}
		if err := s.seedSink.UpsertGrant(ctx, roleID, resourceID, g, actor); err != nil {
			return fmt.Errorf("install seed grant for role %q: %w", g.Role, err)
		}
	}
	for _, w := range seeds.Workflows {
		resourceID, ok := resourceIDs[w.Resource]
		if !ok || resourceID == "" {
			return fmt.Errorf("%w: seed workflow references unknown resource %q", ErrInvalidInput, w.Resource)
		}
		if err := s.seedSink.UpsertWorkflow(ctx, resourceID, w, actor); err != nil {
			return fmt.Errorf("install seed workflow %q: %w", w.LogicalID, err)
		}
	}
	return nil
}

// syncSnapshotSeeds re-applies the seeds recorded in a revision snapshot so
// rolling back a package also restores its permission and workflow seeds.
func (s *Service) syncSnapshotSeeds(ctx context.Context, rev *domain.Revision, actor string) error {
	raw, ok := rev.Snapshot["seeds"]
	if !ok || raw == nil {
		return nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("read revision seeds: %w", err)
	}
	var seeds domain.ManifestSeeds
	if err := json.Unmarshal(encoded, &seeds); err != nil {
		return fmt.Errorf("decode revision seeds: %w", err)
	}
	resourceIDs := make(map[string]string)
	for _, res := range mapSlice(rev.Snapshot["resources"]) {
		resourceIDs[asString(res["logicalId"])] = asString(res["id"])
	}
	return s.syncSeeds(ctx, &seeds, resourceIDs, actor)
}

// seedCounts reports how many roles, grants and workflows a seed block holds.
func seedCounts(seeds *domain.ManifestSeeds) (roles, grants, workflows int) {
	if seeds == nil {
		return 0, 0, 0
	}
	return len(seeds.Roles), len(seeds.Grants), len(seeds.Workflows)
}
