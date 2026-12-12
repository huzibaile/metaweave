package document

import (
	"context"
	"fmt"
	"strings"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	domaindoc "github.com/huzibaile/metaweave/internal/domain/document"
	"github.com/huzibaile/metaweave/internal/domain/formula"
	domainperm "github.com/huzibaile/metaweave/internal/domain/permission"
)

// FieldAuthorizer 判定主体对资源动作的授权；由权限服务实现。
type FieldAuthorizer interface {
	Decide(ctx context.Context, principalID, resourceID, action string) (domainperm.Decision, error)
}

// SetFieldAuthorizer 注册字段级权限判定器；未注册时字段级限制不生效。
func (s *Service) SetFieldAuthorizer(a FieldAuthorizer) {
	s.fields = a
}

type fieldAccess struct {
	ctx        context.Context
	svc        *Service
	actor      string
	resourceID string
	cache      map[string]bool
}

func (s *Service) newFieldAccess(ctx context.Context, resourceID string) *fieldAccess {
	return &fieldAccess{ctx: ctx, svc: s, actor: domaindoc.PrincipalFromContext(ctx), resourceID: resourceID, cache: map[string]bool{}}
}

// can 判定字段级动作；未配置动作或未启用判定器时放行。
// 判定失败按默认拒绝处理。
func (a *fieldAccess) can(permission string) bool {
	if permission == "" || a.svc.fields == nil {
		return true
	}
	if allowed, ok := a.cache[permission]; ok {
		return allowed
	}
	decision, err := a.svc.fields.Decide(a.ctx, a.actor, a.resourceID, permission)
	allowed := err == nil && decision.Allowed
	a.cache[permission] = allowed
	return allowed
}

// checkFieldWrites 递归校验请求负载中的字段级写权限。
func (s *Service) checkFieldWrites(ctx context.Context, table *domaindoc.ResourceTable, data map[string]any) error {
	return s.checkFieldWritesDepth(ctx, table, data, 0)
}

