package document

import (
	"context"
	"errors"
	"fmt"
	"time"

	domain "metaweave/internal/domain/document"
	"metaweave/internal/domain/formula"
	"metaweave/internal/platform/id"
)

// Relation and reference errors.
var (
	ErrReferenceMissing = errors.New("referenced document does not exist")
	ErrReferenced       = errors.New("document is referenced by another document")
	ErrHasChildren      = errors.New("document has live child documents")
	ErrInvalidChildren  = errors.New("invalid child collection")
	ErrInvalidReference = errors.New("invalid reference value")
)

// prepareOptions carries per-call context for prepareData.
type prepareOptions struct {
	// collections supplies master_detail rows to aggregate formulas.
	collections map[string][]map[string]any
	// skipRefs names reference fields whose target existence is validated
	// elsewhere (the owner field of a child row points at the master being
	// created in the same transaction).
	skipRefs map[string]struct{}
}

// documentContext is the formula context for one document: scalar field
// values plus master_detail collections for aggregate functions.
type documentContext struct {
	values      formula.MapContext
	collections map[string][]map[string]any
}

// Get returns a scalar field value.
func (c documentContext) Get(name string) (any, bool) {
	return c.values.Get(name)
}

// GetCollection returns the rows of a master_detail collection.
func (c documentContext) GetCollection(name string) ([]map[string]any, bool) {
	rows, ok := c.collections[name]
	return rows, ok
}

// relationsByKey indexes a table's master_detail relations by collection name.
func relationsByKey(table *domain.ResourceTable) map[string]domain.TableRelation {
	index := make(map[string]domain.TableRelation, len(table.Relations))
	for _, rel := range table.Relations {
		index[rel.Name] = rel
	}
	return index
}

// splitRelations separates master_detail arrays from scalar field values. The
// relation keys are reserved: a scalar field may not share their name.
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

// childTable resolves the detail resource's physical table from the schema.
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

// prepareChildren validates and prepares child rows for insertion. The owner
// field is forced to the master ID and may not be overridden by the payload.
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

// childCollections builds aggregate inputs for master formulas. Every
// declared relation is present so aggregate formulas keep working when a
// collection is empty or omitted.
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

// validateReferences checks every reference field value against its target
// resource's current table. Values naming a missing or deleted target return
// ErrReferenceMissing; the write is rejected.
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

// attachChildren loads live child rows and exposes them as arrays under each
// relation name in the record data (in memory only).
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

// childSync describes the changes needed to replace one relation's children:
// rows carrying an id update in place, rows without an id are created, and
// live rows missing from the payload are soft-deleted.
type childSync struct {
	table   *domain.ResourceTable
	created []*domain.Record
	updated []*domain.Record
	deleted []string
}

// prepareChildSync prepares the replacement semantics for one relation and
// returns the post-write rows for aggregate evaluation.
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

// applyChildSync writes one relation's changes inside the caller's transaction.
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

// existingRowsData flattens existing child records into aggregate rows.
func existingRowsData(records []domain.Record) []map[string]any {
	rows := make([]map[string]any, 0, len(records))
	for _, rec := range records {
		rows = append(rows, rec.Data)
	}
	return rows
}
