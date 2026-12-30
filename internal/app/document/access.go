package document

import (
	"context"
	"fmt"
	"strings"

	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

// AccessResolver 解析主体对资源动作的授权与数据范围。
type AccessResolver interface {
	Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error)
	PrimaryOrgID(ctx context.Context, principalID string) (string, error)
}

// SetAccessResolver 注册授权与数据范围解析器。注册后所有业务动作统一走
// Decide 默认拒绝判定；仅未装配权限服务的纯单元测试可不注册。
func (s *Service) SetAccessResolver(a AccessResolver) {
	s.access = a
}

// accessCacheKey 是单次请求内复用授权判定的上下文键。
type accessCacheKey struct{}

type accessKey struct {
	principal string
	resource  string
	action    string
}

type accessResult struct {
	decision *domainperm.Decision
	err      error
}

// withAccessCache 为一次请求开启授权判定复用。批量操作会为每个条目
// 重复校验同一主体/资源/动作，复用后只做一次授权与范围解析。
func withAccessCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, accessCacheKey{}, map[accessKey]accessResult{})
}

// accessFor 对主体执行统一 Decide 判定；未获明确允许一律返回 ErrForbidden，
// 不再按主体是否有授权记录走兼容放行。
func (s *Service) accessFor(ctx context.Context, resourceID, action, actor string) (*domainperm.Decision, error) {
	if s.access == nil {
		return nil, nil
	}
	if strings.TrimSpace(actor) == "" {
		return nil, fmt.Errorf("%w: 缺少调用主体", ErrForbidden)
	}
	key := accessKey{principal: actor, resource: resourceID, action: action}
	cache, cached := ctx.Value(accessCacheKey{}).(map[accessKey]accessResult)
	if cached {
		if hit, ok := cache[key]; ok {
			return hit.decision, hit.err
		}
	}
	decision, configuredErr := s.resolveAccess(ctx, resourceID, action, actor)
	if cached {
		cache[key] = accessResult{decision: decision, err: configuredErr}
	}
	return decision, configuredErr
}

func (s *Service) resolveAccess(ctx context.Context, resourceID, action, actor string) (*domainperm.Decision, error) {
	decision, err := s.access.Decide(ctx, actor, resourceID, action)
	if err != nil {
		return nil, err
	}
	if !decision.Allowed {
		return nil, fmt.Errorf("%w: %s on resource %s", ErrForbidden, action, resourceID)
	}
	return &decision, nil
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
	decision, err := s.accessFor(ctx, table.ResourceID, action, actor)
	if err != nil {
		return err
	}
	if decision != nil && !visible(decision, rec, actor) {
		return fmt.Errorf("%w: record is outside the data scope", ErrForbidden)
	}
	return nil
}

// applyScope 将数据范围下推到列表/聚合查询。
func (s *Service) applyScope(ctx context.Context, table *domaindoc.ResourceTable, action, actor string, orgIDs *[]string, selfPrincipal *string) error {
	decision, err := s.accessFor(ctx, table.ResourceID, action, actor)
	if err != nil {
		return err
	}
	if decision == nil {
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
	decision, err := s.accessFor(ctx, table.ResourceID, docAction, actor)
	if err != nil {
		return err
	}
	for _, item := range items {
		rec, err := s.records.GetByID(ctx, table.TableName, item.ID)
		if err != nil || rec == nil {
			// 不存在或已删除的条目交给单项执行产生各自的错误。
			continue
		}
		if !visible(decision, rec, actor) {
			return fmt.Errorf("batch %s rejected: %w: record is outside the data scope", action, ErrForbidden)
		}
	}
	return nil
}

// AuthorizeDocument 按资源 ID 解析物理表并校验指定记录的可见性。
// 供工作流等跨模块入口在读写业务行前调用，避免重复解析资源表。
func (s *Service) AuthorizeDocument(ctx context.Context, resourceID, documentID, action, principalID string) error {
	table, err := s.schema.GetTable(ctx, resourceID, "")
	if err != nil {
		return fmt.Errorf("resolve resource table: %w", err)
	}
	if table == nil {
		return fmt.Errorf("%w: resource %s has no physical table", ErrRecordNotFound, resourceID)
	}
	rec, err := s.records.GetByID(ctx, table.TableName, documentID)
	if err != nil {
		return fmt.Errorf("load document: %w", err)
	}
	if rec == nil {
		return ErrRecordNotFound
	}
	return s.requireVisible(ctx, table, rec, action, principalID)
}
