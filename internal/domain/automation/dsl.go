package automation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Op 是白名单内的 DSL 动作。不存在 eval/exec/http/fs 等逃逸动作。
type Op string

const (
	OpSet    Op = "set"
	OpAdd    Op = "add"
	OpSub    Op = "sub"
	OpMul    Op = "mul"
	OpDiv    Op = "div"
	OpConcat Op = "concat"
	OpAssert Op = "assert"
	OpWait   Op = "wait"
	OpFail   Op = "fail"
)

// DefaultFailMessage 是 fail 步骤未提供 value 时的固定消息。
const DefaultFailMessage = "automation step failed"

var referenceNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

var allowedStepFields = map[Op]map[string]struct{}{
	OpSet:    {"op": {}, "var": {}, "as": {}, "value": {}},
	OpAdd:    {"op": {}, "var": {}, "as": {}, "left": {}, "right": {}},
	OpSub:    {"op": {}, "var": {}, "as": {}, "left": {}, "right": {}},
	OpMul:    {"op": {}, "var": {}, "as": {}, "left": {}, "right": {}},
	OpDiv:    {"op": {}, "var": {}, "as": {}, "left": {}, "right": {}},
	OpConcat: {"op": {}, "var": {}, "as": {}, "left": {}, "right": {}},
	OpAssert: {"op": {}, "left": {}, "right": {}, "equals": {}},
	OpWait:   {"op": {}, "value": {}},
	OpFail:   {"op": {}, "value": {}},
}

type operandKind uint8

const (
	operandLiteral operandKind = iota + 1
	operandVar
	operandInput
)

type literalKind uint8

const (
	literalNone literalKind = iota
	literalString
	literalNumber
	literalBool
)

// Operand 是一个受限操作数：JSON 标量字面量，或 {"var":"x"} / {"input":"field"}。
// 对象/数组字面量不被接受，因此没有可注入的代码或结构化载荷。字面量只能经
// 只读访问器取值，执行器无法构造新的操作数。
type Operand struct {
	kind        operandKind
	literalKind literalKind
	str         string
	num         float64
	boolean     bool
	ref         string
}

// LiteralString 在操作数是字符串字面量时返回其值。
func (o Operand) LiteralString() (string, bool) {
	if o.kind != operandLiteral || o.literalKind != literalString {
		return "", false
	}
	return o.str, true
}

// LiteralNumber 在操作数是数值字面量时返回其值。
func (o Operand) LiteralNumber() (float64, bool) {
	if o.kind != operandLiteral || o.literalKind != literalNumber {
		return 0, false
	}
	return o.num, true
}

// LiteralBool 在操作数是布尔字面量时返回其值。
func (o Operand) LiteralBool() (bool, bool) {
	if o.kind != operandLiteral || o.literalKind != literalBool {
		return false, false
	}
	return o.boolean, true
}

// Literal 报告操作数是否为字面量。
func (o Operand) Literal() bool { return o.kind == operandLiteral }

// VarName 在操作数是 {"var":"x"} 时返回变量名。
func (o Operand) VarName() (string, bool) {
	if o.kind != operandVar {
		return "", false
	}
	return o.ref, true
}

// InputName 在操作数是 {"input":"f"} 时返回输入字段名。
func (o Operand) InputName() (string, bool) {
	if o.kind != operandInput {
		return "", false
	}
	return o.ref, true
}

func literalStringOperand(value string) Operand {
	return Operand{kind: operandLiteral, literalKind: literalString, str: value}
}

func literalNumberOperand(value float64) Operand {
	return Operand{kind: operandLiteral, literalKind: literalNumber, num: value}
}

func literalBoolOperand(value bool) Operand {
	return Operand{kind: operandLiteral, literalKind: literalBool, boolean: value}
}

func varOperand(name string) Operand {
	return Operand{kind: operandVar, ref: name}
}

func inputOperand(name string) Operand {
	return Operand{kind: operandInput, ref: name}
}

// Step 是单个白名单动作。字段全部有类型约束；未知字段在解析时拒绝。
type Step struct {
	Op     Op       `json:"op"`
	Var    string   `json:"var,omitempty"`
	Value  *Operand `json:"-"`
	Left   *Operand `json:"-"`
	Right  *Operand `json:"-"`
	Equals *bool    `json:"-"`
}

// Program 是已通过静态校验的步骤数组。它的 JSON 表示就是裸步骤数组，与提交
// 格式一致；步骤按声明顺序执行。
type Program struct {
	Steps []Step
}

// Marshal 返回规范的紧凑 JSON 步骤数组。
func (p Program) Marshal() ([]byte, error) {
	if p.Steps == nil {
		return []byte("[]"), nil
	}
	return marshalSteps(p.Steps)
}

