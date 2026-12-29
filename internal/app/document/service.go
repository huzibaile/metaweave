package document

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/document"
	"github.com/huzibaile/metaweave/internal/domain/formula"
	"github.com/huzibaile/metaweave/internal/domain/metadata"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
	"github.com/huzibaile/metaweave/internal/platform/decimal"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// 常见错误。
var (
	ErrUnknownField       = errors.New("unknown field")
	ErrRequiredField      = errors.New("required field missing")
	ErrInvalidFieldValue  = errors.New("invalid field value")
	ErrRecordNotFound     = errors.New("record not found")
	ErrVersionConflict    = errors.New("version conflict")
	ErrInvalidFormula     = errors.New("invalid formula")
	ErrInvalidState       = errors.New("document state does not allow this operation")
	ErrArchived           = errors.New("document is archived")
	ErrBatchTooLarge      = errors.New("batch size exceeds limit")
	ErrInvalidBatchAction = errors.New("invalid batch action")
	ErrInvalidQuery       = errors.New("invalid list query")
	ErrActorRequired      = errors.New("actor required")
	ErrDuplicateValue     = errors.New("duplicate field value")
	ErrFieldForbidden     = errors.New("field access denied")
	ErrForbidden          = errors.New("access denied")
)

// MaxBatchSize 限制单次批量请求的大小。
const MaxBatchSize = 50

// 列表查询的默认与上限分页大小。
const (
	DefaultListLimit = 20
	MaxListLimit     = 100
)

// listSortColumns 是允许作为排序键的物理列，防止把用户输入
// 直接拼进 ORDER BY。
var listSortColumns = map[string]string{
	"id":         "id",
	"created_at": "created_at",
	"updated_at": "updated_at",
	"version":    "version",
	"docstatus":  "docstatus",
}

// AuditWriter 记录审计事件。
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// LifecycleListener 接收文档删除/恢复事件，用于同步外部生命周期状态。
// 实现必须使用调用方 context 中的事务，以保证与文档变更原子提交。
type LifecycleListener interface {
	DisposeDocument(ctx context.Context, documentID, actor, reason string) error
	RestoreDocument(ctx context.Context, documentID, actor string) error
}

// KnowledgeIndexer 接收文档内容变更，用于重建 AI 检索索引。
// 索引失败不影响文档写入；调用方通过重建接口修复。
type KnowledgeIndexer interface {
	IndexDocument(ctx context.Context, table *domain.ResourceTable, rec *domain.Record) error
	RemoveDocument(ctx context.Context, resourceID, documentID string) error
}

// Service 处理业务文档的 CRUD 与生命周期。
type Service struct {
	access    AccessResolver
	schema    domain.SchemaRepository
	records   domain.RecordRepository
	audit     AuditWriter
	lifecycle LifecycleListener
	indexer   KnowledgeIndexer
	fields    FieldAuthorizer
	now       func() time.Time
}

// NewService 返回一个新的文档服务。可选的审计写入器会记录
// 生命周期状态流转。
func NewService(schema domain.SchemaRepository, records domain.RecordRepository, auditWriter ...AuditWriter) *Service {
	s := &Service{schema: schema, records: records, now: time.Now}
	if len(auditWriter) > 0 {
		s.audit = auditWriter[0]
	}
	return s
}

// SetLifecycleListener 注册文档生命周期监听器。必须在服务
// 开始处理请求前调用。
func (s *Service) SetLifecycleListener(l LifecycleListener) {
	s.lifecycle = l
}

// SetKnowledgeIndexer 注册文档内容索引器。必须在服务开始
// 处理请求前调用；索引失败不会影响文档写入。
func (s *Service) SetKnowledgeIndexer(indexer KnowledgeIndexer) {
	s.indexer = indexer
}

// Create 创建一条业务记录。当资源具有 master_detail
// 关系时，请求负载中以关系为键的数组会被校验，并在同一事务中
// 作为子文档写入：任何无效行都会使整个
// 创建回滚。
func (s *Service) Create(ctx context.Context, table *domain.ResourceTable, input domain.CreateInput) (*domain.Record, error) {
	now := s.now().UTC()
	if err := s.checkFieldWrites(ctx, table, input.Data); err != nil {
		return nil, err
	}
	masterID := id.New()
	scalars, children, err := splitRelations(table, input.Data)
	if err != nil {
		return nil, err
	}
	prepared, err := s.prepareRelations(ctx, table, children, masterID, input.Actor, now)
	if err != nil {
		return nil, err
	}
	opts := &prepareOptions{collections: childCollections(table, prepared)}
	data, err := s.prepareData(ctx, table, scalars, nil, opts)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.accessFor(ctx, table.ResourceID, "document.create", input.Actor); err != nil {
		return nil, err
	}
	orgUnitID := ""
	if s.access != nil {
		orgUnitID, err = s.access.PrimaryOrgID(ctx, input.Actor)
		if err != nil {
			return nil, err
		}
	}
	rec := &domain.Record{
		ID:         masterID,
		ResourceID: table.ResourceID,
		Data:       data,
		Version:    1,
		CreatedAt:  now,
		UpdatedAt:  now,
		CreatedBy:  input.Actor,
		UpdatedBy:  input.Actor,
		OrgUnitID:  orgUnitID,
	}
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.records.Create(ctx, table.TableName, rec); err != nil {
			err = wrapRecordWriteError(err)
			return fmt.Errorf("create record: %w", err)
		}
		if err := s.insertChildren(ctx, table, prepared); err != nil {
			return err
		}
		if err := s.refreshParentAggregates(ctx, table, scalars, now, input.Actor); err != nil {
			return err
		}
		s.sanitizeRecord(ctx, table, rec)
		return s.writeAudit(ctx, input.Actor, "document.create", table.ResourceID, rec.ID, nil, auditDataWithCounts(rec.Data, prepared))
	}); err != nil {
		return nil, err
	}
	if err := s.attachChildren(ctx, table, rec); err != nil {
		return nil, err
	}
	s.sanitizeRecord(ctx, table, rec)
	s.indexRecord(ctx, table, rec)
	return rec, nil
}

