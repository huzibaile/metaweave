// Package document 提供业务文档的应用服务。
package document

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/document"
	"github.com/huzibaile/metaweave/internal/domain/metadata"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// SchemaApplier 根据已发布的元数据创建物理表。
type SchemaApplier struct {
	pool   *pgxpool.Pool
	schema domain.SchemaRepository
}

// NewSchemaApplier 返回一个新的 schema 应用器。
func NewSchemaApplier(pool *pgxpool.Pool, schema domain.SchemaRepository) *SchemaApplier {
	return &SchemaApplier{pool: pool, schema: schema}
}

// Apply 为已发布的资源版本创建或更新物理 schema。
func (a *SchemaApplier) Apply(ctx context.Context, pkg metadata.Package, res metadata.Resource, rev metadata.Revision) error {
	if res.Kind != metadata.ResourceKindEntity && res.Kind != metadata.ResourceKindDocument {
		return nil
	}

	existing, err := a.schema.GetTable(ctx, res.ID, rev.ID)
	if err != nil {
		return fmt.Errorf("check existing table: %w", err)
	}
	if existing != nil {
		// 该版本已经应用过；仍补齐回滚后可能缺失的列映射。
		return a.ensureColumns(ctx, existing, rev, res)
	}

	fields, err := extractFields(rev.Snapshot, res.LogicalID)
	if err != nil {
		return fmt.Errorf("extract fields: %w", err)
	}

	// 标识符在注册元数据时已校验，但快照可能早于
	// 该规则，因此在把名称拼入 DDL 前再次校验。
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

	tableName := metadata.PhysicalTableName(pkg.Namespace, res.LogicalID)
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

	// 先记录表行，以便子列记录可以引用它。
	if err := a.schema.CreateTable(ctx, table); err != nil {
		return fmt.Errorf("record resource table: %w", err)
	}

	for _, f := range fields {
		if !f.FieldType.Valid() {
			return fmt.Errorf("field %s: unsupported field type %q", f.LogicalID, f.FieldType)
		}
		// 每个字段都会得到一条映射行，包括公式字段。公式
		// 值存放在 data JSONB 中，没有专门的物理列，
		// 但正是这条映射告诉文档服务需要重算它们。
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
			ReadPermission:      f.ReadPermission,
			WritePermission:     f.WritePermission,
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
			ReadPermission:      f.ReadPermission,
			WritePermission:     f.WritePermission,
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

// ensureColumns 为已存在的物理表补齐缺失的字段映射。删除字段会级联
// 删除映射行；回滚到删除前修订时表行仍在，必须恢复列映射才能读写。
func (a *SchemaApplier) ensureColumns(ctx context.Context, table *domain.ResourceTable, rev metadata.Revision, res metadata.Resource) error {
	fields, err := extractFields(rev.Snapshot, res.LogicalID)
	if err != nil {
		return fmt.Errorf("extract fields: %w", err)
	}
	present := make(map[string]struct{}, len(table.Columns))
	for _, c := range table.Columns {
		present[c.FieldLogicalID] = struct{}{}
	}
	for _, f := range fields {
		if _, ok := present[f.LogicalID]; ok {
			continue
		}
		if err := a.schema.CreateColumn(ctx, &domain.TableColumn{
			ID:                  id.New(),
			ResourceTableID:     table.ID,
			FieldID:             f.ID,
			FieldLogicalID:      f.LogicalID,
			ColumnName:          f.LogicalID,
			ColumnType:          string(f.FieldType),
			Formula:             f.Formula,
			Required:            f.Required,
			DefaultValue:        f.DefaultValue,
			ReferenceResourceID: f.ReferenceResourceID,
			ReadPermission:      f.ReadPermission,
			WritePermission:     f.WritePermission,
			CreatedAt:           time.Now().UTC(),
		}); err != nil {
			return fmt.Errorf("restore table column %s: %w", f.LogicalID, err)
		}
	}
	return nil
}

// extractMasterDetailRelations 返回源为指定资源的
// master_detail 绑定，并附带确定性的子表名和
// 取自快照的 owner 字段。
func extractMasterDetailRelations(raw map[string]any, namespace, sourceResourceID string) ([]domain.TableRelation, error) {
	snapshot, err := metadata.DecodeSnapshot(raw)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var relations []domain.TableRelation
	for _, rel := range snapshot.Relations {
		if rel.SourceResourceID != sourceResourceID {
			continue
		}
		if metadata.RelationKind(rel.Kind) != metadata.RelationKindMasterDetail {
			continue
		}
		target, ok := snapshot.ResourceByID(rel.TargetResourceID)
		if !ok {
			return nil, fmt.Errorf("relation %q target resource is not in snapshot", rel.Name)
		}
		relations = append(relations, domain.TableRelation{
			ID:               id.New(),
			Name:             rel.Name,
			TargetResourceID: rel.TargetResourceID,
			ChildTableName:   metadata.PhysicalTableName(namespace, target.LogicalID),
			OwnerField:       rel.OwnerField,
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
	sb.WriteString("updated_by TEXT NOT NULL DEFAULT '',")
	sb.WriteString("org_unit_id UUID")
	sb.WriteString(")")

	if _, err := dbtx.From(ctx, a.pool).Exec(ctx, sb.String()); err != nil {
		return err
	}

	// JSONB 模式下唯一与索引约束通过表达式索引落地；
	// 软删除记录不参与唯一性判断，避免删除后无法复用值。
	for _, f := range fields {
		if f.Formula != "" || (!f.Unique && !f.Indexed) {
			continue
		}
		expr, err := jsonColumnExpr(f)
		if err != nil {
			return err
		}
		indexName := jsonIndexName(f.LogicalID, f.Unique)
		statement := fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "%s" ON "%s" ((%s)) WHERE deleted_at IS NULL`,
			indexName, tableName, expr)
		if f.Unique {
			statement = fmt.Sprintf(`CREATE UNIQUE INDEX IF NOT EXISTS "%s" ON "%s" ((%s)) WHERE deleted_at IS NULL AND data ? '%s' AND (data->>'%s') IS NOT NULL`,
				indexName, tableName, expr, f.LogicalID, f.LogicalID)
		}
		if _, err := dbtx.From(ctx, a.pool).Exec(ctx, statement); err != nil {
			return fmt.Errorf("create index %s: %w", indexName, err)
		}
	}
	return nil
}

// jsonColumnExpr 返回按字段类型比较的 JSONB 表达式，
// 使数值与布尔值按语义而不是文本字面量判重。
func jsonColumnExpr(f metadata.Field) (string, error) {
	key := fmt.Sprintf("data->>'%s'", f.LogicalID)
	switch f.FieldType {
	case metadata.FieldTypeInteger:
		return "(" + key + ")::bigint", nil
	case metadata.FieldTypeDecimal:
		return "(" + key + ")::numeric", nil
	case metadata.FieldTypeBoolean:
		return "(" + key + ")::boolean", nil
	default:
		return key, nil
	}
}

// jsonIndexName 生成确定性索引名，避免超长表名与字段名的 63 字节限制。
func jsonIndexName(fieldLogicalID string, unique bool) string {
	sum := sha1.Sum([]byte(fieldLogicalID))
	prefix := "ix_mw_"
	if unique {
		prefix = "uq_mw_"
	}
	return prefix + hex.EncodeToString(sum[:8])
}

func extractFields(raw map[string]any, resourceLogicalID string) ([]metadata.Field, error) {
	snapshot, err := metadata.DecodeSnapshot(raw)
	if err != nil {
		return nil, err
	}
	target, ok := snapshot.Resource(resourceLogicalID)
	if !ok {
		return nil, fmt.Errorf("resource %s not found in snapshot", resourceLogicalID)
	}
	fields := make([]metadata.Field, 0, len(snapshot.Fields))
	for _, field := range snapshot.FieldsFor(target.ID) {
		fields = append(fields, field.Field())
	}
	return fields, nil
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