func (p Program) MarshalJSON() ([]byte, error) { return p.Marshal() }

// InputValue 是请求 input map 的受控值：string、float64 或 bool。
type InputValue any

// ParseDSL 解析并静态校验 DSL。它从不执行 DSL。
func ParseDSL(raw []byte) (Program, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Program{}, invalidf("dsl is required")
	}
	if len(trimmed) > MaxDSLBytes {
		return Program{}, invalidf("dsl exceeds %d bytes", MaxDSLBytes)
	}
	var rawSteps []json.RawMessage
	if err := json.Unmarshal(trimmed, &rawSteps); err != nil || rawSteps == nil {
		return Program{}, invalidf("dsl must be a JSON array of steps")
	}
	if len(rawSteps) == 0 {
		return Program{}, invalidf("dsl must contain at least one step")
	}
	if len(rawSteps) > MaxSteps {
		return Program{}, invalidf("dsl contains %d steps; maximum is %d", len(rawSteps), MaxSteps)
	}

	program := Program{Steps: make([]Step, 0, len(rawSteps))}
	defined := make(map[string]struct{}, len(rawSteps))
	waits := 0
	for i, rawStep := range rawSteps {
		step, err := parseStep(i, rawStep, defined)
		if err != nil {
			return Program{}, err
		}
		if step.Op == OpWait {
			waits++
			if waits > MaxWaits {
				return Program{}, invalidf("dsl contains more than %d wait steps", MaxWaits)
			}
		}
		program.Steps = append(program.Steps, step)
		if step.Var != "" {
			defined[step.Var] = struct{}{}
		}
	}

	canonical, err := program.Marshal()
	if err != nil {
		return Program{}, invalidf("canonicalize dsl: %v", err)
	}
	if len(canonical) > MaxDSLBytes {
		return Program{}, invalidf("canonical dsl exceeds %d bytes", MaxDSLBytes)
	}
	return program, nil
}

func parseStep(index int, raw json.RawMessage, defined map[string]struct{}) (Step, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return Step{}, invalidf("step %d must be a JSON object", index+1)
	}
	opRaw, ok := fields["op"]
	if !ok {
		return Step{}, invalidf("step %d is missing op", index+1)
	}
	var opString string
	if err := json.Unmarshal(opRaw, &opString); err != nil {
		return Step{}, invalidf("step %d op must be a string", index+1)
	}
	op := Op(opString)
	allowed, ok := allowedStepFields[op]
	if !ok {
		return Step{}, invalidf("step %d uses unknown or unsupported op %q", index+1, opString)
	}

	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, ok := allowed[key]; !ok {
			return Step{}, invalidf("step %d has unknown field %q for op %q", index+1, key, op)
		}
	}

	step := Step{Op: op}
	varRaw, hasVar := fields["var"]
	asRaw, hasAs := fields["as"]
	if hasVar && hasAs {
		return Step{}, invalidf("step %d: specify only one of var/as", index+1)
	}
	if hasVar || hasAs {
		rawName := varRaw
		if hasAs {
			rawName = asRaw
		}
		var name string
		if err := json.Unmarshal(rawName, &name); err != nil || !referenceNamePattern.MatchString(name) {
			return Step{}, invalidf("step %d: var must match %s", index+1, referenceNamePattern.String())
		}
		step.Var = name
	}

	parseOperandField := func(field string) (*Operand, bool, error) {
		rawValue, present := fields[field]
		if !present {
			return nil, false, nil
		}
		operand, err := parseOperand(rawValue, fmt.Sprintf("step %d %s", index+1, field), defined)
		if err != nil {
			return nil, true, err
		}
		return &operand, true, nil
	}

	switch op {
	case OpSet:
		if step.Var == "" {
			return Step{}, invalidf("step %d set requires var", index+1)
		}
		value, present, err := parseOperandField("value")
		if err != nil {
			return Step{}, err
		}
		if !present {
			return Step{}, invalidf("step %d set requires value", index+1)
		}
		step.Value = value
	case OpAdd, OpSub, OpMul, OpDiv, OpConcat:
		left, leftPresent, err := parseOperandField("left")
		if err != nil {
			return Step{}, err
		}
		if !leftPresent {
			return Step{}, invalidf("step %d %s requires left", index+1, op)
		}
		right, rightPresent, err := parseOperandField("right")
		if err != nil {
			return Step{}, err
		}
		if !rightPresent {
			return Step{}, invalidf("step %d %s requires right", index+1, op)
		}
		step.Left, step.Right = left, right
		if op == OpDiv {
			// 字面量 0 可在提交时静态拒绝；变量/输入为 0 仍在运行时拒绝。
			if number, ok := right.LiteralNumber(); ok && number == 0 {
				return Step{}, invalidf("step %d: division by zero", index+1)
			}
		}
	case OpAssert:
		left, leftPresent, err := parseOperandField("left")
		if err != nil {
			return Step{}, err
		}
		if !leftPresent {
			return Step{}, invalidf("step %d assert requires left", index+1)
		}
		right, rightPresent, err := parseOperandField("right")
		if err != nil {
			return Step{}, err
		}
		if !rightPresent {
			return Step{}, invalidf("step %d assert requires right", index+1)
		}
		step.Left, step.Right = left, right
		equals := true
		if rawEquals, present := fields["equals"]; present {
			if err := json.Unmarshal(rawEquals, &equals); err != nil {
				return Step{}, invalidf("step %d assert equals must be a boolean", index+1)
			}
		}
		step.Equals = &equals
	case OpWait:
		value, present, err := parseOperandField("value")
		if err != nil {
			return Step{}, err
		}
		if !present {
			return Step{}, invalidf("step %d wait requires value", index+1)
		}
		number, ok := value.LiteralNumber()
		if !ok || math.Trunc(number) != number || number < 0 || number > MaxWaitMS {
			return Step{}, invalidf("step %d wait requires an integer literal between 0 and %d ms", index+1, MaxWaitMS)
		}
		step.Value = value
	case OpFail:
		message := DefaultFailMessage
		if rawValue, present := fields["value"]; present {
			operand, err := parseOperand(rawValue, fmt.Sprintf("step %d value", index+1), defined)
			if err != nil {
				return Step{}, err
			}
			text, ok := operand.LiteralString()
			if !ok {
				return Step{}, invalidf("step %d fail value must be a literal string", index+1)
			}
			message = text
		}
		if len(message) > MaxStringBytes {
			return Step{}, invalidf("step %d fail message exceeds %d bytes", index+1, MaxStringBytes)
		}
		operand := literalStringOperand(message)
		step.Value = &operand
	default:
		return Step{}, invalidf("step %d uses unsupported op %q", index+1, op)
	}
	return step, nil
}