func (s *Service) checkFieldWritesDepth(ctx context.Context, table *domaindoc.ResourceTable, data map[string]any, depth int) error {
	if depth > 3 {
		return nil
	}
	access := s.newFieldAccess(ctx, table.ResourceID)
	byLogical := make(map[string]domaindoc.ColumnMapping, len(table.Columns))
	for _, col := range table.Columns {
		byLogical[col.FieldLogicalID] = col
	}
	for key, value := range data {
		if col, ok := byLogical[key]; ok {
			if col.Formula != "" {
				continue
			}
			if !access.can(col.WritePermission) {
				s.auditFieldDenied(ctx, "field.write.denied", table.ResourceID, key)
				return fmt.Errorf("%w: %s", ErrFieldForbidden, key)
			}
			continue
		}
		rel, ok := relationsByName(table)[key]
		if !ok {
			continue
		}
		rows, ok := relationRows(value)
		if !ok {
			continue
		}
		child, err := s.childTable(ctx, rel)
		if err != nil {
			return err
		}
		if child == nil {
			continue
		}
		for _, row := range rows {
			if err := s.checkFieldWritesDepth(ctx, child, row, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// sanitizeRecord 对返回记录执行字段级读权限脱敏：
// 无权读取的字段置为 null；依赖被隐藏字段的公式同样置为 null。
func (s *Service) sanitizeRecord(ctx context.Context, table *domaindoc.ResourceTable, rec *domaindoc.Record) {
	if rec == nil || s.fields == nil {
		return
	}
	s.sanitizeData(ctx, table, rec.Data, 0)
}

func (s *Service) sanitizeData(ctx context.Context, table *domaindoc.ResourceTable, data map[string]any, depth int) {
	if data == nil || depth > 3 {
		return
	}
	access := s.newFieldAccess(ctx, table.ResourceID)
	hidden := map[string]bool{}
	for _, col := range table.Columns {
		if col.Formula != "" {
			continue
		}
		if !access.can(col.ReadPermission) {
			hidden[col.FieldLogicalID] = true
			if _, exists := data[col.FieldLogicalID]; exists {
				data[col.FieldLogicalID] = nil
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, col := range table.Columns {
			if col.Formula == "" || hidden[col.FieldLogicalID] {
				continue
			}
			node, err := formula.NewParser(col.Formula).Parse()
			if err != nil {
				continue
			}
			for _, ref := range formula.CollectFieldRefs(node) {
				if hidden[ref] {
					hidden[col.FieldLogicalID] = true
					if _, exists := data[col.FieldLogicalID]; exists {
						data[col.FieldLogicalID] = nil
					}
					changed = true
					break
				}
			}
		}
	}
	for _, rel := range table.Relations {
		rows, ok := relationRows(data[rel.Name])
		if !ok {
			continue
		}
		child, err := s.childTable(ctx, rel)
		if err != nil || child == nil {
			continue
		}
		for _, row := range rows {
			s.sanitizeData(ctx, child, row, depth+1)
		}
	}
}

// sanitizedCopy 返回脱敏后的数据副本，用于审计等旁路输出。
func (s *Service) sanitizedCopy(ctx context.Context, table *domaindoc.ResourceTable, data map[string]any) map[string]any {
	if data == nil || s.fields == nil {
		return data
	}
	copied := make(map[string]any, len(data))
	for key, value := range data {
		copied[key] = cloneFieldValue(value)
	}
	s.sanitizeData(ctx, table, copied, 0)
	return copied
}

func cloneFieldValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = cloneFieldValue(item)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(typed))
		for i, row := range typed {
			out[i] = cloneFieldValue(row).(map[string]any)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = cloneFieldValue(item)
		}
		return out
	default:
		return value
	}
}

func (s *Service) sanitizeList(ctx context.Context, table *domaindoc.ResourceTable, result *domaindoc.ListResult) {
	for i := range result.Items {
		s.sanitizeData(ctx, table, result.Items[i].Data, 0)
	}
}

func (s *Service) auditFieldDenied(ctx context.Context, action, resourceID, field string) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Write(ctx, audit.Record{
		Timestamp:    s.now().UTC(),
		PrincipalID:  domaindoc.PrincipalFromContext(ctx),
		Action:       action,
		ResourceKind: audit.ResourceKindDocument,
		ResourceID:   resourceID,
		Effect:       audit.EffectDeny,
		After:        map[string]any{"field": field},
		Message:      field,
	})
}

func relationsByName(table *domaindoc.ResourceTable) map[string]domaindoc.TableRelation {
	out := make(map[string]domaindoc.TableRelation, len(table.Relations))
	for _, rel := range table.Relations {
		out[rel.Name] = rel
	}
	return out
}

func relationRows(value any) ([]map[string]any, bool) {
	switch rows := value.(type) {
	case []map[string]any:
		return rows, true
	case []any:
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			if m, ok := row.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out, true
	default:
		return nil, false
	}
}

func queryFilterKeys(filters map[string]string) []string {
	keys := make([]string, 0, len(filters))
	for key := range filters {
		keys = append(keys, key)
	}
	return keys
}

// checkFieldReads 拒绝在查询参数中使用无权读取的字段。
func (s *Service) checkFieldReads(ctx context.Context, table *domaindoc.ResourceTable, fields ...string) error {
	if s.fields == nil {
		return nil
	}
	access := s.newFieldAccess(ctx, table.ResourceID)
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		for _, col := range table.Columns {
			if col.FieldLogicalID != field {
				continue
			}
			if !access.can(col.ReadPermission) {
				s.auditFieldDenied(ctx, "field.read.denied", table.ResourceID, field)
				return fmt.Errorf("%w: %s", ErrFieldForbidden, field)
			}
			break
		}
	}
	return nil
}
