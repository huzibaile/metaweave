package document

import (
	"context"
	"errors"
	"fmt"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/document"
	"github.com/huzibaile/metaweave/internal/domain/formula"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// 关系与引用相关错误。
var (
	ErrReferenceMissing = errors.New("referenced document does not exist")
	ErrReferenced       = errors.New("document is referenced by another document")
	ErrHasChildren      = errors.New("document has live child documents")
	ErrInvalidChildren  = errors.New("invalid child collection")
	ErrInvalidReference = errors.New("invalid reference value")
)

// prepareOptions 携带 prepareData 的每次调用上下文。
type prepareOptions struct {
	// collections 为聚合公式提供 master_detail 行。
	collections map[string][]map[string]any
	// skipRefs 指定目标存在性在其他地方校验的引用字段
	// （子行的 owner 字段指向同一事务中正在创建的
	// 主表）。
	skipRefs map[string]struct{}
}

// documentContext 是单个文档的公式上下文：标量字段
// 值加上供聚合函数使用的 master_detail 集合。
type documentContext struct {
	values      formula.MapContext
	collections map[string][]map[string]any
}

// Get 返回标量字段值。
func (c documentContext) Get(name string) (any, bool) {
	return c.values.Get(name)
}

// GetCollection 返回某个 master_detail 集合的行。
func (c documentContext) GetCollection(name string) ([]map[string]any, bool) {
	rows, ok := c.collections[name]
	return rows, ok
}

// relationsByKey 按集合名索引某张表的 master_detail 关系。
func relationsByKey(table *domain.ResourceTable) map[string]domain.TableRelation {
	index := make(map[string]domain.TableRelation, len(table.Relations))
	for _, rel := range table.Relations {
		index[rel.Name] = rel
	}
	return index
}

// splitRelations 将 master_detail 数组与标量字段值分开。
// 关系键是保留的：标量字段不得与其同名。
func splitRelations(table *domain.ResourceTable, data map[string]any) (map[string]any, map[string][]map[string]any, error) {
	relations := relationsByKey(table)
	scalars := make(map[string]any, len(data))
	children := make(map[string][]map[string]any)
	for key, value := range data {
		rel, ok := relations[key]
		if !ok {
			scalars[key] = value
			continue
		}
		rows, err := childRows(rel.Name, value)
		if err != nil {
			return nil, nil, err
		}
		children[rel.Name] = rows
	}
	return scalars, children, nil
}

func childRows(relation string, value any) ([]map[string]any, error) {
	if value == nil {
		return nil, nil
	}
	switch rows := value.(type) {
	case []map[string]any:
		return rows, nil
	case []any:
		out := make([]map[string]any, 0, len(rows))
		for i, item := range rows {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%w: %q[%d] is not an object", ErrInvalidChildren, relation, i)
			}
			out = append(out, m)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%w: %q must be an array", ErrInvalidChildren, relation)
	}
}

// childTable 从 schema 中解析明细资源的物理表。
func (s *Service) childTable(ctx context.Context, rel domain.TableRelation) (*domain.ResourceTable, error) {
	table, err := s.schema.GetTable(ctx, rel.TargetResourceID, "")
	if err != nil {
		return nil, fmt.Errorf("resolve child table: %w", err)
	}
	if table == nil {
		return nil, fmt.Errorf("%w: child table of relation %q is not published", ErrInvalidChildren, rel.Name)
	}
	return table, nil
}

// prepareChildren 校验并准备待插入的子行。owner 字段
// 强制设为主表 ID，且不允许被请求负载覆盖。
func (s *Service) prepareChildren(ctx context.Context, table *domain.ResourceTable, rel domain.TableRelation, masterID, actor string, now time.Time, rows []map[string]any) ([]*domain.Record, error) {
	childTable, err := s.childTable(ctx, rel)
	if err != nil {
		return nil, err
	}
	opts := &prepareOptions{skipRefs: map[string]struct{}{rel.OwnerField: {}}}
	records := make([]*domain.Record, 0, len(rows))
	for i, row := range rows {
		values := make(map[string]any, len(row))
		for k, v := range row {
			switch k {
			case "id", "version", "docstatus", "children":
				continue
			}
			values[k] = v
		}
		if owner, ok := values[rel.OwnerField]; ok && owner != nil && owner != masterID {
			return nil, fmt.Errorf("%w: row %d owner %q must equal master %q", ErrInvalidReference, i, rel.OwnerField, masterID)
		}
		values[rel.OwnerField] = masterID
		data, err := s.prepareData(ctx, childTable, values, nil, opts)
		if err != nil {
			return nil, fmt.Errorf("%s row %d: %w", rel.Name, i, err)
		}
		records = append(records, &domain.Record{
			ID:         id.New(),
			ResourceID: childTable.ResourceID,
			Data:       data,
			Version:    1,
			CreatedAt:  now,
			UpdatedAt:  now,
			CreatedBy:  actor,
			UpdatedBy:  actor,
		})
	}
	return records, nil
}

// childCollections 为主表公式构建聚合输入。每个
// 已声明的关系都会存在，因此当某个集合为空或
// 被省略时聚合公式仍能正常工作。
func childCollections(table *domain.ResourceTable, children map[string][]*domain.Record) map[string][]map[string]any {
	if len(table.Relations) == 0 {
		return nil
	}
	collections := make(map[string][]map[string]any, len(table.Relations))
	for _, rel := range table.Relations {
		rows := make([]map[string]any, 0, len(children[rel.Name]))
		for _, rec := range children[rel.Name] {
			rows = append(rows, rec.Data)
		}
		collections[rel.Name] = rows
	}
	return collections
}

// validateReferences 用目标资源的当前表校验每个引用字段值。
// 指向不存在或已删除目标的值会返回
// ErrReferenceMissing；该写入会被拒绝。
func (s *Service) validateReferences(ctx context.Context, table *domain.ResourceTable, data map[string]any, skipRefs map[string]struct{}) error {
	for _, col := range table.Columns {
		if col.ReferenceResourceID == "" {
			continue
		}
		if _, skip := skipRefs[col.FieldLogicalID]; skip {
			continue
		}
		raw, ok := data[col.FieldLogicalID]
		if !ok || raw == nil {
			continue
		}
		value, ok := raw.(string)
		if !ok || value == "" {
			return fmt.Errorf("%w: field %q must be a document id", ErrReferenceMissing, col.FieldLogicalID)
		}
		target, err := s.schema.GetTable(ctx, col.ReferenceResourceID, "")
		if err != nil {
			return fmt.Errorf("resolve reference target: %w", err)
		}
		if target == nil {
			return fmt.Errorf("%w: resource of field %q is not published", ErrReferenceMissing, col.FieldLogicalID)
		}
		targetRec, err := s.records.GetByID(ctx, target.TableName, value)
		if err != nil || targetRec == nil {
			return fmt.Errorf("%w: field %q target %q not found", ErrReferenceMissing, col.FieldLogicalID, value)
		}
		if targetRec.IsArchived() {
			return fmt.Errorf("%w: field %q target %q is archived", ErrReferenceMissing, col.FieldLogicalID, value)
		}
	}
	return nil
}

// attachChildren 加载存活的子行，并在记录数据中以各关系名
// 暴露为数组（仅限内存）。
func (s *Service) attachChildren(ctx context.Context, table *domain.ResourceTable, rec *domain.Record) error {
	if len(table.Relations) == 0 {
		return nil
	}
	if rec.Data == nil {
		rec.Data = make(map[string]any)
	}
	for _, rel := range table.Relations {
		rows, err := s.records.ListByOwner(ctx, rel.ChildTableName, rel.OwnerField, rec.ID)
		if err != nil {
			return fmt.Errorf("load children of %q: %w", rel.Name, err)
		}
		views := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			view := make(map[string]any, len(row.Data)+3)
			for k, v := range row.Data {
				view[k] = v
			}
			view["id"] = row.ID
			view["version"] = row.Version
			view["docstatus"] = row.DocStatus
			views = append(views, view)
		}
		rec.Data[rel.Name] = views
	}
	return nil
}