func parseOperand(raw json.RawMessage, path string, defined map[string]struct{}) (Operand, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Operand{}, invalidf("%s is empty", path)
	}
	switch trimmed[0] {
	case '"':
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return Operand{}, invalidf("%s must be a valid string", path)
		}
		if len(value) > MaxStringBytes {
			return Operand{}, invalidf("%s exceeds %d bytes", path, MaxStringBytes)
		}
		return literalStringOperand(value), nil
	case 't', 'f':
		var value bool
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return Operand{}, invalidf("%s must be a boolean literal", path)
		}
		return literalBoolOperand(value), nil
	case '{':
		var reference map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &reference); err != nil || reference == nil {
			return Operand{}, invalidf("%s must be a var/input reference object", path)
		}
		if len(reference) != 1 {
			return Operand{}, invalidf("%s reference object must contain exactly one of var/input", path)
		}
		for key, rawValue := range reference {
			if key != "var" && key != "input" {
				return Operand{}, invalidf("%s has unknown reference field %q", path, key)
			}
			var name string
			if err := json.Unmarshal(rawValue, &name); err != nil {
				return Operand{}, invalidf("%s %s reference must be a string", path, key)
			}
			if !referenceNamePattern.MatchString(name) {
				return Operand{}, invalidf("%s %s reference must match %s", path, key, referenceNamePattern.String())
			}
			if key == "var" {
				if _, ok := defined[name]; !ok {
					return Operand{}, invalidf("%s references undefined variable %q", path, name)
				}
				return varOperand(name), nil
			}
			return inputOperand(name), nil
		}
		return Operand{}, invalidf("%s must be a var/input reference object", path)
	default:
		return parseNumberOperand(trimmed, path)
	}
}

func parseNumberOperand(trimmed []byte, path string) (Operand, error) {
	var number json.Number
	if err := json.Unmarshal(trimmed, &number); err != nil {
		return Operand{}, invalidf("%s must be a string, finite number, boolean, var or input reference", path)
	}
	value, err := strconv.ParseFloat(number.String(), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return Operand{}, invalidf("%s must be a finite number", path)
	}
	if math.Abs(value) > MaxAbsNumber {
		return Operand{}, invalidf("%s is outside the supported numeric range (|n| <= %g)", path, MaxAbsNumber)
	}
	if value == 0 {
		value = 0 // normalize -0 for deterministic canonical output/result
	}
	return literalNumberOperand(value), nil
}

