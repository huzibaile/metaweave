// Package metadata 定义核心元数据领域模型。
package metadata

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

// ErrAlreadyExists 表示元数据仓库中的唯一性冲突。
var ErrAlreadyExists = errors.New("metadata already exists")

// ErrNotFound 表示仓库更新或删除未匹配任何行。
var ErrNotFound = errors.New("metadata not found")

// PackageKind 对平台分层中的包进行分类。
type PackageKind string

// 包类型，按从平台内核到客户扩展排序。
const (
	PackageKindKernel            PackageKind = "kernel"
	PackageKindCommon            PackageKind = "common"
	PackageKindIndustry          PackageKind = "industry"
	PackageKindApplication       PackageKind = "application"
	PackageKindCustomerExtension PackageKind = "customer_extension"
)

// Valid 报告包类型是否已注册。
func (k PackageKind) Valid() bool {
	switch k {
	case PackageKindKernel, PackageKindCommon, PackageKindIndustry, PackageKindApplication, PackageKindCustomerExtension:
		return true
	}
	return false
}

// ResourceKind 对资源进行分类。
type ResourceKind string

// 资源类型。
const (
	ResourceKindEntity       ResourceKind = "entity"
	ResourceKindDocument     ResourceKind = "document"
	ResourceKindWorkflowTask ResourceKind = "workflow_task"
)

// Valid 报告资源类型是否已注册。
func (k ResourceKind) Valid() bool {
	switch k {
	case ResourceKindEntity, ResourceKindDocument, ResourceKindWorkflowTask:
		return true
	}
	return false
}

// FieldType 是字段的逻辑数据类型。
type FieldType string

// 元数据和公式求值支持的字段类型。
const (
	FieldTypeString    FieldType = "string"
	FieldTypeText      FieldType = "text"
	FieldTypeInteger   FieldType = "integer"
	FieldTypeDecimal   FieldType = "decimal"
	FieldTypeBoolean   FieldType = "boolean"
	FieldTypeDate      FieldType = "date"
	FieldTypeDateTime  FieldType = "datetime"
	FieldTypeReference FieldType = "reference"
	FieldTypeFormula   FieldType = "formula"
)

// Valid 报告 t 是否为受支持的字段类型。
func (t FieldType) Valid() bool {
	switch t {
	case FieldTypeString, FieldTypeText, FieldTypeInteger, FieldTypeDecimal,
		FieldTypeBoolean, FieldTypeDate, FieldTypeDateTime, FieldTypeReference, FieldTypeFormula:
		return true
	}
	return false
}

// RelationKind 是关系的语义类型。
type RelationKind string

// 关系类型。master_detail 通过明细资源上的必需引用字段
// （所有者字段）将明细资源绑定到其主资源。
const (
	RelationKindReference    RelationKind = "reference"
	RelationKindMasterDetail RelationKind = "master_detail"
	// RelationKindSelf 是旧式自关联（源等于目标）。它没有
	// 运行时语义；保留它是为了让现有 manifest 保持有效。
	RelationKindSelf RelationKind = "self"
)

// Valid 报告 k 是否为已注册的关系类型。
func (k RelationKind) Valid() bool {
	switch k {
	case RelationKindReference, RelationKindMasterDetail, RelationKindSelf:
		return true
	}
	return false
}

// Package 是元数据和扩展的可安装单元。
type Package struct {
	ID          string
	Namespace   string
	Name        string
	Kind        PackageKind
	Description string
	Version     string
	// DisabledAt 标记经安装服务停用的包；nil 值表示包处于活动状态。
	// 已停用的包在运行时采用失败关闭策略，
	// 但保留其数据和已发布元数据。
	DisabledAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Resource 是由元数据描述的逻辑业务对象。
type Resource struct {
	ID          string
	PackageID   string
	LogicalID   string
	Name        string
	Kind        ResourceKind
	Description string
	Label       string
	PluralLabel string
	// Deprecated 标记已进入删除观察期；只有上一发布快照中
	// 已标记的资源才允许在升级清单中显式删除。
	Deprecated bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Field 是属于某个资源的逻辑字段。
type Field struct {
	ID                  string
	ResourceID          string
	LogicalID           string
	Name                string
	Label               string
	FieldType           FieldType
	Required            bool
	Unique              bool
	Indexed             bool
	DefaultValue        string
	Formula             string
	ReferenceResourceID string
	// ReadPermission/WritePermission 是字段级动作名；为空表示
	// 不附加字段级限制。非空时由文档服务按主体授权判定。
	ReadPermission  string
	WritePermission string
	SortOrder       int
	// Deprecated 标记已进入删除观察期；只有上一发布快照中
	// 已标记的字段才允许在升级清单中显式删除。
	Deprecated bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Relation 定义两个资源之间的关联。OwnerField 仅对
// master_detail 关系设置，用于指定目标资源上的
// 必需引用字段。
type Relation struct {
	ID               string
	PackageID        string
	Name             string
	SourceResourceID string
	TargetResourceID string
	Kind             RelationKind
	OwnerField       string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Revision 是发布时包元数据的不可变快照。
type Revision struct {
	ID        string
	PackageID string
	Version   string
	Snapshot  map[string]any
	// ManifestDigest 是规范安装 manifest JSON 的 SHA-256；
	// 对于在 manifest 安装流程之外创建的修订为空。
	ManifestDigest string
	CreatedAt      time.Time
	CreatedBy      string
}

// PublishRecord 跟踪一次发布事件。
type PublishRecord struct {
	ID          string
	PackageID   string
	RevisionID  string
	Version     string
	PublishedAt time.Time
	PublishedBy string
}

// InstallOperation 枚举记录在安装日志中的
// 包生命周期操作（ADR-024）。
type InstallOperation string

// 记录在 mw_package_install 上的安装操作。
const (
	InstallOpInstall    InstallOperation = "install"
	InstallOpUpgrade    InstallOperation = "upgrade"
	InstallOpRollback   InstallOperation = "rollback"
	InstallOpDeactivate InstallOperation = "deactivate"
	InstallOpReactivate InstallOperation = "reactivate"
)

// InstallOutcome 是一条日志条目的结果。
type InstallOutcome string

// 安装结果。
const (
	InstallOutcomeSuccess InstallOutcome = "success"
	InstallOutcomeFailed  InstallOutcome = "failed"
)

// InstallRecord 是包操作日志中的一条仅追加条目。
type InstallRecord struct {
	ID          string
	PackageID   string
	Operation   InstallOperation
	FromVersion string
	ToVersion   string
	RevisionID  string
	Outcome     InstallOutcome
	Message     string
	CreatedAt   time.Time
}

// PublishedPackage 保存包当前已发布的元数据。
type PublishedPackage struct {
	Package   Package
	Revision  Revision
	Resources []Resource
	Fields    []Field
	Relations []Relation
}

// identifierPattern 匹配 SQL 安全标识符：以小写字母开头，
// 后跟小写字母、数字或下划线，最长 48 个字符。逻辑
// ID 会成为物理表和列名，因此引号、空格和连字符
// 会被拒绝而非转义。
var identifierPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

// ValidateIdentifier 报告 value 是否为安全的逻辑标识符。
func ValidateIdentifier(kind, value string) error {
	if !identifierPattern.MatchString(value) {
		return fmt.Errorf("%s %q must match %s", kind, value, identifierPattern.String())
	}
	return nil
}

// PhysicalTableName 返回资源对应的确定性物理表名（ADR-019）。
func PhysicalTableName(namespace, resourceLogicalID string) string {
	return fmt.Sprintf("mw_doc_%s_%s", namespace, resourceLogicalID)
}