// prepareRelations 准备请求负载中每个以关系为键的集合。
func (s *Service) prepareRelations(ctx context.Context, table *domain.ResourceTable, children map[string][]map[string]any, masterID, actor string, now time.Time) (map[string][]*domain.Record, error) {
	prepared := make(map[string][]*domain.Record, len(children))
	for name, rows := range children {
		rel := relationsByKey(table)[name]
		records, err := s.prepareChildren(ctx, table, rel, masterID, actor, now, rows)
		if err != nil {
			return nil, err
		}
		prepared[name] = records
	}
	return prepared, nil
}

// insertChildren 在调用方事务内插入已准备好的子记录。
func (s *Service) insertChildren(ctx context.Context, table *domain.ResourceTable, prepared map[string][]*domain.Record) error {
	for name, records := range prepared {
		rel := relationsByKey(table)[name]
		childTable, err := s.childTable(ctx, rel)
		if err != nil {
			return err
		}
		for _, rec := range records {
			if err := s.records.Create(ctx, childTable.TableName, rec); err != nil {
				err = wrapRecordWriteError(err)
				return fmt.Errorf("create child: %w", err)
			}
		}
	}
	return nil
}

// auditDataWithCounts 返回审计负载数据以及各关系的子行计数。
func auditDataWithCounts(data map[string]any, prepared map[string][]*domain.Record) map[string]any {
	out := make(map[string]any, len(data)+1)
	for k, v := range data {
		out[k] = v
	}
	counts := make(map[string]int, len(prepared))
	for name, records := range prepared {
		counts[name] = len(records)
	}
	out["_children"] = counts
	return out
}

func (s *Service) prepareData(ctx context.Context, table *domain.ResourceTable, input map[string]any, existing map[string]any, opts *prepareOptions) (map[string]any, error) {
	allowed := make(map[string]domain.ColumnMapping, len(table.Columns))
	for _, c := range table.Columns {
		allowed[c.FieldLogicalID] = c
	}
	for k := range input {
		if _, ok := allowed[k]; !ok {
			return nil, fmt.Errorf("%w %q", ErrUnknownField, k)
		}
	}

	// 从已存储的记录开始，这样部分更新能保留调用方
	// 未发送的字段，然后覆盖提交的值。
	data := make(map[string]any, len(existing)+len(input))
	for k, v := range existing {
		data[k] = v
	}
	for k, v := range input {
		data[k] = v
	}

	for _, c := range table.Columns {
		if c.Formula != "" {
			continue
		}
		if v, ok := data[c.FieldLogicalID]; (!ok || v == nil) && c.DefaultValue != "" {
			defaultValue, err := parseFieldDefault(c)
			if err != nil {
				return nil, fmt.Errorf("%w %q: %v", ErrInvalidFieldValue, c.FieldLogicalID, err)
			}
			data[c.FieldLogicalID] = defaultValue
		}
		if c.Required {
			if v, ok := data[c.FieldLogicalID]; !ok || v == nil {
				return nil, fmt.Errorf("%w %q", ErrRequiredField, c.FieldLogicalID)
			}
		}
	}

	var collections map[string][]map[string]any
	var skipRefs map[string]struct{}
	if opts != nil {
		collections = opts.collections
		skipRefs = opts.skipRefs
	}
	if err := s.validateReferences(ctx, table, data, skipRefs); err != nil {
		return nil, err
	}
	if err := s.applyFormulas(table, data, collections); err != nil {
		return nil, err
	}
	return data, nil
}

// parseFieldDefault 将元数据默认值字符串转换为
// 存入 JSONB 负载的值。整数转为数字；小数保持
// 字符串形式以保留任意精度；其余值保持字符串。
func parseFieldDefault(c domain.ColumnMapping) (any, error) {
	switch metadata.FieldType(c.FieldType) {
	case metadata.FieldTypeInteger:
		v, err := strconv.ParseInt(strings.TrimSpace(c.DefaultValue), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("integer default %q", c.DefaultValue)
		}
		return v, nil
	case metadata.FieldTypeBoolean:
		v, err := strconv.ParseBool(strings.TrimSpace(c.DefaultValue))
		if err != nil {
			return nil, fmt.Errorf("boolean default %q", c.DefaultValue)
		}
		return v, nil
	case metadata.FieldTypeDecimal:
		if _, err := decimal.FromString(strings.TrimSpace(c.DefaultValue)); err != nil {
			return nil, fmt.Errorf("decimal default %q", c.DefaultValue)
		}
		return strings.TrimSpace(c.DefaultValue), nil
	default:
		return c.DefaultValue, nil
	}
}

