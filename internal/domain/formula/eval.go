package formula

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"metaweave/internal/platform/decimal"
)

// Evaluator evaluates AST nodes against a context.
type Evaluator struct {
	MaxNodes int
	MaxSteps int
	MaxDur   time.Duration
}

// NewEvaluator creates an evaluator with default limits.
func NewEvaluator() *Evaluator {
	return &Evaluator{
		MaxNodes: 256,
		MaxSteps: 1024,
		MaxDur:   100 * time.Millisecond,
	}
}

// Context provides values for field references.
type Context interface {
	Get(name string) (any, bool)
}

// CollectionContext is an optional extension of Context that supplies
// collection rows for the aggregate functions (count/sum/min/max/avg).
type CollectionContext interface {
	Context
	// GetCollection returns the rows of a collection field (a master_detail
	// relation), keyed by the collection name used in the formula.
	GetCollection(name string) ([]map[string]any, bool)
}

// MapContext is a simple context backed by a map.
type MapContext map[string]any

// Get returns a value from the map.
func (m MapContext) Get(name string) (any, bool) {
	v, ok := m[name]
	return v, ok
}

// Eval evaluates a node against a context.
func (e *Evaluator) Eval(node Node, ctx Context) (any, error) {
	if err := e.checkNodeCount(node); err != nil {
		return nil, err
	}
	state := &evalState{ctx: ctx, steps: 0, start: time.Now(), maxSteps: e.MaxSteps, maxDur: e.MaxDur}
	return state.eval(node)
}

func (e *Evaluator) checkNodeCount(node Node) error {
	count := nodeCount(node)
	if e.MaxNodes > 0 && count > e.MaxNodes {
		return fmt.Errorf("formula exceeds maximum node count: %d > %d", count, e.MaxNodes)
	}
	return nil
}

func nodeCount(node Node) int {
	switch n := node.(type) {
	case Literal, FieldRef:
		return 1
	case UnaryOp:
		return 1 + nodeCount(n.Expr)
	case BinaryOp:
		return 1 + nodeCount(n.Left) + nodeCount(n.Right)
	case Call:
		total := 1
		for _, arg := range n.Args {
			total += nodeCount(arg)
		}
		return total
	case Conditional:
		return 1 + nodeCount(n.Cond) + nodeCount(n.Then) + nodeCount(n.Else)
	default:
		return 1
	}
}

type evalState struct {
	ctx      Context
	steps    int
	start    time.Time
	maxSteps int
	maxDur   time.Duration
}

func (s *evalState) eval(node Node) (any, error) {
	s.steps++
	if s.maxSteps > 0 && s.steps > s.maxSteps {
		return nil, fmt.Errorf("formula exceeded maximum execution steps")
	}
	if s.maxDur > 0 && time.Since(s.start) > s.maxDur {
		return nil, fmt.Errorf("formula execution timed out")
	}

	switch n := node.(type) {
	case Literal:
		return n.Value, nil
	case FieldRef:
		v, ok := s.ctx.Get(n.Name)
		if !ok {
			return Null, nil
		}
		return v, nil
	case UnaryOp:
		return s.evalUnary(n)
	case BinaryOp:
		return s.evalBinary(n)
	case Call:
		return s.evalCall(n)
	case Conditional:
		cond, err := s.eval(n.Cond)
		if err != nil {
			return nil, err
		}
		if isTruthy(cond) {
			return s.eval(n.Then)
		}
		return s.eval(n.Else)
	default:
		return nil, fmt.Errorf("unknown node type %T", node)
	}
}

func (s *evalState) evalUnary(n UnaryOp) (any, error) {
	val, err := s.eval(n.Expr)
	if err != nil {
		return nil, err
	}
	switch n.Op {
	case "!":
		return BoolValue(!isTruthy(val)), nil
	case "-":
		return negate(val)
	default:
		return nil, fmt.Errorf("unknown unary operator %q", n.Op)
	}
}

