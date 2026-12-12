// Package action 定义受控业务操作与事务性发件箱。
package action

import (
	"errors"
	"time"
)

// Kind 标识内置文档命令或已注册的领域命令。
type Kind string

// 内置文档操作类型。
const (
	KindDocumentCreate Kind = "document.create"
	KindDocumentUpdate Kind = "document.update"
	KindDocumentDelete Kind = "document.delete"
)

// ErrAlreadyExists 表示操作名称唯一性冲突。
var ErrAlreadyExists = errors.New("action already exists")

// Action 是一个已注册的受控业务操作。
type Action struct {
	ID          string
	Name        string
	Kind        Kind
	ResourceID  string
	Permission  string
	Description string
	Enabled     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ExecutionStatus 是操作执行的最终结果。
type ExecutionStatus string

// 执行状态值。
const (
	StatusSucceeded ExecutionStatus = "succeeded"
	StatusFailed    ExecutionStatus = "failed"
)

// Execution 是一次操作调用，也是幂等锚点。
type Execution struct {
	ID             string
	ActionID       string
	IdempotencyKey string
	PrincipalID    string
	Input          map[string]any
	Status         ExecutionStatus
	Result         map[string]any
	Error          string
	CreatedAt      time.Time
}

// Event 是一条事务性发件箱消息。
type Event struct {
	ID             string
	EventType      string
	AggregateType  string
	AggregateID    string
	Payload        map[string]any
	OccurredAt     time.Time
	PublishedAt    *time.Time
	Attempts       int
	DeadLetteredAt *time.Time
}
