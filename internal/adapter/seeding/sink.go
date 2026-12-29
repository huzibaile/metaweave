// Package seeding 安装包声明的运行时种子：权限角色、
// 授权和工作流定义（ADR-026）。
package seeding

import (
	"context"
	"fmt"
	"reflect"
	"time"

	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
	domainwf "github.com/huzibaile/metaweave/internal/domain/workflow"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// Sink 基于权限仓储和工作流仓储实现 metadata.SeedSink。
// 这些仓储会遵循 ctx 携带的环境事务，
// 因此种子会与元数据安装一同提交或回滚。
type Sink struct {
	roles     domainperm.Repository
	workflows domainwf.Repository
	now       func() time.Time
}

// New 创建一个种子接收器。
func New(roles domainperm.Repository, workflows domainwf.Repository) *Sink {
	return &Sink{roles: roles, workflows: workflows, now: time.Now}
}

// UpsertRole 在首次安装时创建角色，并在后续安装时刷新其描述。
// 角色名是全局身份标识：在新版本中重命名种子角色
// 会创建新角色，而旧角色上的分配保持不变。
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

// UpsertGrant 为单个角色、资源和动作创建或替换 allow/deny 授权。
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

// UpsertWorkflow 在首次安装时创建定义，并在升级时替换其
// 状态与流转。已有实例保留当前状态码；
// 被移除的状态码不会迁移（仅扩展式的包升级
// 应保持状态码稳定）。
func (s *Sink) UpsertWorkflow(ctx context.Context, resourceID string, seed domainmeta.ManifestWorkflow, actor string) error {
	def := domainwf.Definition{
		ResourceID:   resourceID,
		LogicalID:    seed.LogicalID,
		Name:         seed.Name,
		InitialState: seed.InitialState,
	}
	for _, st := range seed.States {
		def.States = append(def.States, domainwf.State{
			Code: st.Code, Name: st.Name, Final: st.Final,
			AssigneePermission: st.AssigneePermission, TimeoutMinutes: st.TimeoutMinutes,
			EscalatePermission: st.EscalatePermission,
		})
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
	if definitionContentEqual(*existing, def) {
		return nil
	}
	def.ID = id.New()
	def.Version = existing.Version + 1
	def.CreatedAt = s.now()
	def.CreatedBy = actor
	if err := s.workflows.CreateDefinitionVersion(ctx, &def, existing.ID); err != nil {
		return fmt.Errorf("version seed workflow %q: %w", seed.LogicalID, err)
	}
	return nil
}

// definitionContentEqual 忽略标识与时间字段，只比较可发布内容。
// 包重复安装相同定义时不产生新版本，保证跨环境导入幂等。
func definitionContentEqual(a, b domainwf.Definition) bool {
	if a.Name != b.Name || a.InitialState != b.InitialState {
		return false
	}
	if len(a.States) != len(b.States) || len(a.Transitions) != len(b.Transitions) {
		return false
	}
	for i := range a.States {
		if !reflect.DeepEqual(a.States[i], b.States[i]) {
			return false
		}
	}
	for i := range a.Transitions {
		if !reflect.DeepEqual(a.Transitions[i], b.Transitions[i]) {
			return false
		}
	}
	return true
}