// ParseInput 校验并规范化请求 input。键数 <=32；键名沿用 var 标识符规则；
// 值仅允许长度 <=4096 字节的字符串、有限数值或布尔值。
func ParseInput(raw map[string]json.RawMessage) (map[string]InputValue, error) {
	if len(raw) > MaxInputKeys {
		return nil, invalidf("input has %d keys; maximum is %d", len(raw), MaxInputKeys)
	}
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	inputs := make(map[string]InputValue, len(raw))
	for _, key := range keys {
		if !referenceNamePattern.MatchString(key) {
			return nil, invalidf("input key %q must match %s", key, referenceNamePattern.String())
		}
		operand, err := parseOperand(raw[key], "input "+key, nil)
		if err != nil {
			return nil, invalidf("input %q is invalid: %v", key, err)
		}
		if operand.kind != operandLiteral {
			return nil, invalidf("input %q must be a literal value", key)
		}
		switch operand.literalKind {
		case literalString:
			inputs[key] = operand.str
		case literalNumber:
			inputs[key] = operand.num
		case literalBool:
			inputs[key] = operand.boolean
		default:
			return nil, invalidf("input %q must be a string, finite number or boolean", key)
		}
	}
	return inputs, nil
}

// ValidateInputs 确认程序引用的每个 input 字段都在请求 input 中；在提交时调用，
// 避免到期才因缺少字段失败。
func (p Program) ValidateInputs(inputs map[string]InputValue) error {
	for index, step := range p.Steps {
		for _, operand := range []*Operand{step.Value, step.Left, step.Right} {
			if operand == nil {
				continue
			}
			if name, ok := operand.InputName(); ok {
				if _, exists := inputs[name]; !exists {
					return invalidf("step %d references missing input %q", index+1, name)
				}
			}
		}
	}
	return nil
}

// WaitMS 返回 wait 步骤的毫秒数；非 wait 步骤返回 0。
func (s Step) WaitMS() int64 {
	if s.Op != OpWait || s.Value == nil {
		return 0
	}
	number, ok := s.Value.LiteralNumber()
	if !ok || math.Trunc(number) != number || number < 0 || number > MaxWaitMS {
		return 0
	}
	return int64(number)
}

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

type wireStep struct {
	Op     Op           `json:"op"`
	Var    string       `json:"var,omitempty"`
	Value  *wireOperand `json:"value,omitempty"`
	Left   *wireOperand `json:"left,omitempty"`
	Right  *wireOperand `json:"right,omitempty"`
	Equals *bool        `json:"equals,omitempty"`
}

type wireOperand struct {
	kind  operandKind
	value any
}

func (w wireOperand) MarshalJSON() ([]byte, error) {
	switch w.kind {
	case operandLiteral:
		return json.Marshal(w.value)
	case operandVar:
		return json.Marshal(struct {
			Var string `json:"var"`
		}{Var: w.value.(string)})
	case operandInput:
		return json.Marshal(struct {
			Input string `json:"input"`
		}{Input: w.value.(string)})
	default:
		return nil, fmt.Errorf("invalid operand kind %d", w.kind)
	}
}

func marshalSteps(steps []Step) ([]byte, error) {
	var buffer bytes.Buffer
	buffer.WriteByte('[')
	for i, step := range steps {
		if i > 0 {
			buffer.WriteByte(',')
		}
		encoded, err := marshalStep(step)
		if err != nil {
			return nil, err
		}
		buffer.Write(encoded)
	}
	buffer.WriteByte(']')
	return buffer.Bytes(), nil
}

func marshalStep(step Step) ([]byte, error) {
	wire := wireStep{Op: step.Op, Var: step.Var, Equals: step.Equals}
	convert := func(operand *Operand) (*wireOperand, error) {
		if operand == nil {
			return nil, nil
		}
		converted := &wireOperand{kind: operand.kind}
		switch operand.kind {
		case operandLiteral:
			switch operand.literalKind {
			case literalString:
				converted.value = operand.str
			case literalNumber:
				converted.value = operand.num
			case literalBool:
				converted.value = operand.boolean
			default:
				return nil, fmt.Errorf("literal operand has no type")
			}
		case operandVar, operandInput:
			converted.value = operand.ref
		default:
			return nil, fmt.Errorf("invalid operand kind %d", operand.kind)
		}
		return converted, nil
	}
	var err error
	if wire.Value, err = convert(step.Value); err != nil {
		return nil, err
	}
	if wire.Left, err = convert(step.Left); err != nil {
		return nil, err
	}
	if wire.Right, err = convert(step.Right); err != nil {
		return nil, err
	}
	return json.Marshal(wire)
}

// canonicalString 是给测试/诊断用的规范 DSL 字符串。
func (p Program) canonicalString() string {
	encoded, err := p.Marshal()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(encoded))
}
