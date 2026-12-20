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

// NodeType 是树节点类型。类型如何分层由前端按需约定，服务端不做限制。
type NodeType string

// 支持的节点类型。
const (
	NodeSpace   NodeType = "space"
	NodeProject NodeType = "project"
	NodeModule  NodeType = "module"
	NodePhase   NodeType = "phase"
)

// Valid 报告节点类型是否受支持。
func (t NodeType) Valid() bool {
	switch t {
	case NodeSpace, NodeProject, NodeModule, NodePhase:
		return true
	default:
		return false
	}
}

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
	// Linked 为 true 表示该文档是当前节点的引用，主归属仍由 NodeID 指向。
	Linked bool `json:"linked"`
}

// DocumentLink 是文档在非主归属节点上的引用（多归属）。
// 文档本体、版本、锁与状态全局唯一，引用只影响节点下的可浏览集合。
type DocumentLink struct {
	DocumentID string    `json:"documentId"`
	NodeID     string    `json:"nodeId"`
	LinkedBy   string    `json:"linkedBy"`
	LinkedAt   time.Time `json:"linkedAt"`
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

// IndexStatus 描述文档当前版本正文索引的结果。
type IndexStatus string

// 支持的索引状态；非 ok 的版本仍可按标题检索。
const (
	// IndexOK 表示正文已提取并写入检索向量。
	IndexOK IndexStatus = "ok"
	// IndexEmpty 表示文件可读但提取不出可检索文本。
	IndexEmpty IndexStatus = "empty"
	// IndexUnsupported 表示格式不支持或超过提取上限，仅标题可检索。
	IndexUnsupported IndexStatus = "unsupported"
	// IndexFailed 表示提取过程出错，仅标题可检索，可由管理员重建。
	IndexFailed IndexStatus = "failed"
)

// DocumentIndex 是文档当前版本的检索索引记录。
// Tokens 由应用层切词得到，仓储持久化为 tsvector；ContentText 用于展示摘要片段。
type DocumentIndex struct {
	DocumentID  string      `json:"documentId"`
	VersionNo   int         `json:"versionNo"`
	SHA256      string      `json:"sha256"`
	Status      IndexStatus `json:"status"`
	ContentText string      `json:"-"`
	Tokens      []string    `json:"-"`
	IndexedAt   time.Time   `json:"indexedAt"`
}

// SearchQuery 是仓储层执行检索所需的参数。
// TSQuery 非空时走全文索引（tsquery 语法，由切词器生成）；
// TSQuery 为空时退化为标题与正文的大小写不敏感子串匹配（用于单字查询与兜底）。
type SearchQuery struct {
	Raw        string
	Normalized string
	TSQuery    string
	Limit      int
}

// SearchHit 是全文检索的一条文档命中结果。
type SearchHit struct {
	DocumentID     string      `json:"documentId"`
	NodeID         string      `json:"nodeId"`
	NodeName       string      `json:"nodeName"`
	Title          string      `json:"title"`
	DocType        string      `json:"docType"`
	State          State       `json:"state"`
	CurrentVersion int         `json:"currentVersion"`
	UpdatedAt      time.Time   `json:"updatedAt"`
	Snippet        string      `json:"snippet"`
	MatchedIn      string      `json:"matchedIn"`
	IndexStatus    IndexStatus `json:"indexStatus,omitempty"`
	// ContentText 只在仓储与应用层之间传递，用于生成摘要，不直接下发客户端。
	ContentText string `json:"-"`
}
