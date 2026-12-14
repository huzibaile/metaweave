// Package dms 定义项目文档多版本管理的领域模型与仓储契约。
package dms

import (
	"errors"
	"strings"
	"time"
)

// 领域错误；应用层据此映射为稳定的 HTTP 错误码。
var (
	// ErrNotFound 表示节点、文档、版本或模板不存在。
	ErrNotFound = errors.New("dms resource not found")
	// ErrInvalidInput 表示请求字段不合法。
	ErrInvalidInput = errors.New("invalid dms input")
	// ErrConflict 表示唯一性、版本号或基线版本冲突。
	ErrConflict = errors.New("dms state conflict")
	// ErrLocked 表示文档被其他主体检出。
	ErrLocked = errors.New("document is locked by another user")
	// ErrFinalized 表示已定稿文档不允许修改。
	ErrFinalized = errors.New("document is finalized")
	// ErrForbidden 表示授权拒绝。
	ErrForbidden = errors.New("dms operation forbidden")
	// ErrNodeNotEmpty 表示节点仍有子节点或文档。
	ErrNodeNotEmpty = errors.New("dms node is not empty")
	// ErrTooLarge 表示上传文件超过配置上限。
	ErrTooLarge = errors.New("uploaded file is too large")
)

// NodeType 是树节点类型，按层级从粗到细排序。
type NodeType string

// 支持的节点类型。
const (
	NodeSpace   NodeType = "space"
	NodeProject NodeType = "project"
	NodeModule  NodeType = "module"
	NodePhase   NodeType = "phase"
)

// Rank 返回节点类型层级；层级更细的节点只能挂在更粗的节点下。
func (t NodeType) Rank() int {
	switch t {
	case NodeSpace:
		return 0
	case NodeProject:
		return 1
	case NodeModule:
		return 2
	case NodePhase:
		return 3
	default:
		return -1
	}
}

// Valid 报告节点类型是否受支持。
func (t NodeType) Valid() bool { return t.Rank() >= 0 }

// State 是文档的流程状态；标准流程只有编辑中与已定稿两态。
type State string

// 支持的文档状态。
const (
	StateEditing   State = "editing"
	StateFinalized State = "finalized"
)

// Node 是项目-模块-阶段树上的一个节点。
type Node struct {
	ID        string    `json:"id"`
	ParentID  string    `json:"parentId"`
	Type      NodeType  `json:"type"`
	Name      string    `json:"name"`
	Sequence  int       `json:"sequence"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// Document 是挂在节点上的一份业务文档。
type Document struct {
	ID              string     `json:"id"`
	NodeID          string     `json:"nodeId"`
	DocType         string     `json:"docType"`
	Title           string     `json:"title"`
	TemplateID      string     `json:"templateId"`
	CurrentVersion  int        `json:"currentVersion"`
	State           State      `json:"state"`
	LockedBy        string     `json:"lockedBy"`
	LockedAt        *time.Time `json:"lockedAt,omitempty"`
	LockExpiresAt   *time.Time `json:"lockExpiresAt,omitempty"`
	CreatedBy       string     `json:"createdBy"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	FinalizedBy     string     `json:"finalizedBy"`
	FinalizedAt     *time.Time `json:"finalizedAt,omitempty"`
	StatusReason    string     `json:"statusReason"`
	LockedByExpired bool       `json:"-"`
}

// Version 是一份文档的不可变版本记录。
type Version struct {
	ID            string    `json:"id"`
	DocumentID    string    `json:"documentId"`
	VersionNo     int       `json:"versionNo"`
	SHA256        string    `json:"sha256"`
	StorageKey    string    `json:"-"`
	Size          int64     `json:"size"`
	Filename      string    `json:"filename"`
	ContentType   string    `json:"contentType"`
	Label         string    `json:"label"`
	Comment       string    `json:"comment"`
	BaseVersionNo int       `json:"baseVersion"`
	Uploader      string    `json:"uploader"`
	CreatedAt     time.Time `json:"createdAt"`
}

// Template 是可跨项目复用的文档模板。
type Template struct {
	ID             string    `json:"id"`
	DocType        string    `json:"docType"`
	Name           string    `json:"name"`
	CurrentVersion int       `json:"currentVersion"`
	CreatedBy      string    `json:"createdBy"`
	CreatedAt      time.Time `json:"createdAt"`
}

// TemplateVersion 是模板的一个不可变版本。
type TemplateVersion struct {
	ID          string    `json:"id"`
	TemplateID  string    `json:"templateId"`
	VersionNo   int       `json:"versionNo"`
	SHA256      string    `json:"sha256"`
	StorageKey  string    `json:"-"`
	Size        int64     `json:"size"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"contentType"`
	Uploader    string    `json:"uploader"`
	CreatedAt   time.Time `json:"createdAt"`
}

// LockActive 报告文档当前是否被未过期的检出锁占用。
func (d *Document) LockActive(now time.Time) bool {
	if d.LockedBy == "" {
		return false
	}
	return d.LockExpiresAt == nil || d.LockExpiresAt.After(now)
}

// TrimName 归一化节点、文档与模板名称。
func TrimName(value string) string { return strings.TrimSpace(value) }
