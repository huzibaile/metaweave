package document

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	domain "metaweave/internal/domain/document"
	"metaweave/internal/domain/formula"
	"metaweave/internal/domain/metadata"
	"metaweave/internal/platform/decimal"
	"metaweave/internal/platform/id"
)

// Common errors.
var (
	ErrUnknownField    = errors.New("unknown field")
	ErrRequiredField   = errors.New("required field missing")
	ErrRecordNotFound  = errors.New("record not found")
	ErrVersionConflict = errors.New("version conflict")
	ErrInvalidFormula  = errors.New("invalid formula")
)

// Service handles business document CRUD.
type Service struct {
	schema  domain.SchemaRepository
	records domain.RecordRepository
}

// NewService returns a new document service.
func NewService(schema domain.SchemaRepository, records domain.RecordRepository) *Service {
	return &Service{schema: schema, records: records}
}

// Create creates a business record.
func (s *Service) Create(ctx context.Context, table *domain.ResourceTable, input domain.CreateInput) (*domain.Record, error) {
	data, err := s.prepareData(ctx, table, input.Data, nil)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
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
			if _, ok := data[c.FieldLogicalID]; !ok {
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
		return nil, fmt.Errorf("%w: parse: %v", ErrInvalidFormula, err)
	}
	if err := validateFormulaFields(node, fields); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidFormula, err)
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
		if errors.Is(err, domain.ErrRecordNotFound) || rec == nil {
			return nil, ErrRecordNotFound
		}
		return nil, fmt.Errorf("get record: %w", err)
	}
	if rec == nil {
		return nil, ErrRecordNotFound
	}
	if input.Version != 0 && rec.Version != input.Version {
		return nil, fmt.Errorf("%w: expected %d, got %d", ErrVersionConflict, rec.Version, input.Version)
	}
	data, err := s.prepareData(ctx, table, input.Data, rec.Data)
	if err != nil {
		return nil, err
	}
	rec.Data = data
	rec.Version = rec.Version + 1
	rec.UpdatedAt = time.Now().UTC()
	rec.UpdatedBy = input.Actor
	if err := s.records.Update(ctx, table.TableName, rec); err != nil {
		if errors.Is(err, domain.ErrVersionConflict) {
			return nil, ErrVersionConflict
		}
		return nil, fmt.Errorf("update record: %w", err)
	}
	return rec, nil
}

// Delete removes a record.
func (s *Service) Delete(ctx context.Context, table *domain.ResourceTable, id string) error {
	if err := s.records.Delete(ctx, table.TableName, id); err != nil {
		return fmt.Errorf("delete record: %w", err)
	}
	return nil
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