// applyFormulas 按依赖顺序重算每个公式列，
// 并覆盖客户端为计算字段提供的任何值。
func (s *Service) applyFormulas(table *domain.ResourceTable, data map[string]any, collections map[string][]map[string]any) error {
	formulas := make(map[string]string)
	columns := make(map[string]domain.ColumnMapping, len(table.Columns))
	for _, c := range table.Columns {
		columns[c.FieldLogicalID] = c
		if c.Formula == "" {
			continue
		}
		formulas[c.FieldLogicalID] = c.Formula
		delete(data, c.FieldLogicalID)
	}
	if len(formulas) == 0 {
		return nil
	}

	order, err := formula.Plan(formulas)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidFormula, err)
	}

	fields := make([]metadata.Field, 0, len(table.Columns))
	for _, c := range table.Columns {
		fields = append(fields, metadata.Field{LogicalID: c.FieldLogicalID, FieldType: metadata.FieldType(c.FieldType), Formula: c.Formula})
	}

	for _, logicalID := range order {
		value, err := s.evaluateColumnFormula(columns[logicalID], fields, data, collections)
		if err != nil {
			return fmt.Errorf("formula %q: %w", logicalID, err)
		}
		data[logicalID] = value
	}
	return nil
}

func (s *Service) evaluateColumnFormula(col domain.ColumnMapping, fields []metadata.Field, data map[string]any, collections map[string][]map[string]any) (any, error) {
	node, err := formula.NewParser(col.Formula).Parse()
	if err != nil {
		return nil, fmt.Errorf("%w: parse: %w", ErrInvalidFormula, err)
	}
	if err := validateFormulaFields(node, fields, collections); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidFormula, err)
	}
	ctxMap := make(formula.MapContext, len(data))
	for k, v := range data {
		if _, isCollection := collections[k]; isCollection {
			continue
		}
		ctxMap[k] = toFormulaValue(v)
	}
	return formula.NewEvaluator().Eval(node, documentContext{values: ctxMap, collections: collections})
}

func toFormulaValue(v any) any {
	switch x := v.(type) {
	case int:
		return formula.IntValue(x)
	case int8:
		return formula.IntValue(x)
	case int16:
		return formula.IntValue(x)
	case int32:
		return formula.IntValue(x)
	case int64:
		return formula.IntValue(x)
	case uint:
		return formula.IntValue(x)
	case uint8:
		return formula.IntValue(x)
	case uint16:
		return formula.IntValue(x)
	case uint32:
		return formula.IntValue(x)
	case uint64:
		return formula.IntValue(x)
	case float32:
		d, _ := decimal.FromString(strconv.FormatFloat(float64(x), 'f', -1, 32))
		return formula.DecimalValue(d)
	case float64:
		d, _ := decimal.FromString(strconv.FormatFloat(x, 'f', -1, 64))
		return formula.DecimalValue(d)
	case json.Number:
		d, err := decimal.FromString(x.String())
		if err != nil {
			return formula.Null
		}
		return formula.DecimalValue(d)
	case string:
		return formula.StringValue(x)
	case bool:
		return formula.BoolValue(x)
	case nil:
		return formula.Null
	default:
		return v
	}
}

// Get 按 ID 检索记录，并附带其存活的子集合。
func (s *Service) Get(ctx context.Context, table *domain.ResourceTable, id string) (*domain.Record, error) {
	rec, err := s.records.GetByID(ctx, table.TableName, id)
	if err != nil {
		if errors.Is(err, domain.ErrRecordNotFound) || rec == nil {
			return nil, ErrRecordNotFound
		}
		return nil, fmt.Errorf("get record: %w", err)
	}
	if rec == nil {
		return nil, ErrRecordNotFound
	}
	if err := s.requireVisible(ctx, table, rec, "document.read", domain.PrincipalFromContext(ctx)); err != nil {
		return nil, err
	}
	if err := s.attachChildren(ctx, table, rec); err != nil {
		return nil, err
	}
	s.sanitizeRecord(ctx, table, rec)
	return rec, nil
}

