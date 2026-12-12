package metadata

import (
	"context"
	"encoding/json"
	"fmt"

	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
)

// SeedSink 在当前的安装事务中安装运行时种子对象（权限角色、授权、
// 工作流定义）。实现必须幂等：
// 两次安装同一清单不得重复创建种子，
// 也不得在已存在的行上失败。
type SeedSink interface {
	// UpsertRole 创建或更新角色，并返回其存储 ID。
	UpsertRole(ctx context.Context, role domain.ManifestRole, actor string) (string, error)
	// UpsertGrant 创建或更新 roleID 对 resourceID 的授权。
	UpsertGrant(ctx context.Context, roleID, resourceID string, grant domain.ManifestGrant, actor string) error
	// UpsertWorkflow 创建或替换工作流定义。
	UpsertWorkflow(ctx context.Context, resourceID string, def domain.ManifestWorkflow, actor string) error
}

// syncSeeds 解析清单内别名，并把每个种子交给 sink。
// 对于已校验的清单，引用解析失败不可能发生，但
// 仍会显式报告，以免损坏的安装器静默跳过种子。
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

// syncSnapshotSeeds 重新应用版本快照中记录的种子，
// 从而在回滚包时也恢复其权限与工作流种子。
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

// seedCounts 报告某个种子块中包含多少角色、授权和工作流。
func seedCounts(seeds *domain.ManifestSeeds) (roles, grants, workflows int) {
	if seeds == nil {
		return 0, 0, 0
	}
	return len(seeds.Roles), len(seeds.Grants), len(seeds.Workflows)
}
