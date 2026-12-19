// Package design 提供可视化设计工作台草稿（DEF-034）的域模型。
package design

import (
	"errors"
	"time"
)

// Kind 是设计草稿的类型。
type Kind string

const (
	// KindMetadata 表示元数据（包/资源/字段）设计草稿。
	KindMetadata Kind = "metadata"
	// KindWorkflow 表示流程（状态/迁移）设计草稿。
	KindWorkflow Kind = "workflow"
)

// Valid 判断草稿类型是否受支持。
func (k Kind) Valid() bool { return k == KindMetadata || k == KindWorkflow }

// 草稿领域错误。
var (
	// ErrNotFound 表示草稿不存在。
	ErrNotFound = errors.New("design draft not found")
	// ErrRevisionConflict 表示保存时的版本号已过期。
	ErrRevisionConflict = errors.New("design draft revision conflict")
	// ErrLeaseHeld 表示草稿编辑租约被其他用户持有。
	ErrLeaseHeld = errors.New("design draft is being edited by another user")
	// ErrInvalid 表示草稿输入不合法。
	ErrInvalid = errors.New("invalid design draft")
	// ErrForbidden 表示主体没有设计工作台权限。
	ErrForbidden = errors.New("design operation forbidden")
)

// Draft 是一份可视化设计草稿。Definition 为 JSON 原文，草稿允许未完成的内容，
// 语义校验在发布到元数据/流程服务时进行。
type Draft struct {
	ID             string         `json:"id"`
	Kind           Kind           `json:"kind"`
	Name           string         `json:"name"`
	Definition     map[string]any `json:"definition"`
	Revision       int            `json:"revision"`
	LeaseOwner     string         `json:"leaseOwner,omitempty"`
	LeaseExpiresAt *time.Time     `json:"leaseExpiresAt,omitempty"`
	CreatedBy      string         `json:"createdBy"`
	UpdatedBy      string         `json:"updatedBy"`
	CreatedAt      time.Time      `json:"createdAt"`
	UpdatedAt      time.Time      `json:"updatedAt"`
}
