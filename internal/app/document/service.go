package document

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"metaweave/internal/domain/audit"
	domain "metaweave/internal/domain/document"
	"metaweave/internal/domain/formula"
	"metaweave/internal/domain/metadata"
	"metaweave/internal/platform/dbtx"
	"metaweave/internal/platform/decimal"
	"metaweave/internal/platform/id"
)

// Common errors.
var (
	ErrUnknownField       = errors.New("unknown field")
	ErrRequiredField      = errors.New("required field missing")
	ErrRecordNotFound     = errors.New("record not found")
	ErrVersionConflict    = errors.New("version conflict")
	ErrInvalidFormula     = errors.New("invalid formula")
	ErrInvalidState       = errors.New("document state does not allow this operation")
	ErrArchived           = errors.New("document is archived")
	ErrBatchTooLarge      = errors.New("batch size exceeds limit")
	ErrInvalidBatchAction = errors.New("invalid batch action")
)

// MaxBatchSize bounds a single batch request.
const MaxBatchSize = 50

// AuditWriter records audit events.
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// Service handles business document CRUD and lifecycle.
type Service struct {
	schema  domain.SchemaRepository
	records domain.RecordRepository
	audit   AuditWriter
	now     func() time.Time
}

// NewService returns a new document service. The optional audit writer records
// lifecycle transitions.
func NewService(schema domain.SchemaRepository, records domain.RecordRepository, auditWriter ...AuditWriter) *Service {
	s := &Service{schema: schema, records: records, now: time.Now}
	if len(auditWriter) > 0 {
		s.audit = auditWriter[0]
	}
	return s
}

// Create creates a business record.
func (s *Service) Create(ctx context.Context, table *domain.ResourceTable, input domain.CreateInput) (*domain.Record, error) {
	data, err := s.prepareData(ctx, table, input.Data, nil)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	rec := &domain.Record{
		ID:         id.New(),
		ResourceID: table.ResourceID,
		Data:       data,
		Version:    1,
		CreatedAt:  now,
		UpdatedAt:  now,
		CreatedBy:  input.Actor,
		UpdatedBy:  input.Actor,
	}
	if err := s.records.Create(ctx, table.TableName, rec); err != nil {
		return nil, fmt.Errorf("create record: %w", err)
	}
	s.writeAudit(ctx, input.Actor, "document.create", table.ResourceID, rec.ID, nil, rec.Data)
	return rec, nil
}

func (s *Service) prepareData(ctx context.Context, table *domain.ResourceTable, input map[string]any, existing map[string]any) (map[string]any, error) {
	allowed := make(map[string]domain.ColumnMapping, len(table.Columns))
	for _, c := range table.Columns {
		allowed[c.FieldLogicalID] = c
	}
	for k := range input {
		if _, ok := allowed[k]; !ok {
			return nil, fmt.Errorf("%w %q", ErrUnknownField, k)
		}
	}

	// Start from the stored record so a partial update preserves fields the
	// caller did not send, then overlay the submitted values.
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
		if c.Required {
			if v, ok := data[c.FieldLogicalID]; !ok || v == nil {
				return nil, fmt.Errorf("%w %q", ErrRequiredField, c.FieldLogicalID)
			}
		}
	}

	if err := s.applyFormulas(table, data); err != nil {
		return nil, err
	}
	return data, nil
}

// applyFormulas recomputes every formula column in dependency order and
// overwrites any client-supplied value for computed fields.
func (s *Service) applyFormulas(table *domain.ResourceTable, data map[string]any) error {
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
		value, err := s.evaluateColumnFormula(columns[logicalID], fields, data)
		if err != nil {
			return fmt.Errorf("formula %q: %w", logicalID, err)
		}
		data[logicalID] = value
	}
	return nil
}

func (s *Service) evaluateColumnFormula(col domain.ColumnMapping, fields []metadata.Field, data map[string]any) (any, error) {
	node, err := formula.NewParser(col.Formula).Parse()
	if err != nil {
		return nil, fmt.Errorf("%w: parse: %w", ErrInvalidFormula, err)
	}
	if err := validateFormulaFields(node, fields); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidFormula, err)
	}
	ctxMap := make(formula.MapContext, len(data))
	for k, v := range data {
		ctxMap[k] = toFormulaValue(v)
	}
	return formula.NewEvaluator().Eval(node, ctxMap)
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

