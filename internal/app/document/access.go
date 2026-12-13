package document

import (
	"context"
	"fmt"

	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

// AccessResolver 解析主体对资源动作的授权与数据范围。
type AccessResolver interface {
	Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error)
	HasGrantsForResource(ctx context.Context, principalID, resourceID string) (bool, error)
	PrimaryOrgID(ctx context.Context, principalID string) (string, error)
}

// SetAccessResolver 注册授权与数据范围解析器。未注册时保持兼容模式：
// 不检查动作权限、不限制数据范围。
func (s *Service) SetAccessResolver(a AccessResolver) {
	s.access = a
}

// access 返回动作判定与是否已配置授权。未配置授权时视为兼容模式，
// 返回 nil decision 并以 all 范围放行；已配置时严格执行默认拒绝。
func (s *Service) accessFor(ctx context.Context, resourceID, action, actor string) (*domainperm.Decision, bool, error) {
	if s.access == nil {
		return nil, false, nil
	}
	configured, err := s.access.HasGrantsForResource(ctx, actor, resourceID)
	if err != nil {
		return nil, false, err
	}
	if !configured {
		return nil, false, nil
	}
	decision, err := s.access.Decide(ctx, actor, resourceID, action)
	if err != nil {
		return nil, false, err
	}
	if !decision.Allowed {
		return nil, true, fmt.Errorf("%w: %s on resource %s", ErrForbidden, action, resourceID)
	}
	return &decision, true, nil
}

// visible 判断记录是否落在数据范围内。
func visible(decision *domainperm.Decision, rec *domaindoc.Record, actor string) bool {
	if decision == nil || decision.DataScope == "" || decision.DataScope == domainperm.DataScopeAll {
		return true
	}
	switch decision.DataScope {
	case domainperm.DataScopeSelf:
		return rec.CreatedBy == actor
	case domainperm.DataScopeOrg, domainperm.DataScopeOrgSubtree:
		for _, orgID := range decision.ScopeOrgIDs {
			if orgID != "" && orgID == rec.OrgUnitID {
				return true
			}
		}
		return false
	}
	return false
}

// requireVisible 在动作已授权后校验记录级数据范围。
func (s *Service) requireVisible(ctx context.Context, table *domaindoc.ResourceTable, rec *domaindoc.Record, action, actor string) error {
	decision, configured, err := s.accessFor(ctx, table.ResourceID, action, actor)
	if err != nil {
		return err
	}
	if configured && !visible(decision, rec, actor) {
		return fmt.Errorf("%w: record is outside the data scope", ErrForbidden)
	}
	return nil
}

// applyScope 将数据范围下推到列表/聚合查询。
func (s *Service) applyScope(ctx context.Context, table *domaindoc.ResourceTable, action, actor string, orgIDs *[]string, selfPrincipal *string) error {
	decision, configured, err := s.accessFor(ctx, table.ResourceID, action, actor)
	if err != nil {
		return err
	}
	if !configured || decision == nil {
		return nil
	}
	switch decision.DataScope {
	case domainperm.DataScopeSelf:
		*selfPrincipal = actor
	case domainperm.DataScopeOrg, domainperm.DataScopeOrgSubtree:
		*orgIDs = decision.ScopeOrgIDs
	}
	return nil
}

// preflightBatch 校验批量动作涉及的记录都在数据范围内。
func (s *Service) preflightBatch(ctx context.Context, table *domaindoc.ResourceTable, action string, items []domaindoc.BatchItem, actor string) error {
	if s.access == nil {
		return nil
	}
	docAction := "document.update"
	if action == "delete" {
		docAction = "document.delete"
	}
	_, configured, err := s.accessFor(ctx, table.ResourceID, docAction, actor)
	if err != nil || !configured {
		return err
	}
	for _, item := range items {
		rec, err := s.records.GetByID(ctx, table.TableName, item.ID)
		if err != nil || rec == nil {
			// 不存在或已删除的条目交给单项执行产生各自的错误。
			continue
		}
		if err := s.requireVisible(ctx, table, rec, docAction, actor); err != nil {
			return fmt.Errorf("batch %s rejected: %w", action, err)
		}
	}
	return nil
}
