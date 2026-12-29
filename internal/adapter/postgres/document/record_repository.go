// Package document 实现文档记录与 schema 仓储的 PostgreSQL 版本。
package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/huzibaile/metaweave/internal/domain/document"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/pgerr"
)

const recordColumns = `id, resource_id, data, version, docstatus, archived_at, deleted_at, created_at, updated_at, created_by, updated_by, COALESCE(org_unit_id::text, '')`

// RecordRepository 使用 PostgreSQL 实现 domain.RecordRepository。
type RecordRepository struct {
	pool *pgxpool.Pool
}

// NewRecordRepository 返回一个新的记录仓储。
func NewRecordRepository(pool *pgxpool.Pool) *RecordRepository {
	return &RecordRepository{pool: pool}
}

// RunInTx 在数据库事务中运行 fn。
func (r *RecordRepository) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTx(ctx, r.pool, fn)
}

// Create 以草稿状态插入一条新的业务记录。
func (r *RecordRepository) Create(ctx context.Context, tableName string, record *domain.Record) error {
	dataJSON, err := json.Marshal(record.Data)
	if err != nil {
		return fmt.Errorf("marshal data: %w", err)
	}
	_, err = dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`INSERT INTO %s (id, resource_id, data, version, docstatus, created_at, updated_at, created_by, updated_by, org_unit_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,'')::uuid)`, pgx.Identifier{tableName}.Sanitize()),
		record.ID, record.ResourceID, dataJSON, record.Version, domain.DocStatusDraft, record.CreatedAt, record.UpdatedAt, record.CreatedBy, record.UpdatedBy, record.OrgUnitID,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err) {
			return domain.ErrDuplicateValue
		}
		return fmt.Errorf("create record: %w", err)
	}
	return nil
}

// GetIncludingDeleted 按 ID 获取记录，包含已软删除的记录。
func (r *RecordRepository) GetIncludingDeleted(ctx context.Context, tableName, id string) (*domain.Record, error) {
	rec, err := r.getRecord(ctx, tableName, id, true)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, domain.ErrRecordNotFound
	}
	return rec, nil
}

// Restore 清除软删除标记并递增版本。守卫要求记录仍处于删除
// 状态且版本匹配；并发变化返回版本冲突。
func (r *RecordRepository) Restore(ctx context.Context, tableName, id string, version int64, actor string, at time.Time) error {
	tag, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`UPDATE %s SET deleted_at=NULL, version=version+1, updated_at=$3, updated_by=$4 WHERE id=$1 AND version=$2 AND deleted_at IS NOT NULL`,
			pgx.Identifier{tableName}.Sanitize()),
		id, version, at, actor)
	if err != nil {
		if pgerr.IsUniqueViolation(err) {
			return domain.ErrDuplicateValue
		}
		return fmt.Errorf("restore record: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrVersionConflict
	}
	return nil
}

// GetByID 按 ID 获取未删除的记录。软删除的记录会被隐藏。
func (r *RecordRepository) GetByID(ctx context.Context, tableName, id string) (*domain.Record, error) {
	rec, err := r.getRecord(ctx, tableName, id, false)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, domain.ErrRecordNotFound
	}
	return rec, nil
}

func (r *RecordRepository) getRecord(ctx context.Context, tableName, id string, includeDeleted bool) (*domain.Record, error) {
	query := fmt.Sprintf(`SELECT %s FROM %s WHERE id=$1`, recordColumns, pgx.Identifier{tableName}.Sanitize())
	if !includeDeleted {
		query += ` AND deleted_at IS NULL`
	}
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, query, id)
	var rec domain.Record
	var dataJSON []byte
	if err := row.Scan(&rec.ID, &rec.ResourceID, &dataJSON, &rec.Version, &rec.DocStatus, &rec.ArchivedAt, &rec.DeletedAt,
		&rec.CreatedAt, &rec.UpdatedAt, &rec.CreatedBy, &rec.UpdatedBy, &rec.OrgUnitID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get record: %w", err)
	}
	data, err := unmarshalData(dataJSON)
	if err != nil {
		return nil, fmt.Errorf("unmarshal data: %w", err)
	}
	rec.Data = data
	return &rec, nil
}

func unmarshalData(dataJSON []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(dataJSON))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = normalizeJSONValue(v)
	}
	return out, nil
}

func normalizeJSONValue(v any) any {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		// 非整数数字保留原始 JSON 字面量，避免公式结果
		// 或高精度小数在回读时被 float64 截断。
		return x
	default:
		return v
	}
}