// Get retrieves a record by ID.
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
	return rec, nil
}

// Update updates a record.
func (s *Service) Update(ctx context.Context, table *domain.ResourceTable, input domain.UpdateInput) (*domain.Record, error) {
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
	if rec.DocStatus != domain.DocStatusDraft {
		return nil, fmt.Errorf("%w: only draft documents can be edited", ErrInvalidState)
	}
	if input.Version != 0 && rec.Version != input.Version {
		return nil, fmt.Errorf("%w: expected %d, got %d", ErrVersionConflict, rec.Version, input.Version)
	}
	data, err := s.prepareData(ctx, table, input.Data, rec.Data)
	if err != nil {
		return nil, err
	}
	before := make(map[string]any, len(rec.Data))
	for k, v := range rec.Data {
		before[k] = v
	}
	rec.Data = data
	rec.Version = rec.Version + 1
	rec.UpdatedAt = s.now().UTC()
	rec.UpdatedBy = input.Actor
	if err := s.records.Update(ctx, table.TableName, rec); err != nil {
		return nil, mapRecordError(err)
	}
	s.writeAudit(ctx, input.Actor, "document.update", table.ResourceID, rec.ID, before, rec.Data)
	return rec, nil
}

// Submit moves a draft document to submitted. Submitted documents are immutable.
func (s *Service) Submit(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) (*domain.Record, error) {
	return s.transition(ctx, table, id, version, actor, "document.submit", domain.DocStatusDraft, domain.DocStatusSubmitted)
}

// Cancel moves a submitted document to cancelled. Cancellation is final.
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
	if rec.DocStatus != from {
		return nil, fmt.Errorf("%w: current status %d", ErrInvalidState, rec.DocStatus)
	}
	now := s.now().UTC()
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.records.SetDocStatus(ctx, table.TableName, id, from, to, expected, actor, now); err != nil {
			return err
		}
		s.writeAudit(ctx, actor, event, table.ResourceID, id,
			map[string]any{"docstatus": from}, map[string]any{"docstatus": to})
		return nil
	}); err != nil {
		return nil, mapRecordError(err)
	}
	rec.DocStatus = to
	rec.Version++
	rec.UpdatedAt = now
	rec.UpdatedBy = actor
	return rec, nil
}

// Archive archives a submitted or cancelled document, making it read-only.
func (s *Service) Archive(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) (*domain.Record, error) {
	rec, expected, err := s.loadForLifecycle(ctx, table, id, version)
	if err != nil {
		return nil, err
	}
	if rec.IsArchived() {
		return nil, ErrArchived
	}
	if rec.DocStatus == domain.DocStatusDraft {
		return nil, fmt.Errorf("%w: draft documents cannot be archived", ErrInvalidState)
	}
	return s.setArchived(ctx, table, rec, true, expected, actor, "document.archive")
}

// Unarchive restores an archived document to normal read/write rules.
func (s *Service) Unarchive(ctx context.Context, table *domain.ResourceTable, id string, version int64, actor string) (*domain.Record, error) {
	rec, expected, err := s.loadForLifecycle(ctx, table, id, version)
	if err != nil {
		return nil, err
	}
	if !rec.IsArchived() {
		return nil, fmt.Errorf("%w: document is not archived", ErrInvalidState)
	}
	return s.setArchived(ctx, table, rec, false, expected, actor, "document.unarchive")
}

// loadForLifecycle loads a live record and validates the optional expected
// version, returning the version to guard the UPDATE with.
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
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.records.SetArchived(ctx, table.TableName, rec.ID, archived, expected, actor, now); err != nil {
			return err
		}
		before := map[string]any{"archived": rec.IsArchived()}
		s.writeAudit(ctx, actor, event, table.ResourceID, rec.ID, before, map[string]any{"archived": archived})
		return nil
	}); err != nil {
		return nil, mapRecordError(err)
	}
	if archived {
		rec.ArchivedAt = &now
	} else {
		rec.ArchivedAt = nil
	}
	rec.Version++
	rec.UpdatedAt = now
	rec.UpdatedBy = actor
	return rec, nil
}

