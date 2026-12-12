// Package formula 定义表达式语言的抽象语法树。
package formula

import (
	"time"

	"github.com/huzibaile/metaweave/internal/platform/decimal"
)

// Node 是所有 AST 节点的接口。
type Node interface {
	node()
}

// Literal 是一个常量值。
type Literal struct {
	Value any
}

func (Literal) node() {}

// FieldRef 引用文档上下文中的一个字段。
type FieldRef struct {
	Name string
}

func (FieldRef) node() {}

// BinaryOp 是一个二元运算。
type BinaryOp struct {
	Op    string
	Left  Node
	Right Node
}

func (BinaryOp) node() {}

// UnaryOp 是一个一元运算。
type UnaryOp struct {
	Op   string
	Expr Node
}

func (UnaryOp) node() {}

// Call 是一个函数调用。
type Call struct {
	Name string
	Args []Node
}

func (Call) node() {}

// Conditional 是一个三元条件表达式。
type Conditional struct {
	Cond Node
	Then Node
	Else Node
}

func (Conditional) node() {}

// 求值中使用的值类型。
type (
	BoolValue    bool
	IntValue     int64
	DecimalValue = decimal.Decimal
	StringValue  string
	// DateTimeValue 是带时区的绝对时间点。与 time.Time 相同，
	// 便于直接落库/序列化为 RFC3339。
	DateTimeValue = time.Time
	NullValue     struct{}
)

// Null 是单例空值。
var Null = NullValue{}
