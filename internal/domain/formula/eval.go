package formula

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/huzibaile/metaweave/internal/platform/decimal"
)

// Evaluator 在上下文中对 AST 节点求值。
type Evaluator struct {
	MaxNodes int
	MaxSteps int
	MaxDur   time.Duration
	// Now 返回“当前时间”，默认 time.Now；测试可注入固定时钟。
	Now func() time.Time
}

// NewEvaluator 创建一个带默认限制的求值器。
func NewEvaluator() *Evaluator {
	return &Evaluator{
		MaxNodes: 256,
		MaxSteps: 1024,
		MaxDur:   100 * time.Millisecond,
	}
}

// Context 为字段引用提供值。
type Context interface {
	Get(name string) (any, bool)
}

// CollectionContext 是 Context 的可选扩展，为聚合函数
// (count/sum/min/max/avg) 提供集合行。
type CollectionContext interface {
	Context
	// GetCollection 返回集合字段（master_detail 关系）的行，
	// 以公式中使用的集合名作为键。
	GetCollection(name string) ([]map[string]any, bool)
}

// MapContext 是一个由 map 支撑的简单上下文。
type MapContext map[string]any

// Get 从 map 中返回值。
func (m MapContext) Get(name string) (any, bool) {
	v, ok := m[name]
	return v, ok
}

// Eval 在上下文中对节点求值。
func (e *Evaluator) Eval(node Node, ctx Context) (any, error) {
	if err := e.checkNodeCount(node); err != nil {
		return nil, err
	}
	now := e.Now
	if now == nil {
		now = time.Now
	}
	// 超时预算必须使用真实单调时钟；Now 可被调用方注入为业务时间，
	// 用它计算耗时会把固定时钟误判为已超时。
	start := time.Now()
	state := &evalState{ctx: ctx, steps: 0, start: start, maxSteps: e.MaxSteps, maxDur: e.MaxDur, nowAt: now()}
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
	nowAt    time.Time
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

	// 短路布尔运算符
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
	case "now":
		if len(args) != 0 {
			return nil, fmt.Errorf("now requires no arguments, got %d", len(args))
		}
		return DateTimeValue(s.nowAt.UTC()), nil
	case "date_add":
		return dateAdd(args)
	case "date_diff":
		return dateDiff(args)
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
	case "upper", "lower", "trim":
		return stringUnary(n.Name, args)
	case "length":
		return stringLength(args)
	case "concat":
		return concat(args)
	case "abs", "floor", "ceil":
		return numericUnary(n.Name, args)
	case "round":
		return roundValue(args)
	default:
		return nil, fmt.Errorf("unknown function %q", n.Name)
	}
}

// evalAggregate 实现集合聚合函数。第一个参数是集合引用
// （master_detail 关系名），其余参数（除 count 外每个聚合函数都
// 必需）指定要聚合的行字段。调用方通过 CollectionContext
// 提供行数据。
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

// fieldName 解析第二个聚合参数：字面量字符串或
// 命名行字段的裸标识符。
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

// dateUnits 是 date_add 支持的日历/时长单位。
var dateUnits = map[string]time.Duration{
	"week":   7 * 24 * time.Hour,
	"day":    24 * time.Hour,
	"hour":   time.Hour,
	"minute": time.Minute,
	"second": time.Second,
}

func dateAdd(args []any) (any, error) {
	if len(args) != 3 {
		return nil, fmt.Errorf("date_add requires 3 arguments, got %d", len(args))
	}
	base, ok := toDateTime(args[0])
	if !ok {
		return nil, fmt.Errorf("date_add: first argument must be a datetime or RFC3339 string")
	}
	amount, ok := toInteger(args[1])
	if !ok {
		return nil, fmt.Errorf("date_add: second argument must be an integer")
	}
	unit, ok := toUnitName(args[2])
	if !ok {
		return nil, fmt.Errorf("date_add: third argument must be a unit string")
	}
	switch unit {
	case "year":
		return DateTimeValue(addCalendarMonths(base, int(amount)*12)).UTC(), nil
	case "month":
		return DateTimeValue(addCalendarMonths(base, int(amount))).UTC(), nil
	}
	duration, ok := dateUnits[unit]
	if !ok {
		return nil, fmt.Errorf("date_add: unsupported unit %q", unit)
	}
	return DateTimeValue(base.Add(time.Duration(amount) * duration)).UTC(), nil
}