func (s *evalState) evalBinary(n BinaryOp) (any, error) {
	left, err := s.eval(n.Left)
	if err != nil {
		return nil, err
	}

	// Short-circuit boolean operators
	if n.Op == "&&" {
		if !isTruthy(left) {
			return BoolValue(false), nil
		}
		right, err := s.eval(n.Right)
		if err != nil {
			return nil, err
		}
		return BoolValue(isTruthy(right)), nil
	}
	if n.Op == "||" {
		if isTruthy(left) {
			return BoolValue(true), nil
		}
		right, err := s.eval(n.Right)
		if err != nil {
			return nil, err
		}
		return BoolValue(isTruthy(right)), nil
	}

	right, err := s.eval(n.Right)
	if err != nil {
		return nil, err
	}

	switch n.Op {
	case "+":
		return add(left, right)
	case "-":
		return sub(left, right)
	case "*":
		return mul(left, right)
	case "/":
		return div(left, right)
	case "%":
		return mod(left, right)
	case "==":
		return BoolValue(equals(left, right)), nil
	case "!=":
		return BoolValue(!equals(left, right)), nil
	case "<", "<=", ">", ">=":
		return compare(left, right, n.Op)
	default:
		return nil, fmt.Errorf("unknown binary operator %q", n.Op)
	}
}

func (s *evalState) evalCall(n Call) (any, error) {
	switch n.Name {
	case "count", "sum", "min", "max", "avg":
		return s.evalAggregate(n)
	}

	args := make([]any, len(n.Args))
	for i, arg := range n.Args {
		v, err := s.eval(arg)
		if err != nil {
			return nil, err
		}
		args[i] = v
	}
	switch n.Name {
	case "coalesce":
		for _, a := range args {
			if _, isNull := a.(NullValue); !isNull {
				return a, nil
			}
		}
		return Null, nil
	case "if":
		if len(args) != 3 {
			return nil, fmt.Errorf("if requires 3 arguments, got %d", len(args))
		}
		if isTruthy(args[0]) {
			return args[1], nil
		}
		return args[2], nil
	default:
		return nil, fmt.Errorf("unknown function %q", n.Name)
	}
}

// evalAggregate implements the collection aggregate functions. The first
// argument is the collection reference (a master_detail relation name) and the
// remaining argument, required by every aggregate except count, names the
// row field to aggregate. The caller supplies rows through CollectionContext.
func (s *evalState) evalAggregate(n Call) (any, error) {
	if len(n.Args) < 1 || len(n.Args) > 2 {
		return nil, fmt.Errorf("%s requires 1 or 2 arguments, got %d", n.Name, len(n.Args))
	}
	ref, ok := n.Args[0].(FieldRef)
	if !ok {
		return nil, fmt.Errorf("%s: first argument must be a collection reference", n.Name)
	}
	provider, ok := s.ctx.(CollectionContext)
	if !ok {
		return nil, fmt.Errorf("%s: formula context does not provide collections", n.Name)
	}
	rows, ok := provider.GetCollection(ref.Name)
	if !ok {
		return nil, fmt.Errorf("%s: unknown collection %q", n.Name, ref.Name)
	}
	if n.Name == "count" {
		if len(n.Args) != 1 {
			return nil, fmt.Errorf("count takes only the collection reference")
		}
		return IntValue(len(rows)), nil
	}
	if len(n.Args) != 2 {
		return nil, fmt.Errorf("%s requires a collection and a field name", n.Name)
	}
	field, err := s.fieldName(n.Args[1])
	if err != nil {
		return nil, err
	}

	total := decimal.New(0, 0)
	found := 0
	var extremum decimal.Decimal
	for _, row := range rows {
		raw, exists := row[field]
		if !exists || raw == nil {
			continue
		}
		found++
		value, ok := toDecimal(raw)
		if !ok {
			return nil, fmt.Errorf("%s: field %q is not numeric", n.Name, field)
		}
		switch n.Name {
		case "sum", "avg":
			total = total.Add(value)
		case "min":
			if found == 1 || value.Cmp(extremum) < 0 {
				extremum = value
			}
		case "max":
			if found == 1 || value.Cmp(extremum) > 0 {
				extremum = value
			}
		}
	}
	switch n.Name {
	case "sum":
		return DecimalValue(total), nil
	case "avg":
		if found == 0 {
			return Null, nil
		}
		avg, err := total.Div(decimal.New(int64(found), 0))
		if err != nil {
			return nil, err
		}
		return DecimalValue(avg), nil
	case "min", "max":
		if found == 0 {
			return Null, nil
		}
		return DecimalValue(extremum), nil
	}
	return nil, fmt.Errorf("unknown aggregate %q", n.Name)
}

