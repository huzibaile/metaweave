// Package formula defines the abstract syntax tree for the expression language.
package formula

import (
	"metaweave/internal/platform/decimal"
)

// Node is the interface for all AST nodes.
type Node interface {
	node()
}

// Literal is a constant value.
type Literal struct {
	Value any
}

func (Literal) node() {}

// FieldRef references a field in the document context.
type FieldRef struct {
	Name string
}

func (FieldRef) node() {}

// BinaryOp is a binary operation.
type BinaryOp struct {
	Op    string
	Left  Node
	Right Node
}

func (BinaryOp) node() {}

// UnaryOp is a unary operation.
type UnaryOp struct {
	Op   string
	Expr Node
}

func (UnaryOp) node() {}

// Call is a function call.
type Call struct {
	Name string
	Args []Node
}

func (Call) node() {}

// Conditional is a ternary if expression.
type Conditional struct {
	Cond Node
	Then Node
	Else Node
}

func (Conditional) node() {}

// Value types used in evaluation.
type (
	BoolValue    bool
	IntValue     int64
	DecimalValue = decimal.Decimal
	StringValue  string
	NullValue    struct{}
)

// Null is the singleton null value.
var Null = NullValue{}