// addCalendarMonths 按月推进并夹取到目标月最后一天，
// 例如 2026-01-31 + 1 month = 2026-02-28。
func addCalendarMonths(base time.Time, months int) time.Time {
	year, month, day := base.Date()
	total := int(month) - 1 + months
	targetYear := year + total/12
	targetMonth := time.Month(total%12 + 1)
	if total < 0 && total%12 != 0 {
		targetYear--
		targetMonth = time.Month(total%12 + 13)
	}
	lastDay := time.Date(targetYear, targetMonth+1, 0, 0, 0, 0, 0, base.Location()).Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(targetYear, targetMonth, day, base.Hour(), base.Minute(), base.Second(), base.Nanosecond(), base.Location())
}

func dateDiff(args []any) (any, error) {
	if len(args) != 3 {
		return nil, fmt.Errorf("date_diff requires 3 arguments, got %d", len(args))
	}
	unit, ok := toUnitName(args[0])
	if !ok {
		return nil, fmt.Errorf("date_diff: first argument must be a unit string")
	}
	duration, ok := dateUnits[unit]
	if !ok {
		return nil, fmt.Errorf("date_diff: unsupported unit %q (use week/day/hour/minute/second)", unit)
	}
	start, ok := toDateTime(args[1])
	if !ok {
		return nil, fmt.Errorf("date_diff: second argument must be a datetime or RFC3339 string")
	}
	end, ok := toDateTime(args[2])
	if !ok {
		return nil, fmt.Errorf("date_diff: third argument must be a datetime or RFC3339 string")
	}
	return IntValue(int64(end.Sub(start) / duration)), nil
}

func toDateTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case DateTimeValue:
		return time.Time(x), true
	case StringValue:
		return parseDateTimeString(string(x))
	case string:
		return parseDateTimeString(x)
	default:
		return time.Time{}, false
	}
}

func parseDateTimeString(value string) (time.Time, bool) {
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed, true
	}
	if parsed, err := time.Parse("2006-01-02", value); err == nil {
		return parsed.UTC(), true
	}
	return time.Time{}, false
}

func toInteger(v any) (int64, bool) {
	switch x := v.(type) {
	case IntValue:
		return int64(x), true
	case int:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		if x == float64(int64(x)) {
			return int64(x), true
		}
	}
	return 0, false
}

func toUnitName(v any) (string, bool) {
	var unit string
	switch x := v.(type) {
	case StringValue:
		unit = string(x)
	case string:
		unit = x
	default:
		return "", false
	}
	unit = strings.ToLower(strings.TrimSpace(unit))
	return unit, unit != ""
}