// fieldName resolves the second aggregate argument: a literal string or a
// bare identifier naming the row field.
func (s *evalState) fieldName(node Node) (string, error) {
	switch n := node.(type) {
	case Literal:
		switch name := n.Value.(type) {
		case string:
			if name != "" {
				return name, nil
			}
		case StringValue:
			if name != "" {
				return string(name), nil
			}
		}
	case FieldRef:
		if n.Name != "" {
			return n.Name, nil
		}
	}
	return "", fmt.Errorf("aggregate field must be a literal string or identifier")
}

// decimalFromFloat converts a float through its shortest decimal
// representation so money values are not distorted by binary fractions.
func decimalFromFloat(f float64) (decimal.Decimal, bool) {
	d, err := decimal.FromString(strconv.FormatFloat(f, 'f', -1, 64))
	return d, err == nil
}

func isTruthy(v any) bool {
	switch x := v.(type) {
	case BoolValue:
		return bool(x)
	case IntValue:
		return x != 0
	case DecimalValue:
		return !x.IsZero()
	case StringValue:
		return x != ""
	case NullValue:
		return false
	default:
		return v != nil
	}
}

func negate(v any) (any, error) {
	switch x := v.(type) {
	case IntValue:
		return IntValue(-x), nil
	case DecimalValue:
		return DecimalValue(x.Neg()), nil
	default:
		return nil, fmt.Errorf("cannot negate %T", v)
	}
}

func toDecimal(v any) (decimal.Decimal, bool) {
	switch x := v.(type) {
	case IntValue:
		return decimal.New(int64(x), 0), true
	case DecimalValue:
		return x, true
	case int:
		return decimal.New(int64(x), 0), true
	case int64:
		return decimal.New(x, 0), true
	case float64:
		return decimalFromFloat(x)
	case string:
		if d, err := decimal.FromString(x); err == nil {
			return d, true
		}
	case StringValue:
		// Decimal fields arrive from JSON payloads as strings (and map
		// contexts wrap them as StringValue) to preserve arbitrary precision;
		// numeric operators accept them like numbers.
		if d, err := decimal.FromString(string(x)); err == nil {
			return d, true
		}
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return decimal.New(i, 0), true
		}
		if f, err := x.Float64(); err == nil {
			return decimalFromFloat(f)
		}
	}
	return decimal.Decimal{}, false
}

func add(left, right any) (any, error) {
	// String concatenation wins when both operands are strings so numeric
	// looking strings keep the language's string semantics; arithmetic with a
	// numeric operand still treats decimal strings as numbers.
	if l, ok := left.(StringValue); ok {
		if r, ok := right.(StringValue); ok {
			return l + r, nil
		}
	}
	if l, lok := toDecimal(left); lok {
		if r, rok := toDecimal(right); rok {
			return l.Add(r), nil
		}
	}
	return nil, fmt.Errorf("cannot add %T and %T", left, right)
}

func sub(left, right any) (any, error) {
	if l, lok := toDecimal(left); lok {
		if r, rok := toDecimal(right); rok {
			return l.Sub(r), nil
		}
	}
	return nil, fmt.Errorf("cannot subtract %T and %T", left, right)
}