// Update 使用乐观锁更新一条草稿记录。
func (r *RecordRepository) Update(ctx context.Context, tableName string, record *domain.Record) error {
	dataJSON, err := json.Marshal(record.Data)
	if err != nil {
		return fmt.Errorf("marshal data: %w", err)
	}
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`UPDATE %s SET data=$1, version=$2, updated_at=$3, updated_by=$4 WHERE id=$5 AND version=$6 AND docstatus=$7 AND deleted_at IS NULL AND archived_at IS NULL`, pgx.Identifier{tableName}.Sanitize()),
		dataJSON, record.Version, record.UpdatedAt, record.UpdatedBy, record.ID, record.Version-1, domain.DocStatusDraft,
	)
	if err != nil {
		if pgerr.IsUniqueViolation(err) {
			return domain.ErrDuplicateValue
		}
		return fmt.Errorf("update record: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return r.classifyConflict(ctx, tableName, record.ID, record.Version-1)
	}
	return nil
}

// SoftDelete 将记录标记为已删除。只有未归档的草稿和已取消文档
// 才可以被删除。
func (r *RecordRepository) SoftDelete(ctx context.Context, tableName, id, actor string, at time.Time) error {
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`UPDATE %s SET deleted_at=$1, version=version+1, updated_at=$1, updated_by=$2 WHERE id=$3 AND deleted_at IS NULL AND archived_at IS NULL AND docstatus IN ($4,$5)`, pgx.Identifier{tableName}.Sanitize()),
		at, actor, id, domain.DocStatusDraft, domain.DocStatusCancelled,
	)
	if err != nil {
		return fmt.Errorf("delete record: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return r.classifyConflict(ctx, tableName, id, -1)
	}
	return nil
}

// SetDocStatus 在状态和版本校验的保护下应用一次生命周期迁移。
func (r *RecordRepository) SetDocStatus(ctx context.Context, tableName, id string, from, to int, version int64, actor string, at time.Time) error {
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`UPDATE %s SET docstatus=$1, version=version+1, updated_at=$2, updated_by=$3 WHERE id=$4 AND docstatus=$5 AND version=$6 AND deleted_at IS NULL AND archived_at IS NULL`, pgx.Identifier{tableName}.Sanitize()),
		to, at, actor, id, from, version,
	)
	if err != nil {
		return fmt.Errorf("set docstatus: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return r.classifyConflict(ctx, tableName, id, version)
	}
	return nil
}