// Update 更新草稿记录。以关系为键的数组会整体替换该关系的
// 子行：带 id 的行被更新，不带 id 的行
// 被新建，请求负载中缺失的存活行被软删除。被省略的
// 关系保留其子行。主表及所有子行变更在同一个
// 事务中提交。
func (s *Service) Update(ctx context.Context, table *domain.ResourceTable, input domain.UpdateInput) (*domain.Record, error) {
	if err := s.checkFieldWrites(ctx, table, input.Data); err != nil {
		return nil, err
	}
	rec, err := s.records.GetByID(ctx, table.TableName, input.ID)
	if err != nil {
		if errors.Is(err, domain.ErrRecordNotFound) {
			return nil, ErrRecordNotFound
		}
		return nil, fmt.Errorf("get record: %w", err)
	}
	if rec == nil {
		return nil, ErrRecordNotFound
	}
	if rec.IsArchived() {
		return nil, ErrArchived
	}
	if err := s.requireVisible(ctx, table, rec, "document.update", input.Actor); err != nil {
		return nil, err
	}
	if rec.DocStatus != domain.DocStatusDraft {
		return nil, fmt.Errorf("%w: only draft documents can be edited", ErrInvalidState)
	}
	if input.Version != 0 && rec.Version != input.Version {
		return nil, fmt.Errorf("%w: expected %d, got %d", ErrVersionConflict, rec.Version, input.Version)
	}

	now := s.now().UTC()
	scalars, children, err := splitRelations(table, input.Data)
	if err != nil {
		return nil, err
	}
	if len(children) > 0 && rec.DocStatus != domain.DocStatusDraft {
		return nil, fmt.Errorf("%w: children can only change on drafts", ErrInvalidState)
	}

	existing := make(map[string][]domain.Record, len(table.Relations))
	collections := make(map[string][]map[string]any, len(table.Relations))
	syncs := make(map[string]*childSync, len(children))
	for _, rel := range table.Relations {
		rows, err := s.records.ListByOwner(ctx, rel.ChildTableName, rel.OwnerField, rec.ID)
		if err != nil {
			return nil, fmt.Errorf("load children of %q: %w", rel.Name, err)
		}
		existing[rel.Name] = rows
		collections[rel.Name] = existingRowsData(rows)
		if payload, ok := children[rel.Name]; ok {
			sync, rows, err := s.prepareChildSync(ctx, table, rel, rec.ID, input.Actor, now, payload, rows)
			if err != nil {
				return nil, err
			}
			syncs[rel.Name] = sync
			collections[rel.Name] = rows
		}
	}

	data, err := s.prepareData(ctx, table, scalars, rec.Data, &prepareOptions{collections: collections})
	if err != nil {
		return nil, err
	}
	before := make(map[string]any, len(rec.Data))
	for k, v := range rec.Data {
		before[k] = v
	}
	rec.Data = data
	rec.Version = rec.Version + 1
	rec.UpdatedAt = now
	rec.UpdatedBy = input.Actor
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.records.Update(ctx, table.TableName, rec); err != nil {
			err = wrapRecordWriteError(err)
			return mapRecordError(err)
		}
		for _, sync := range syncs {
			if err := s.applyChildSync(ctx, sync, input.Actor, now); err != nil {
				return err
			}
		}
		if err := s.refreshParentAggregates(ctx, table, rec.Data, now, input.Actor); err != nil {
			return err
		}
		s.sanitizeRecord(ctx, table, rec)
		auditBefore := s.sanitizedCopy(ctx, table, before)
		return s.writeAudit(ctx, input.Actor, "document.update", table.ResourceID, rec.ID, auditBefore, auditDataWithCounts(rec.Data, nil))
	}); err != nil {
		return nil, err
	}
	if err := s.attachChildren(ctx, table, rec); err != nil {
		return nil, err
	}
	s.sanitizeRecord(ctx, table, rec)
	s.indexRecord(ctx, table, rec)
	return rec, nil
}

// Submit 将草稿文档转为已提交状态。已提交文档不可变。
func (s *Service) Submit(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) (*domain.Record, error) {
	return s.transition(ctx, table, id, version, actor, "document.submit", domain.DocStatusDraft, domain.DocStatusSubmitted)
}

// Cancel 将已提交文档转为已取消状态。取消是最终状态。
func (s *Service) Cancel(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) (*domain.Record, error) {
	return s.transition(ctx, table, id, version, actor, "document.cancel", domain.DocStatusSubmitted, domain.DocStatusCancelled)
}

func (s *Service) transition(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor, event string, from, to int) (*domain.Record, error) {
	rec, expected, err := s.loadForLifecycle(ctx, table, id, version)
	if err != nil {
		return nil, err
	}
	if rec.IsArchived() {
		return nil, ErrArchived
	}
	if err := s.requireVisible(ctx, table, rec, "document.update", actor); err != nil {
		return nil, err
	}
	if rec.DocStatus != from {
		return nil, fmt.Errorf("%w: current status %d", ErrInvalidState, rec.DocStatus)
	}
	now := s.now().UTC()
	if err := s.mutateLifecycle(ctx, table.ResourceID, id, actor, event,
		map[string]any{"docstatus": from}, map[string]any{"docstatus": to},
		func(ctx context.Context) error {
			return s.records.SetDocStatus(ctx, table.TableName, id, from, to, expected, actor, now)
		}); err != nil {
		return nil, err
	}
	rec.DocStatus = to
	rec.Version++
	rec.UpdatedAt = now
	rec.UpdatedBy = actor
	s.sanitizeRecord(ctx, table, rec)
	return rec, nil
}

// Archive 归档已提交或已取消的文档，使其变为只读。
func (s *Service) Archive(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) (*domain.Record, error) {
	rec, expected, err := s.loadForLifecycle(ctx, table, id, version)
	if err != nil {
		return nil, err
	}
	if rec.IsArchived() {
		return nil, ErrArchived
	}
	if err := s.requireVisible(ctx, table, rec, "document.update", actor); err != nil {
		return nil, err
	}
	if rec.DocStatus == domain.DocStatusDraft {
		return nil, fmt.Errorf("%w: draft documents cannot be archived", ErrInvalidState)
	}
	return s.setArchived(ctx, table, rec, true, expected, actor, "document.archive")
}

// Unarchive 将已归档文档恢复为正常的读写规则。
func (s *Service) Unarchive(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) (*domain.Record, error) {
	rec, expected, err := s.loadForLifecycle(ctx, table, id, version)
	if err != nil {
		return nil, err
	}
	if !rec.IsArchived() {
		return nil, fmt.Errorf("%w: document is not archived", ErrInvalidState)
	}
	if err := s.requireVisible(ctx, table, rec, "document.update", actor); err != nil {
		return nil, err
	}
	return s.setArchived(ctx, table, rec, false, expected, actor, "document.unarchive")
}