func mul(left, right any) (any, error) {
	if l, lok := toDecimal(left); lok {
		if r, rok := toDecimal(right); rok {
			return l.Mul(r), nil
		}
	}
	return nil, fmt.Errorf("cannot multiply %T and %T", left, right)
}

func div(left, right any) (any, error) {
	if l, lok := toDecimal(left); lok {
		if r, rok := toDecimal(right); rok {
			return l.Div(r)
		}
	}
	return nil, fmt.Errorf("cannot divide %T by %T", left, right)
}

func mod(left, right any) (any, error) {
	switch l := left.(type) {
	case IntValue:
		switch r := right.(type) {
		case IntValue:
			if r == 0 {
				return nil, fmt.Errorf("division by zero")
			}
			return l % r, nil
		}
	}
	return nil, fmt.Errorf("cannot modulo %T by %T", left, right)
}

func equals(left, right any) bool {
	if _, lnull := left.(NullValue); lnull {
		_, rnull := right.(NullValue)
		return rnull
	}
	if _, rnull := right.(NullValue); rnull {
		return false
	}
	if l, lok := toDecimal(left); lok {
		if r, rok := toDecimal(right); rok {
			return l.Cmp(r) == 0
		}
	}
	switch l := left.(type) {
	case BoolValue:
		r, ok := right.(BoolValue)
		return ok && l == r
	case IntValue:
		r, ok := right.(IntValue)
		return ok && l == r
	case StringValue:
		r, ok := right.(StringValue)
		return ok && l == r
	}
	return false
}

func compare(left, right any, op string) (any, error) {
	var cmp int
	if l, lok := toDecimal(left); lok {
		if r, rok := toDecimal(right); rok {
			cmp = l.Cmp(r)
		} else {
			return nil, fmt.Errorf("cannot compare %T with %T", left, right)
		}
	} else if l, ok := left.(IntValue); ok {
		r, ok := right.(IntValue)
		if !ok {
			return nil, fmt.Errorf("cannot compare %T with %T", left, right)
		}
		cmp = compareInt(l, r)
	} else if l, ok := left.(StringValue); ok {
		r, ok := right.(StringValue)
		if !ok {
			return nil, fmt.Errorf("cannot compare %T with %T", left, right)
		}
		if l < r {
			cmp = -1
		} else if l > r {
			cmp = 1
		}
	} else {
		return nil, fmt.Errorf("cannot compare %T", left)
	}

	var result bool
	switch op {
	case "<":
		result = cmp < 0
	case "<=":
		result = cmp <= 0
	case ">":
		result = cmp > 0
	case ">=":
		result = cmp >= 0
	}
	return BoolValue(result), nil
}

// CollectFieldRefs returns the field identifiers referenced by a formula.
func CollectFieldRefs(node Node) []string {
	// The parser produces value nodes, but dereference pointer variants so the
	// collector also works for hand-built ASTs and older call sites.
	switch p := node.(type) {
	case *FieldRef:
		node = *p
	case *Call:
		node = *p
	case *BinaryOp:
		node = *p
	case *UnaryOp:
		node = *p
	case *Conditional:
		node = *p
	}
	var refs []string
	switch n := node.(type) {
	case FieldRef:
		refs = append(refs, n.Name)
	case Call:
		for _, arg := range n.Args {
			refs = append(refs, CollectFieldRefs(arg)...)
		}
	case BinaryOp:
		refs = append(refs, CollectFieldRefs(n.Left)...)
		refs = append(refs, CollectFieldRefs(n.Right)...)
	case UnaryOp:
		refs = append(refs, CollectFieldRefs(n.Expr)...)
	case Conditional:
		refs = append(refs, CollectFieldRefs(n.Cond)...)
		refs = append(refs, CollectFieldRefs(n.Then)...)
		refs = append(refs, CollectFieldRefs(n.Else)...)
	}
	return refs
}

func compareInt(a, b IntValue) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
