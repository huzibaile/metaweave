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
	// ErrInvalid 表示草稿输入不合法。
	ErrInvalid = errors.New("invalid design draft")
	// ErrForbidden 表示主体没有设计工作台权限。
	ErrForbidden = errors.New("design operation forbidden")
)

// Editor 是当前正在编辑某份草稿的在线协作者（由页面心跳维持）。
type Editor struct {
	PrincipalID string    `json:"principalId"`
	LastSeenAt  time.Time `json:"lastSeenAt"`
}

// Draft 是一份可视化设计草稿。Definition 为 JSON 原文，草稿允许未完成的内容，
// 语义校验在发布到元数据/流程服务时进行。Editors 仅在读取/保存/心跳响应中填充。
// 草稿不设排他编辑锁：design.read/design.write（或兼容别名 design.manage）持有者按动作查看/编辑，保存由 revision 乐观锁保护。
type Draft struct {
	ID         string         `json:"id"`
	Kind       Kind           `json:"kind"`
	Name       string         `json:"name"`
	Definition map[string]any `json:"definition"`
	Revision   int            `json:"revision"`
	Editors    []Editor       `json:"editors,omitempty"`
	CreatedBy  string         `json:"createdBy"`
	UpdatedBy  string         `json:"updatedBy"`
	CreatedAt  time.Time      `json:"createdAt"`
	UpdatedAt  time.Time      `json:"updatedAt"`
}
