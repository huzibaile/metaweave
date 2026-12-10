// Package document provides application services for business documents.
package document

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	domain "metaweave/internal/domain/document"
	"metaweave/internal/domain/metadata"
	"metaweave/internal/platform/dbtx"
	"metaweave/internal/platform/id"
)

// SchemaApplier creates physical tables from published metadata.
type SchemaApplier struct {
	pool   *pgxpool.Pool
	schema domain.SchemaRepository
}

// NewSchemaApplier returns a new schema applier.
func NewSchemaApplier(pool *pgxpool.Pool, schema domain.SchemaRepository) *SchemaApplier {
	return &SchemaApplier{pool: pool, schema: schema}
}

// Apply creates or updates the physical schema for a published resource revision.
func (a *SchemaApplier) Apply(ctx context.Context, pkg metadata.Package, res metadata.Resource, rev metadata.Revision) error {
	if res.Kind != metadata.ResourceKindEntity && res.Kind != metadata.ResourceKindDocument {
		return nil
	}

	existing, err := a.schema.GetTable(ctx, res.ID, rev.ID)
	if err != nil {
		return fmt.Errorf("check existing table: %w", err)
	}
	if existing != nil {
		// Already applied for this revision.
		return nil
	}

	fields, err := extractFields(rev.Snapshot, res.LogicalID)
	if err != nil {
		return fmt.Errorf("extract fields: %w", err)
	}

	// Identifiers are validated when metadata is registered, but a snapshot may
	// predate that rule, so validate again before splicing names into DDL.
	if err := metadata.ValidateIdentifier("namespace", pkg.Namespace); err != nil {
		return fmt.Errorf("invalid namespace for table %s: %w", res.LogicalID, err)
	}
	if err := metadata.ValidateIdentifier("resource logicalId", res.LogicalID); err != nil {
		return err
	}
	for _, f := range fields {
		if err := metadata.ValidateIdentifier("field logicalId", f.LogicalID); err != nil {
			return err
		}
	}

	tableName := physicalTableName(pkg.Namespace, res.LogicalID)
	if len(tableName) > 63 {
		return fmt.Errorf("physical table name %q exceeds 63 characters", tableName)
	}
	if err := a.createPhysicalTable(ctx, tableName, fields); err != nil {
		return fmt.Errorf("create physical table: %w", err)
	}

	tableID := id.New()
	table := &domain.ResourceTable{
		ID:         tableID,
		ResourceID: res.ID,
		TableName:  tableName,
		RevisionID: rev.ID,
		CreatedAt:  time.Now().UTC(),
	}

	// First record the table row so child column records can reference it.
	if err := a.schema.CreateTable(ctx, table); err != nil {
		return fmt.Errorf("record resource table: %w", err)
	}

	for _, f := range fields {
		if !f.FieldType.Valid() {
			return fmt.Errorf("field %s: unsupported field type %q", f.LogicalID, f.FieldType)
		}
		// Every field gets a mapping row, including formula fields. Formula
		// values live in the data JSONB and have no dedicated physical column,
		// but the mapping is what tells the document service to recompute them.
		if err := a.schema.CreateColumn(ctx, &domain.TableColumn{
			ID:                  id.New(),
			ResourceTableID:     tableID,
			FieldID:             f.ID,
			FieldLogicalID:      f.LogicalID,
			ColumnName:          f.LogicalID,
			ColumnType:          string(f.FieldType),
			Formula:             f.Formula,
			Required:            f.Required,
			DefaultValue:        f.DefaultValue,
			ReferenceResourceID: f.ReferenceResourceID,
			CreatedAt:           time.Now().UTC(),
		}); err != nil {
			return fmt.Errorf("record table column: %w", err)
		}
		table.Columns = append(table.Columns, domain.ColumnMapping{
			FieldLogicalID:      f.LogicalID,
			ColumnName:          f.LogicalID,
			FieldType:           string(f.FieldType),
			Formula:             f.Formula,
			Required:            f.Required,
			DefaultValue:        f.DefaultValue,
			ReferenceResourceID: f.ReferenceResourceID,
		})
	}

	relations, err := extractMasterDetailRelations(rev.Snapshot, pkg.Namespace, res.ID)
	if err != nil {
		return fmt.Errorf("extract master-detail relations: %w", err)
	}
	for i := range relations {
		relations[i].ResourceTableID = tableID
		if err := a.schema.CreateTableRelation(ctx, &relations[i]); err != nil {
			return fmt.Errorf("record table relation: %w", err)
		}
	}

	return nil
}

// physicalTableName derives the deterministic physical table name for a
// published resource.
func physicalTableName(namespace, resourceLogicalID string) string {
	return fmt.Sprintf("mw_doc_%s_%s", namespace, resourceLogicalID)
}