// Delete soft-deletes a draft or cancelled, non-archived document. Submitted
// documents must be cancelled first; archived documents must be unarchived.
func (s *Service) Delete(ctx context.Context, table *domain.ResourceTable, id, actor string) error {
	rec, err := s.Get(ctx, table, id)
	if err != nil {
		return err
	}
	if rec.IsArchived() {
		return ErrArchived
	}
	if rec.DocStatus == domain.DocStatusSubmitted {
		return fmt.Errorf("%w: submitted documents must be cancelled before deletion", ErrInvalidState)
	}
	now := s.now().UTC()
	if err := s.runInTx(ctx, func(ctx context.Context) error {
		if err := s.records.SoftDelete(ctx, table.TableName, id, actor, now); err != nil {
			return err
		}
		s.writeAudit(ctx, actor, "document.delete", table.ResourceID, id,
			map[string]any{"docstatus": rec.DocStatus}, nil)
		return nil
	}); err != nil {
		return mapRecordError(err)
	}
	rec.DeletedAt = &now
	return nil
}

// Batch applies one lifecycle action to up to MaxBatchSize documents. Each item
// is processed independently and reported separately; no single transaction
// spans the batch.
func (s *Service) Batch(ctx context.Context, table *domain.ResourceTable, action string, items []domain.BatchItem, actor string) ([]domain.BatchResult, error) {
	if len(items) == 0 || len(items) > MaxBatchSize {
		return nil, fmt.Errorf("%w: expected 1-%d items, got %d", ErrBatchTooLarge, MaxBatchSize, len(items))
	}
	action = strings.ToLower(strings.TrimSpace(action))
	results := make([]domain.BatchResult, 0, len(items))
	for _, item := range items {
		var err error
		switch action {
		case "submit":
			_, err = s.Submit(ctx, table, item.ID, item.Version, actor)
		case "cancel":
			_, err = s.Cancel(ctx, table, item.ID, item.Version, actor)
		case "archive":
			_, err = s.Archive(ctx, table, item.ID, item.Version, actor)
		case "unarchive":
			_, err = s.Unarchive(ctx, table, item.ID, item.Version, actor)
		case "delete":
			err = s.Delete(ctx, table, item.ID, actor)
		default:
			return nil, fmt.Errorf("%w: unknown batch action %q", ErrInvalidBatchAction, action)
		}
		res := domain.BatchResult{ID: item.ID, OK: err == nil}
		if err != nil {
			res.Error = err.Error()
		}
		results = append(results, res)
	}
	return results, nil
}

func (s *Service) runInTx(ctx context.Context, fn func(context.Context) error) error {
	return dbtx.RunInTxOn(ctx, s.records, fn)
}

// writeAudit records a best-effort management action. Audit failures are
// logged by the audit service and never abort the business operation.
func (s *Service) writeAudit(ctx context.Context, principalID, action, resourceID, targetID string, before, after map[string]any) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Write(ctx, audit.Record{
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
	case errors.Is(err, domain.ErrInvalidState):
		return ErrInvalidState
	default:
		return fmt.Errorf("document mutation: %w", err)
	}
}

// EvaluateFormula evaluates a formula expression against a record.
func (s *Service) EvaluateFormula(ctx context.Context, table *domain.ResourceTable, fields []metadata.Field, expr string, rec *domain.Record) (any, error) {
	node, err := formula.NewParser(expr).Parse()
	if err != nil {
		return nil, fmt.Errorf("parse formula: %w", err)
	}
	if err := validateFormulaFields(node, fields); err != nil {
		return nil, fmt.Errorf("validate formula: %w", err)
	}
	ctxMap := formula.MapContext{}
	for k, v := range rec.Data {
		ctxMap[k] = toFormulaValue(v)
	}
	return formula.NewEvaluator().Eval(node, ctxMap)
}

func validateFormulaFields(node formula.Node, fields []metadata.Field) error {
	refs := formula.CollectFieldRefs(node)
	allowed := make(map[string]bool)
	for _, f := range fields {
		allowed[f.LogicalID] = true
	}
	for _, ref := range refs {
		if !allowed[ref] {
			return fmt.Errorf("unknown field %q", ref)
		}
	}
	return nil
}