// Restore 恢复一条已软删除的记录。恢复需要操作者身份用于审计，
// 可选 version 提供乐观锁（0 表示按当前版本恢复）。
func (s *Service) Restore(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) (*domain.Record, error) {
	if strings.TrimSpace(actor) == "" {
		return nil, ErrActorRequired
	}
	rec, err := s.records.GetIncludingDeleted(ctx, table.TableName, id)
	if err != nil {
		return nil, err
	}
	if !rec.IsDeleted() {
		return nil, fmt.Errorf("%w: document is not deleted", ErrInvalidState)
	}
	if err := s.requireVisible(ctx, table, rec, "document.restore", actor); err != nil {
		return nil, err
	}
	if version != 0 && rec.Version != version {
		return nil, fmt.Errorf("%w: expected %d, got %d", ErrVersionConflict, rec.Version, version)
	}
	expected := rec.Version
	now := s.now().UTC()
	if err := s.mutateLifecycle(ctx, table.ResourceID, id, actor, "document.restore",
		map[string]any{"docStatus": rec.DocStatus, "deletedAt": rec.DeletedAt},
		map[string]any{"docStatus": rec.DocStatus},
		func(ctx context.Context) error {
			if err := wrapRecordWriteError(s.records.Restore(ctx, table.TableName, id, expected, actor, now)); err != nil {
				return err
			}
			if s.lifecycle != nil {
				return s.lifecycle.RestoreDocument(ctx, id, actor)
			}
			return nil
		}); err != nil {
		return nil, err
	}
	restored, err := s.Get(ctx, table, id)
	if err != nil {
		return nil, fmt.Errorf("reload restored record: %w", err)
	}
	s.indexRecord(ctx, table, restored)
	return restored, nil
}

// loadForLifecycle 加载存活记录并校验可选的预期
// 版本，返回用于守护 UPDATE 的版本号。
func (s *Service) loadForLifecycle(ctx context.Context, table *domain.ResourceTable, id string, version int64) (*domain.Record, int64, error) {
	rec, err := s.Get(ctx, table, id)
	if err != nil {
		return nil, 0, err
	}
	if version != 0 && rec.Version != version {
		return nil, 0, fmt.Errorf("%w: expected %d, got %d", ErrVersionConflict, rec.Version, version)
	}
	expected := rec.Version
	if version != 0 {
		expected = version
	}
	return rec, expected, nil
}

func (s *Service) setArchived(ctx context.Context, table *domain.ResourceTable, rec *domain.Record, archived bool, expected int64, actor, event string) (*domain.Record, error) {
	now := s.now().UTC()
	if err := s.mutateLifecycle(ctx, table.ResourceID, rec.ID, actor, event,
		map[string]any{"archived": rec.IsArchived()}, map[string]any{"archived": archived},
		func(ctx context.Context) error {
			return s.records.SetArchived(ctx, table.TableName, rec.ID, archived, expected, actor, now)
		}); err != nil {
		return nil, err
	}
	if archived {
		rec.ArchivedAt = &now
	} else {
		rec.ArchivedAt = nil
	}
	rec.Version++
	rec.UpdatedAt = now
	rec.UpdatedBy = actor
	s.sanitizeRecord(ctx, table, rec)
	if archived {
		s.removeIndex(ctx, rec.ResourceID, rec.ID)
	} else {
		s.indexRecord(ctx, table, rec)
	}
	return rec, nil
}

// Delete 软删除草稿或已取消且未归档的文档。已提交
// 文档必须先取消；已归档文档必须先取消归档。
func (s *Service) Delete(ctx context.Context, table *domain.ResourceTable, id, actor string) error {
	rec, err := s.Get(ctx, table, id)
	if err != nil {
		return err
	}
	if rec.IsArchived() {
		return ErrArchived
	}
	if err := s.requireVisible(ctx, table, rec, "document.delete", actor); err != nil {
		return err
	}
	if rec.DocStatus == domain.DocStatusSubmitted {
		return fmt.Errorf("%w: submitted documents must be cancelled before deletion", ErrInvalidState)
	}
	for _, rel := range table.Relations {
		rows, err := s.records.ListByOwner(ctx, rel.ChildTableName, rel.OwnerField, id)
		if err != nil {
			return fmt.Errorf("load children of %q: %w", rel.Name, err)
		}
		if len(rows) > 0 {
			return fmt.Errorf("%w: relation %q has %d live rows", ErrHasChildren, rel.Name, len(rows))
		}
	}
	refs, err := s.schema.ListReferencesTo(ctx, table.ResourceID)
	if err != nil {
		return fmt.Errorf("list references: %w", err)
	}
	for _, ref := range refs {
		exists, err := s.records.ExistsReference(ctx, ref.TableName, ref.ColumnLogicalID, id)
		if err != nil {
			return fmt.Errorf("check reference: %w", err)
		}
		if exists {
			return fmt.Errorf("%w: table %q column %q", ErrReferenced, ref.TableName, ref.ColumnLogicalID)
		}
	}
	now := s.now().UTC()
	if err := s.mutateLifecycle(ctx, table.ResourceID, id, actor, "document.delete",
		map[string]any{"docstatus": rec.DocStatus}, nil,
		func(ctx context.Context) error {
			if err := s.records.SoftDelete(ctx, table.TableName, id, actor, now); err != nil {
				return err
			}
			if err := s.refreshParentAggregates(ctx, table, rec.Data, now, actor); err != nil {
				return err
			}
			if s.lifecycle != nil {
				return s.lifecycle.DisposeDocument(ctx, id, actor, "document deleted")
			}
			return nil
		}); err != nil {
		return err
	}
	rec.DeletedAt = &now
	s.removeIndex(ctx, rec.ResourceID, rec.ID)
	return nil
}