// extractMasterDetailRelations returns the master_detail bindings whose
// source is the given resource, with the deterministic child table name and
// the owner field taken from the snapshot.
func extractMasterDetailRelations(snapshot map[string]any, namespace, sourceResourceID string) ([]domain.TableRelation, error) {
	relList := mapSlice(snapshot["relations"])
	if relList == nil {
		return nil, nil
	}
	resList := mapSlice(snapshot["resources"])
	logicalByID := make(map[string]string, len(resList))
	for _, resMap := range resList {
		logicalByID[stringValue(resMap["id"])] = stringValue(resMap["logicalId"])
	}

	now := time.Now().UTC()
	var relations []domain.TableRelation
	for _, rm := range relList {
		if stringValue(rm["sourceResourceId"]) != sourceResourceID {
			continue
		}
		if metadata.RelationKind(stringValue(rm["kind"])) != metadata.RelationKindMasterDetail {
			continue
		}
		targetID := stringValue(rm["targetResourceId"])
		childLogicalID := logicalByID[targetID]
		if childLogicalID == "" {
			return nil, fmt.Errorf("relation %q target resource is not in snapshot", stringValue(rm["name"]))
		}
		relations = append(relations, domain.TableRelation{
			ID:               id.New(),
			Name:             stringValue(rm["name"]),
			TargetResourceID: targetID,
			ChildTableName:   physicalTableName(namespace, childLogicalID),
			OwnerField:       stringValue(rm["ownerField"]),
			CreatedAt:        now,
		})
	}
	return relations, nil
}

func (a *SchemaApplier) createPhysicalTable(ctx context.Context, tableName string, fields []metadata.Field) error {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("CREATE TABLE IF NOT EXISTS \"%s\" (", tableName))
	sb.WriteString("id UUID PRIMARY KEY DEFAULT gen_random_uuid(),")
	sb.WriteString("resource_id UUID NOT NULL REFERENCES mw_resource(id) ON DELETE RESTRICT,")
	sb.WriteString("data JSONB NOT NULL DEFAULT '{}'::jsonb,")
	sb.WriteString("version BIGINT NOT NULL DEFAULT 1,")
	sb.WriteString("docstatus SMALLINT NOT NULL DEFAULT 0 CHECK (docstatus IN (0,1,2)),")
	sb.WriteString("archived_at TIMESTAMPTZ,")
	sb.WriteString("deleted_at TIMESTAMPTZ,")
	sb.WriteString("created_at TIMESTAMPTZ NOT NULL DEFAULT now(),")
	sb.WriteString("updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),")
	sb.WriteString("created_by TEXT NOT NULL DEFAULT '',")
	sb.WriteString("updated_by TEXT NOT NULL DEFAULT ''")
	sb.WriteString(")")

	_, err := dbtx.From(ctx, a.pool).Exec(ctx, sb.String())
	return err
}

func extractFields(snapshot map[string]any, resourceLogicalID string) ([]metadata.Field, error) {
	resList := mapSlice(snapshot["resources"])
	if resList == nil {
		return nil, fmt.Errorf("snapshot resources invalid")
	}

	var targetResourceID string
	for _, resMap := range resList {
		if stringValue(resMap["logicalId"]) != resourceLogicalID {
			continue
		}
		targetResourceID = stringValue(resMap["id"])
		break
	}
	if targetResourceID == "" {
		return nil, fmt.Errorf("resource %s not found in snapshot", resourceLogicalID)
	}

	fieldList := mapSlice(snapshot["fields"])
	if fieldList == nil {
		return nil, nil
	}
	var fields []metadata.Field
	for _, fm := range fieldList {
		if stringValue(fm["resourceId"]) != targetResourceID {
			continue
		}
		f, err := fieldFromMap(fm)
		if err != nil {
			return nil, err
		}
		fields = append(fields, f)
	}
	return fields, nil
}

func mapSlice(v any) []map[string]any {
	switch s := v.(type) {
	case []map[string]any:
		return s
	case []any:
		var out []map[string]any
		for _, item := range s {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func fieldFromMap(m map[string]any) (metadata.Field, error) {
	f := metadata.Field{
		ID:                  stringValue(m["id"]),
		ResourceID:          stringValue(m["resourceId"]),
		LogicalID:           stringValue(m["logicalId"]),
		Name:                stringValue(m["name"]),
		Label:               stringValue(m["label"]),
		FieldType:           metadata.FieldType(stringValue(m["fieldType"])),
		Formula:             stringValue(m["formula"]),
		ReferenceResourceID: stringValue(m["referenceResourceId"]),
		DefaultValue:        stringValue(m["defaultValue"]),
	}
	if v, ok := m["required"].(bool); ok {
		f.Required = v
	}
	if v, ok := m["unique"].(bool); ok {
		f.Unique = v
	}
	if v, ok := m["indexed"].(bool); ok {
		f.Indexed = v
	}
	if v, ok := numberValue(m["sortOrder"]); ok {
		f.SortOrder = v
	}
	return f, nil
}

func numberValue(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

func stringValue(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}