// SetArchived 在版本校验的保护下归档或取消归档记录。
func (r *RecordRepository) SetArchived(ctx context.Context, tableName, id string, archived bool, version int64, actor string, at time.Time) error {
	var archivedAt any
	if archived {
		archivedAt = at
	}
	guard := "archived_at IS NULL"
	if !archived {
		guard = "archived_at IS NOT NULL"
	}
	cmd, err := dbtx.From(ctx, r.pool).Exec(ctx,
		fmt.Sprintf(`UPDATE %s SET archived_at=$1, version=version+1, updated_at=$2, updated_by=$3 WHERE id=$4 AND version=$5 AND deleted_at IS NULL AND %s`, pgx.Identifier{tableName}.Sanitize(), guard),
		archivedAt, at, actor, id, version,
	)
	if err != nil {
		return fmt.Errorf("set archived: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return r.classifyArchiveConflict(ctx, tableName, id, version, archived)
	}
	return nil
}

// classifyConflict 将失败的受保护写入映射为最精确的领域错误。
func (r *RecordRepository) classifyConflict(ctx context.Context, tableName, id string, expectedVersion int64) error {
	rec, err := r.getRecord(ctx, tableName, id, true)
	if err != nil {
		return err
	}
	if rec == nil || rec.IsDeleted() {
		return domain.ErrRecordNotFound
	}
	if expectedVersion >= 0 && rec.Version != expectedVersion {
		return domain.ErrVersionConflict
	}
	if rec.IsArchived() {
		return domain.ErrArchived
	}
	return domain.ErrInvalidState
}

func (r *RecordRepository) classifyArchiveConflict(ctx context.Context, tableName, id string, expectedVersion int64, archived bool) error {
	rec, err := r.getRecord(ctx, tableName, id, true)
	if err != nil {
		return err
	}
	if rec == nil || rec.IsDeleted() {
		return domain.ErrRecordNotFound
	}
	if rec.Version != expectedVersion {
		return domain.ErrVersionConflict
	}
	if archived && rec.IsArchived() {
		return domain.ErrArchived
	}
	return domain.ErrInvalidState
}

// ListByOwner 返回所有者引用列匹配 ownerID 的未删除记录，
// 按创建时间从旧到新排列。
func (r *RecordRepository) ListByOwner(ctx context.Context, tableName, ownerField, ownerID string) ([]domain.Record, error) {
	query := fmt.Sprintf(`SELECT %s FROM %s WHERE data->>$1 = $2 AND deleted_at IS NULL ORDER BY created_at, id`,
		recordColumns, pgx.Identifier{tableName}.Sanitize())
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, ownerField, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list by owner: %w", err)
	}
	defer rows.Close()
	var records []domain.Record
	for rows.Next() {
		var rec domain.Record
		var dataJSON []byte
		if err := rows.Scan(&rec.ID, &rec.ResourceID, &dataJSON, &rec.Version, &rec.DocStatus, &rec.ArchivedAt, &rec.DeletedAt,
			&rec.CreatedAt, &rec.UpdatedAt, &rec.CreatedBy, &rec.UpdatedBy, &rec.OrgUnitID); err != nil {
			return nil, fmt.Errorf("scan owner record: %w", err)
		}
		data, err := unmarshalData(dataJSON)
		if err != nil {
			return nil, fmt.Errorf("unmarshal owner data: %w", err)
		}
		rec.Data = data
		records = append(records, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate owner records: %w", err)
	}
	return records, nil
}

// ExistsReference 报告是否有未删除记录在给定 JSONB 字段中
// 含有该值。
func (r *RecordRepository) ExistsReference(ctx context.Context, tableName, field, value string) (bool, error) {
	query := fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s WHERE data->>$1 = $2 AND deleted_at IS NULL)`,
		pgx.Identifier{tableName}.Sanitize())
	var exists bool
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx, query, field, value).Scan(&exists); err != nil {
		return false, fmt.Errorf("exists reference: %w", err)
	}
	return exists, nil
}

// listSortColumnPattern 校验排序键只包含普通标识符，防止 SQL 注入。
var listSortColumnPattern = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// List 返回一页记录及匹配总数。排序总是追加 id 作为最后一级键，
// 保证分页稳定；过滤值以参数传入，过滤键作为 JSONB 操作数传入。
// Aggregate 在版本快照映射出的物理表上执行受控聚合。列名由服务层
// 从发布快照映射并通过白名单正则复核；过滤键作为参数传入。
func (r *RecordRepository) Aggregate(ctx context.Context, tableName string, opts domain.AggregateOptions) ([]domain.AggregateRow, error) {
	if (opts.Column != "" && !listSortColumnPattern.MatchString(opts.Column)) || (opts.GroupBy != "" && !listSortColumnPattern.MatchString(opts.GroupBy)) {
		return nil, fmt.Errorf("invalid aggregate column")
	}
	conditions := make([]string, 0, 2+len(opts.Filters))
	args := make([]any, 0, 2+2*len(opts.Filters))
	switch opts.Deleted {
	case "":
		conditions = append(conditions, "deleted_at IS NULL")
	case "only":
		conditions = append(conditions, "deleted_at IS NOT NULL")
	}
	if opts.Status != nil {
		args = append(args, *opts.Status)
		conditions = append(conditions, fmt.Sprintf("docstatus = $%d", len(args)))
	}
	for _, filter := range opts.Filters {
		args = append(args, filter.Column, filter.Value)
		conditions = append(conditions, fmt.Sprintf("data->>$%d = $%d", len(args)-1, len(args)))
	}
	if opts.SelfPrincipal != "" {
		args = append(args, opts.SelfPrincipal)
		conditions = append(conditions, fmt.Sprintf("created_by = $%d", len(args)))
	}
	if opts.OrgUnitIDs != nil {
		args = append(args, opts.OrgUnitIDs)
		conditions = append(conditions, fmt.Sprintf("org_unit_id = ANY($%d::uuid[])", len(args)))
	}
	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}
	table := pgx.Identifier{tableName}.Sanitize()

	var aggExpr string
	if opts.Agg == "count" {
		aggExpr = "trim_scale(count(*)::numeric)::text"
	} else {
		args = append(args, opts.Column)
		// 生僻精度金额经 SQL numeric 聚合后以精确十进制文本返回，
		// 不经过 pgx 的 float64 扫描。
		aggExpr = fmt.Sprintf("COALESCE(trim_scale(%s((data->>$%d)::numeric))::text, '')", opts.Agg, len(args))
	}
	groupSelect, groupBy := "", ""
	if opts.GroupBy != "" {
		args = append(args, opts.GroupBy)
		groupSelect = fmt.Sprintf("data->>$%d::text AS group_value, ", len(args))
		groupBy = " GROUP BY 1 ORDER BY 1"
	}
	query := fmt.Sprintf("SELECT %s%s FROM %s%s%s LIMIT 1000", groupSelect, aggExpr, table, where, groupBy)
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("aggregate records: %w", err)
	}
	defer rows.Close()

	out := make([]domain.AggregateRow, 0)
	for rows.Next() {
		var row domain.AggregateRow
		var value string
		if opts.GroupBy != "" {
			var group string
			if err := rows.Scan(&group, &value); err != nil {
				return nil, fmt.Errorf("scan aggregate row: %w", err)
			}
			row.Group = group
		} else if err := rows.Scan(&value); err != nil {
			return nil, fmt.Errorf("scan aggregate row: %w", err)
		}
		row.Value = domain.NumericValue(value)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate aggregate rows: %w", err)
	}
	return out, nil
}

func (r *RecordRepository) List(ctx context.Context, tableName string, opts domain.ListOptions) ([]domain.Record, int64, error) {
	if !listSortColumnPattern.MatchString(opts.Sort) {
		return nil, 0, fmt.Errorf("invalid sort column %q", opts.Sort)
	}

	conditions := make([]string, 0, 2+len(opts.Filters))
	args := make([]any, 0, 2+2*len(opts.Filters))
	switch opts.Deleted {
	case "":
		conditions = append(conditions, "deleted_at IS NULL")
	case "only":
		conditions = append(conditions, "deleted_at IS NOT NULL")
	}
	if opts.Status != nil {
		args = append(args, *opts.Status)
		conditions = append(conditions, fmt.Sprintf("docstatus = $%d", len(args)))
	}
	for _, filter := range opts.Filters {
		args = append(args, filter.Column, filter.Value)
		conditions = append(conditions, fmt.Sprintf("data->>$%d = $%d", len(args)-1, len(args)))
	}
	if opts.SelfPrincipal != "" {
		args = append(args, opts.SelfPrincipal)
		conditions = append(conditions, fmt.Sprintf("created_by = $%d", len(args)))
	}
	if opts.OrgUnitIDs != nil {
		args = append(args, opts.OrgUnitIDs)
		conditions = append(conditions, fmt.Sprintf("org_unit_id = ANY($%d::uuid[])", len(args)))
	}
	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}
	table := pgx.Identifier{tableName}.Sanitize()

	var total int64
	if err := dbtx.From(ctx, r.pool).QueryRow(ctx,
		fmt.Sprintf(`SELECT count(*) FROM %s%s`, table, where), args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count records: %w", err)
	}

	order := " ORDER BY " + opts.Sort
	if opts.Desc {
		order += " DESC"
	}
	if opts.Sort != "id" {
		order += ", id ASC"
	}
	pageArgs := append(append([]any{}, args...), opts.Limit, opts.Offset)
	query := fmt.Sprintf(`SELECT %s FROM %s%s%s LIMIT $%d OFFSET $%d`,
		recordColumns, table, where, order, len(args)+1, len(args)+2)
	rows, err := dbtx.From(ctx, r.pool).Query(ctx, query, pageArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list records: %w", err)
	}
	defer rows.Close()

	records := make([]domain.Record, 0, opts.Limit)
	for rows.Next() {
		var rec domain.Record
		var dataJSON []byte
		if err := rows.Scan(&rec.ID, &rec.ResourceID, &dataJSON, &rec.Version, &rec.DocStatus, &rec.ArchivedAt, &rec.DeletedAt,
			&rec.CreatedAt, &rec.UpdatedAt, &rec.CreatedBy, &rec.UpdatedBy, &rec.OrgUnitID); err != nil {
			return nil, 0, fmt.Errorf("scan listed record: %w", err)
		}
		data, err := unmarshalData(dataJSON)
		if err != nil {
			return nil, 0, fmt.Errorf("unmarshal listed data: %w", err)
		}
		rec.Data = data
		records = append(records, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate listed records: %w", err)
	}
	return records, total, nil
}