func (s *Service) indexRecord(ctx context.Context, table *domain.ResourceTable, rec *domain.Record) {
	if s.indexer != nil {
		_ = s.indexer.IndexDocument(ctx, table, rec)
	}
}

func (s *Service) removeIndex(ctx context.Context, resourceID, documentID string) {
	if s.indexer != nil {
		_ = s.indexer.RemoveDocument(ctx, resourceID, documentID)
	}
}

// refreshParentAggregates 在明细行变更后重算所有以本表为
// 明细的主表聚合公式。与明细变更处于同一事务；派生字段
// 无变化时不写库，避免无意义的版本递增。
func (s *Service) refreshParentAggregates(ctx context.Context, childTable *domain.ResourceTable, childData map[string]any, now time.Time, actor string) error {
	if len(childData) == 0 {
		return nil
	}
	parents, err := s.schema.ListParentTables(ctx, childTable.TableName)
	if err != nil {
		return fmt.Errorf("list parent tables: %w", err)
	}
	for i := range parents {
		parent := &parents[i]
		rel, ok := childRelation(parent, childTable.TableName)
		if !ok {
			continue
		}
		ownerID, _ := childData[rel.OwnerField].(string)
		if strings.TrimSpace(ownerID) == "" {
			continue
		}
		parentRec, err := s.records.GetByID(ctx, parent.TableName, ownerID)
		if err != nil {
			if errors.Is(err, domain.ErrRecordNotFound) {
				continue
			}
			return fmt.Errorf("load parent record: %w", err)
		}
		if parentRec == nil {
			continue
		}
		rows, err := s.records.ListByOwner(ctx, rel.ChildTableName, rel.OwnerField, ownerID)
		if err != nil {
			return fmt.Errorf("list child rows: %w", err)
		}
		data := make(map[string]any, len(parentRec.Data))
		for k, v := range parentRec.Data {
			data[k] = v
		}
		if err := s.applyFormulas(parent, data, map[string][]map[string]any{rel.Name: existingRowsData(rows)}); err != nil {
			return err
		}
		if !formulaFieldsChanged(parent, parentRec.Data, data) {
			continue
		}
		parentRec.Data = data
		parentRec.Version++
		parentRec.UpdatedAt = now
		parentRec.UpdatedBy = actor
		if err := s.records.Update(ctx, parent.TableName, parentRec); err != nil {
			return mapRecordError(err)
		}
	}
	return nil
}

// childRelation 返回主表中指向给定明细表的绑定。
func childRelation(parent *domain.ResourceTable, childTableName string) (domain.TableRelation, bool) {
	for _, rel := range parent.Relations {
		if rel.ChildTableName == childTableName {
			return rel, true
		}
	}
	return domain.TableRelation{}, false
}

// formulaFieldsChanged 报告公式字段是否发生变化。
func formulaFieldsChanged(table *domain.ResourceTable, before, after map[string]any) bool {
	for _, col := range table.Columns {
		if col.Formula == "" {
			continue
		}
		if !reflect.DeepEqual(before[col.FieldLogicalID], after[col.FieldLogicalID]) {
			return true
		}
	}
	return false
}

// List 返回一页记录及匹配总数。分页、排序与过滤参数在服务层
// 校验，仓储只执行已白名单化的查询。
func (s *Service) List(ctx context.Context, table *domain.ResourceTable, query domain.ListQuery) (*domain.ListResult, error) {
	if err := s.checkFieldReads(ctx, table, queryFilterKeys(query.Filters)...); err != nil {
		return nil, err
	}
	opts, err := normaliseListQuery(table, query)
	if err != nil {
		return nil, err
	}
	if err := s.applyScope(ctx, table, "document.read", domain.PrincipalFromContext(ctx), &opts.OrgUnitIDs, &opts.SelfPrincipal); err != nil {
		return nil, err
	}
	items, total, err := s.records.List(ctx, table.TableName, opts)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []domain.Record{}
	}
	result := &domain.ListResult{Items: items, Total: total}
	s.sanitizeList(ctx, table, result)
	return result, nil
}

// Aggregate 执行受控聚合。聚合函数、字段类型、分组字段和过滤字段
// 都按发布快照白名单校验，SQL 只拼接白名单列名，值和过滤键参数化。
func (s *Service) Aggregate(ctx context.Context, table *domain.ResourceTable, query domain.AggregateQuery) (*domain.AggregateResult, error) {
	reads := append(queryFilterKeys(query.Filters), query.Field, query.GroupBy)
	if err := s.checkFieldReads(ctx, table, reads...); err != nil {
		return nil, err
	}
	opts, err := normaliseAggregateQuery(table, query)
	if err != nil {
		return nil, err
	}
	if err := s.applyScope(ctx, table, "document.read", domain.PrincipalFromContext(ctx), &opts.OrgUnitIDs, &opts.SelfPrincipal); err != nil {
		return nil, err
	}
	rows, err := s.records.Aggregate(ctx, table.TableName, opts)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []domain.AggregateRow{}
	}
	const aggregateRowLimit = 1000
	return &domain.AggregateResult{
		Agg:       opts.Agg,
		Field:     query.Field,
		Rows:      rows,
		Truncated: len(rows) >= aggregateRowLimit,
	}, nil
}