// childSync 描述替换某个关系子行所需的变更：
// 带 id 的行原地更新，不带 id 的行新建，
// 请求负载中缺失的存活行被软删除。
type childSync struct {
	table   *domain.ResourceTable
	created []*domain.Record
	updated []*domain.Record
	deleted []string
}

// prepareChildSync 为某个关系准备替换语义，
// 并返回写入后的行用于聚合求值。
func (s *Service) prepareChildSync(ctx context.Context, table *domain.ResourceTable, rel domain.TableRelation, masterID, actor string, now time.Time, rows []map[string]any, existing []domain.Record) (*childSync, []map[string]any, error) {
	childTable, err := s.childTable(ctx, rel)
	if err != nil {
		return nil, nil, err
	}
	opts := &prepareOptions{skipRefs: map[string]struct{}{rel.OwnerField: {}}}
	byID := make(map[string]domain.Record, len(existing))
	for _, rec := range existing {
		byID[rec.ID] = rec
	}

	sync := &childSync{table: childTable}
	collections := make([]map[string]any, 0, len(rows))
	kept := make(map[string]struct{}, len(rows))
	for i, row := range rows {
		values := make(map[string]any, len(row))
		rowID := ""
		for k, v := range row {
			switch k {
			case "id":
				if s, ok := v.(string); ok {
					rowID = s
				}
			case "version", "docstatus", "children":
				continue
			default:
				values[k] = v
			}
		}
		if owner, ok := values[rel.OwnerField]; ok && owner != nil && owner != masterID {
			return nil, nil, fmt.Errorf("%w: row %d owner %q must equal master %q", ErrInvalidReference, i, rel.OwnerField, masterID)
		}
		values[rel.OwnerField] = masterID

		if rowID != "" {
			cur, ok := byID[rowID]
			if !ok {
				return nil, nil, fmt.Errorf("%w: child %q is not part of this document", ErrRecordNotFound, rowID)
			}
			if _, dup := kept[rowID]; dup {
				return nil, nil, fmt.Errorf("%w: child %q appears twice", ErrInvalidChildren, rowID)
			}
			kept[rowID] = struct{}{}
			data, err := s.prepareData(ctx, childTable, values, cur.Data, opts)
			if err != nil {
				return nil, nil, fmt.Errorf("%s row %d: %w", rel.Name, i, err)
			}
			updated := cur
			updated.Data = data
			updated.Version = cur.Version + 1
			updated.UpdatedAt = now
			updated.UpdatedBy = actor
			sync.updated = append(sync.updated, &updated)
			collections = append(collections, data)
			continue
		}

		data, err := s.prepareData(ctx, childTable, values, nil, opts)
		if err != nil {
			return nil, nil, fmt.Errorf("%s row %d: %w", rel.Name, i, err)
		}
		created := &domain.Record{
			ID:         id.New(),
			ResourceID: childTable.ResourceID,
			Data:       data,
			Version:    1,
			CreatedAt:  now,
			UpdatedAt:  now,
			CreatedBy:  actor,
			UpdatedBy:  actor,
		}
		sync.created = append(sync.created, created)
		collections = append(collections, data)
	}
	for _, rec := range existing {
		if _, ok := kept[rec.ID]; !ok {
			sync.deleted = append(sync.deleted, rec.ID)
		}
	}
	return sync, collections, nil
}

// applyChildSync 在调用方事务内写入某个关系的变更。
func (s *Service) applyChildSync(ctx context.Context, sync *childSync, actor string, now time.Time) error {
	for _, rec := range sync.created {
		if err := s.records.Create(ctx, sync.table.TableName, rec); err != nil {
			return fmt.Errorf("create child: %w", err)
		}
	}
	for _, rec := range sync.updated {
		if err := s.records.Update(ctx, sync.table.TableName, rec); err != nil {
			return mapRecordError(err)
		}
	}
	for _, childID := range sync.deleted {
		if err := s.records.SoftDelete(ctx, sync.table.TableName, childID, actor, now); err != nil {
			return mapRecordError(err)
		}
	}
	return nil
}

// existingRowsData 将现有子记录展平为聚合行。
func existingRowsData(records []domain.Record) []map[string]any {
	rows := make([]map[string]any, 0, len(records))
	for _, rec := range records {
		rows = append(rows, rec.Data)
	}
	return rows
}