// decimalFromFloat 通过最短十进制表示转换浮点数，
// 以免金额值被二进制小数扭曲。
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
		// 十进制字段从 JSON 载荷中以字符串形式到达（map 上下文
		// 会将其包装为 StringValue）以保留任意精度；
		// 数值运算符会将它们当作数字接受。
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
	// 两个操作数均为字符串时优先进行字符串拼接，使看起来像数字的
	// 字符串保持语言的字符串语义；与数值操作数进行算术运算时
	// 仍将十进制字符串视为数字。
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
	if l, lok := toDateTime(left); lok {
		if r, rok := toDateTime(right); rok {
			return l.Equal(r)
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
	} else if l, ok := toDateTime(left); ok {
		r, ok := toDateTime(right)
		if !ok {
			return nil, fmt.Errorf("cannot compare %T with %T", left, right)
		}
		switch {
		case l.Before(r):
			cmp = -1
		case l.After(r):
			cmp = 1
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

// CollectFieldRefs 返回公式所引用的字段标识符。
func CollectFieldRefs(node Node) []string {
	// 解析器产生值节点，但这里会解引用指针变体，使收集器
	// 同样适用于手工构建的 AST 和旧调用点。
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

// stringUnary 实现 upper/lower/trim；null 原样传播。
func stringUnary(name string, args []any) (any, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("%s requires 1 argument, got %d", name, len(args))
	}
	if _, ok := args[0].(NullValue); ok {
		return Null, nil
	}
	value, ok := args[0].(StringValue)
	if !ok {
		if raw, isString := args[0].(string); isString {
			value = StringValue(raw)
		} else {
			return nil, fmt.Errorf("%s requires a string argument", name)
		}
	}
	switch name {
	case "upper":
		return StringValue(strings.ToUpper(string(value))), nil
	case "lower":
		return StringValue(strings.ToLower(string(value))), nil
	default:
		return StringValue(strings.TrimSpace(string(value))), nil
	}
}

// stringLength 返回字符串的 Unicode 字符数。
func stringLength(args []any) (any, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("length requires 1 argument, got %d", len(args))
	}
	if _, ok := args[0].(NullValue); ok {
		return Null, nil
	}
	value, ok := args[0].(StringValue)
	if !ok {
		if raw, isString := args[0].(string); isString {
			value = StringValue(raw)
		} else {
			return nil, fmt.Errorf("length requires a string argument")
		}
	}
	return IntValue(int64(len([]rune(string(value))))), nil
}

// concat 把参数按文本拼接；null 视为空串，数字使用其规范文本。
func concat(args []any) (any, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("concat requires at least 1 argument")
	}
	var builder strings.Builder
	for _, arg := range args {
		switch value := arg.(type) {
		case NullValue, nil:
			continue
		case StringValue:
			builder.WriteString(string(value))
		case IntValue:
			builder.WriteString(strconv.FormatInt(int64(value), 10))
		case DecimalValue:
			builder.WriteString(value.String())
		case BoolValue:
			builder.WriteString(strconv.FormatBool(bool(value)))
		case DateTimeValue:
			builder.WriteString(value.UTC().Format(time.RFC3339Nano))
		default:
			return nil, fmt.Errorf("concat does not support %T", arg)
		}
	}
	return StringValue(builder.String()), nil
}

func numericUnary(name string, args []any) (any, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("%s requires 1 argument, got %d", name, len(args))
	}
	if _, ok := args[0].(NullValue); ok {
		return Null, nil
	}
	value, ok := toDecimal(args[0])
	if !ok {
		return nil, fmt.Errorf("%s requires a numeric argument", name)
	}
	if name == "abs" {
		if value.Sign() < 0 {
			return DecimalValue(value.Neg()), nil
		}
		return DecimalValue(value), nil
	}
	rat := value.Rat()
	q, rem := new(big.Int).QuoRem(rat.Num(), rat.Denom(), new(big.Int))
	if rem.Sign() != 0 {
		if name == "floor" && value.Sign() < 0 {
			q.Sub(q, big.NewInt(1))
		}
		if name == "ceil" && value.Sign() > 0 {
			q.Add(q, big.NewInt(1))
		}
	}
	if !q.IsInt64() {
		return nil, fmt.Errorf("%s result out of integer range", name)
	}
	return IntValue(q.Int64()), nil
}

func roundValue(args []any) (any, error) {
	if len(args) != 1 && len(args) != 2 {
		return nil, fmt.Errorf("round requires 1 or 2 arguments, got %d", len(args))
	}
	if _, ok := args[0].(NullValue); ok {
		return Null, nil
	}
	value, ok := toDecimal(args[0])
	if !ok {
		return nil, fmt.Errorf("round requires a numeric argument")
	}
	digits := int64(0)
	if len(args) == 2 {
		parsed, isInt := toInteger(args[1])
		if !isInt || parsed < 0 || parsed > 10 {
			return nil, fmt.Errorf("round digits must be an integer between 0 and 10")
		}
		digits = parsed
	}
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(digits), nil)
	scaled := value.Rat()
	scaled = new(big.Rat).Mul(scaled, new(big.Rat).SetInt(scale))
	num, den := scaled.Num(), scaled.Denom()
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	// 四舍五入（远离零）：余数绝对值达到半个单位时进位。
	twice := new(big.Int).Lsh(new(big.Int).Abs(rem), 1)
	if twice.Cmp(den) >= 0 {
		if num.Sign() < 0 {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	rounded, err := decimal.FromString(fmt.Sprintf("%s/%s", q.String(), scale.String()))
	if err != nil {
		return nil, fmt.Errorf("round: %w", err)
	}
	return DecimalValue(rounded), nil
}

func decimalFromInt(value int64) decimal.Decimal {
	return decimal.New(value, 0)
}