// normaliseAggregateQuery 校验聚合请求并映射为物理列。
func normaliseAggregateQuery(table *domain.ResourceTable, query domain.AggregateQuery) (domain.AggregateOptions, error) {
	agg := strings.ToLower(strings.TrimSpace(query.Agg))
	field := strings.TrimSpace(query.Field)
	groupBy := strings.TrimSpace(query.GroupBy)
	if agg != "count" && agg != "sum" && agg != "avg" && agg != "min" && agg != "max" {
		return domain.AggregateOptions{}, fmt.Errorf("%w: agg must be count, sum, avg, min or max", ErrInvalidQuery)
	}
	if agg != "count" && field == "" {
		return domain.AggregateOptions{}, fmt.Errorf("%w: field is required for %s", ErrInvalidQuery, agg)
	}

	byLogicalID := make(map[string]domain.ColumnMapping, len(table.Columns))
	for i := range table.Columns {
		byLogicalID[table.Columns[i].FieldLogicalID] = table.Columns[i]
	}
	opts := domain.AggregateOptions{Agg: agg, Deleted: query.Deleted, Status: query.Status}
	if field != "" {
		column, ok := byLogicalID[field]
		if !ok {
			return domain.AggregateOptions{}, fmt.Errorf("%w: %s", ErrUnknownField, field)
		}
		if agg != "count" && column.FieldType != string(metadata.FieldTypeInteger) && column.FieldType != string(metadata.FieldTypeDecimal) {
			return domain.AggregateOptions{}, fmt.Errorf("%w: field %q must be integer or decimal", ErrInvalidQuery, field)
		}
		opts.Column = column.ColumnName
	}
	if groupBy != "" {
		column, ok := byLogicalID[groupBy]
		if !ok {
			return domain.AggregateOptions{}, fmt.Errorf("%w: %s", ErrUnknownField, groupBy)
		}
		opts.GroupBy = column.ColumnName
	}

	switch query.Deleted {
	case "", "exclude", "include", "only":
		opts.Deleted = strings.TrimSpace(query.Deleted)
	default:
		return domain.AggregateOptions{}, fmt.Errorf("%w: deleted must be exclude, include or only", ErrInvalidQuery)
	}
	if query.Status != nil {
		if *query.Status < domain.DocStatusDraft || *query.Status > domain.DocStatusCancelled {
			return domain.AggregateOptions{}, fmt.Errorf("%w: status must be 0, 1 or 2", ErrInvalidQuery)
		}
		status := *query.Status
		opts.Status = &status
	}
	for name, value := range query.Filters {
		column, ok := byLogicalID[name]
		if !ok {
			return domain.AggregateOptions{}, fmt.Errorf("%w: %s", ErrUnknownField, name)
		}
		opts.Filters = append(opts.Filters, domain.ListFilter{Column: column.ColumnName, Value: value})
	}
	sort.Slice(opts.Filters, func(i, j int) bool {
		return opts.Filters[i].Column < opts.Filters[j].Column
	})
	return opts, nil
}

// normaliseListQuery 把原始参数校验并转换为仓储可执行的形式。
func normaliseListQuery(table *domain.ResourceTable, query domain.ListQuery) (domain.ListOptions, error) {
	opts := domain.ListOptions{Offset: query.Offset}
	switch {
	case query.Limit <= 0:
		opts.Limit = DefaultListLimit
	case query.Limit > MaxListLimit:
		opts.Limit = MaxListLimit
	default:
		opts.Limit = query.Limit
	}
	if query.Offset < 0 {
		return opts, fmt.Errorf("%w: offset must not be negative", ErrInvalidQuery)
	}

	sortKey := strings.TrimSpace(query.Sort)
	if sortKey == "" {
		sortKey = "-created_at"
	}
	if strings.HasPrefix(sortKey, "-") {
		opts.Desc = true
		sortKey = sortKey[1:]
	}
	column, ok := listSortColumns[sortKey]
	if !ok {
		return opts, fmt.Errorf("%w: unsupported sort field %q", ErrInvalidQuery, sortKey)
	}
	opts.Sort = column

	switch query.Deleted {
	case "", "exclude":
		opts.Deleted = ""
	case "include", "only":
		opts.Deleted = query.Deleted
	default:
		return opts, fmt.Errorf("%w: deleted must be exclude, include or only", ErrInvalidQuery)
	}

	if query.Status != nil {
		if *query.Status < domain.DocStatusDraft || *query.Status > domain.DocStatusCancelled {
			return opts, fmt.Errorf("%w: status must be 0, 1 or 2", ErrInvalidQuery)
		}
		status := *query.Status
		opts.Status = &status
	}

	if len(query.Filters) > 0 {
		byLogicalID := make(map[string]string, len(table.Columns))
		for i := range table.Columns {
			byLogicalID[table.Columns[i].FieldLogicalID] = table.Columns[i].ColumnName
		}
		for field, value := range query.Filters {
			column, ok := byLogicalID[field]
			if !ok {
				return opts, fmt.Errorf("%w: %s", ErrUnknownField, field)
			}
			opts.Filters = append(opts.Filters, domain.ListFilter{Column: column, Value: value})
		}
		sort.Slice(opts.Filters, func(i, j int) bool {
			return opts.Filters[i].Column < opts.Filters[j].Column
		})
	}
	return opts, nil
}

// Batch 对至多 MaxBatchSize 个文档应用一个生命周期动作。每个条目
// 独立处理并单独报告；没有单个事务
// 跨越整个批次。
func (s *Service) Batch(ctx context.Context, table *domain.ResourceTable, action string, items []domain.BatchItem, actor string) ([]domain.BatchResult, error) {
	if len(items) == 0 || len(items) > MaxBatchSize {
		return nil, fmt.Errorf("%w: expected 1-%d items, got %d", ErrBatchTooLarge, MaxBatchSize, len(items))
	}
	action = strings.ToLower(strings.TrimSpace(action))
	run, ok := s.batchActions()[action]
	if !ok {
		return nil, fmt.Errorf("%w: unknown batch action %q", ErrInvalidBatchAction, action)
	}
	// 批量操作先做一次范围预检：任一条目越权时整批拒绝，
	// 避免出现部分成功、部分越权的混合结果（ADR-019/021 的批量语义）。
	// 预检与逐条执行的授权判定按同一请求缓存复用。
	ctx = withAccessCache(ctx)
	if err := s.preflightBatch(ctx, table, action, items, actor); err != nil {
		return nil, err
	}
	results := make([]domain.BatchResult, 0, len(items))
	for _, item := range items {
		err := run(ctx, table, item.ID, item.Version, actor)
		res := domain.BatchResult{ID: item.ID, OK: err == nil}
		if err != nil {
			res.Error = err.Error()
		}
		results = append(results, res)
	}
	return results, nil
}

// batchActions 以注册表形式声明批量动作，保持逐条独立事务、
// 结果顺序与单项错误语义。
func (s *Service) batchActions() map[string]func(context.Context, *domain.ResourceTable, string, int64, string) error {
	return map[string]func(context.Context, *domain.ResourceTable, string, int64, string) error{
		"submit": func(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) error {
			_, err := s.Submit(ctx, table, id, version, actor)
			return err
		},
		"cancel": func(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) error {
			_, err := s.Cancel(ctx, table, id, version, actor)
			return err
		},
		"archive": func(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) error {
			_, err := s.Archive(ctx, table, id, version, actor)
			return err
		},
		"unarchive": func(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) error {
			_, err := s.Unarchive(ctx, table, id, version, actor)
			return err
		},
		"delete": func(ctx context.Context, table *domain.ResourceTable, id string, _ int64, actor string) error {
			return s.Delete(ctx, table, id, actor)
		},
	}
}

// mutateLifecycle 是生命周期写操作的唯一流程：在同一事务内
// 执行状态迁移并与审计同事务提交，最后统一做错误分类。
func (s *Service) mutateLifecycle(ctx context.Context, resourceID, targetID, actor, event string, before, after map[string]any, mutate func(context.Context) error) error {
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := mutate(ctx); err != nil {
			return err
		}
		return s.writeAudit(ctx, actor, event, resourceID, targetID, before, after)
	}); err != nil {
		return mapRecordError(err)
	}
	return nil
}

func (s *Service) runInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTxOn(ctx, s.records, fn)
}

// writeAudit 在调用方的事务内记录一次管理动作；审计失败返回
// 错误并回滚业务变更（ADR-031 的 fail-closed 语义）。
func (s *Service) writeAudit(ctx context.Context, principalID, action, resourceID, targetID string, before, after map[string]any) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Write(ctx, audit.Record{
		Timestamp:    s.now().UTC(),
		PrincipalID:  principalID,
		Action:       action,
		ResourceKind: audit.ResourceKindDocument,
		ResourceID:   resourceID,
		Effect:       audit.EffectAllow,
		Before:       before,
		After:        after,
		Message:      targetID,
	})
}

func mapRecordError(err error) error {
	switch {
	case errors.Is(err, domain.ErrRecordNotFound):
		return ErrRecordNotFound
	case errors.Is(err, domain.ErrVersionConflict):
		return ErrVersionConflict
	case errors.Is(err, domain.ErrArchived):
		return ErrArchived
	case errors.Is(err, domain.ErrDuplicateValue):
		return ErrDuplicateValue
	case errors.Is(err, domain.ErrInvalidState):
		return ErrInvalidState
	default:
		return fmt.Errorf("document mutation: %w", err)
	}
}

// EvaluateFormula 针对一条记录求值公式表达式。
func (s *Service) EvaluateFormula(ctx context.Context, table *domain.ResourceTable, fields []metadata.Field, expr string, rec *domain.Record) (any, error) {
	node, err := formula.NewParser(expr).Parse()
	if err != nil {
		return nil, fmt.Errorf("parse formula: %w", err)
	}
	if err := validateFormulaFields(node, fields, nil); err != nil {
		return nil, fmt.Errorf("validate formula: %w", err)
	}
	ctxMap := formula.MapContext{}
	for k, v := range rec.Data {
		ctxMap[k] = toFormulaValue(v)
	}
	return formula.NewEvaluator().Eval(node, ctxMap)
}

func validateFormulaFields(node formula.Node, fields []metadata.Field, collections map[string][]map[string]any) error {
	refs := formula.CollectFieldRefs(node)
	allowed := make(map[string]bool)
	for _, f := range fields {
		allowed[f.LogicalID] = true
	}
	for name := range collections {
		allowed[name] = true
	}
	for _, ref := range refs {
		if !allowed[ref] {
			return fmt.Errorf("unknown field %q", ref)
		}
	}
	return nil
}

// wrapRecordWriteError 把仓储层的唯一约束冲突转换为应用层错误。
func wrapRecordWriteError(err error) error {
	if errors.Is(err, domain.ErrDuplicateValue) {
		return fmt.Errorf("%w: %v", ErrDuplicateValue, err)
	}
	return err
}
