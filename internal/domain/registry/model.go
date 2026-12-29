// Package registry 定义私有包仓库的领域模型、标识校验与 Ed25519 清单验签。
//
// 这里的签名口径与 ADR-043 一致：签名对象是 metadata.Manifest 去掉 Signature
// 后的规范 JSON（Manifest.CanonicalBytes），算法仅 Ed25519，签名与公钥均为
// 标准 Base64。本包不执行包内容，也不扩展 manifest 结构。
package registry

import (
	"errors"
	"time"
)

const (
	// DefaultMaxManifestBytes 是清单（原始 JSON）的默认大小上限。
	DefaultMaxManifestBytes int64 = 1 << 20
	// DefaultMaxArchiveBytes 与既有安装入口的 MaxPackageArchiveBytes 对齐。
	DefaultMaxArchiveBytes int64 = 10 << 20
	// HardMaxManifestBytes / HardMaxArchiveBytes 是服务端允许配置的硬上限。
	// 迁移中的 CHECK 约束与之对应。
	HardMaxManifestBytes int64 = 1 << 20
	HardMaxArchiveBytes  int64 = 16 << 20

	// MaxYankReasonBytes 是 yank 原因的最大字节数。
	MaxYankReasonBytes = 1024
	// MaxKeyIDLength 是签名 key id 的最大长度。
	MaxKeyIDLength = 128

	// 元数据列表分页默认值与上限。
	DefaultPackageListLimit = 50
	DefaultVersionListLimit = 100
	MaxListLimit            = 200
)

// 权限动作名。Authorizer 按这些动作判定；未注入 Authorizer 时，通过 HTTP
// 认证的主体可以执行全部动作（仅供单机/开发部署）。
const (
	ActionRead    = "registry.read"
	ActionPublish = "registry.publish"
	ActionYank    = "registry.yank"
	ActionKey     = "registry.key.manage"
)

// 领域错误。适配层用 errors.Is 映射 HTTP 状态码。
var (
	ErrInvalidInput      = errors.New("registry: invalid input")
	ErrUnauthenticated   = errors.New("registry: authentication required")
	ErrForbidden         = errors.New("registry: permission denied")
	ErrNotFound          = errors.New("registry: not found")
	ErrConflict          = errors.New("registry: conflict")
	ErrYanked            = errors.New("registry: artifact is yanked")
	ErrSignatureRequired = errors.New("registry: manifest signature is required")
	ErrInvalidSignature  = errors.New("registry: manifest signature verification failed")
	ErrUntrustedKey      = errors.New("registry: signature key is not trusted")
	ErrKeyRevoked        = errors.New("registry: signature key is revoked")
	ErrKeyConflict       = errors.New("registry: key conflicts with an existing key")
	ErrTooLarge          = errors.New("registry: payload too large")
	ErrIntegrity         = errors.New("registry: stored artifact failed integrity verification")
)

// Status 是制品（版本）状态。active 可拉取；yanked 不可拉取且不可覆盖。
type Status string

const (
	StatusActive Status = "active"
	StatusYanked Status = "yanked"
)

// KeyStatus 是注册表信任 key 的状态。revoked 后不能用于新发布，也不能再拉取
// 由其签名的制品。
type KeyStatus string

const (
	KeyActive  KeyStatus = "active"
	KeyRevoked KeyStatus = "revoked"
)

// Artifact 是一个 (namespace, name, version) 的不可变制品。
// Archive 只在 GetArchive / Publish 创建成功的返回值里填充，列表与元数据不携带。
type Artifact struct {
	Namespace      string     `json:"namespace"`
	Name           string     `json:"name"`
	Version        string     `json:"version"`
	Kind           string     `json:"kind"`
	SHA256         string     `json:"sha256"`
	Size           int64      `json:"size"`
	ManifestDigest string     `json:"manifestDigest"`
	SignatureKeyID string     `json:"signatureKeyId"`
	Manifest       []byte     `json:"-"`
	Archive        []byte     `json:"-"`
	Status         Status     `json:"status"`
	PublishedBy    string     `json:"publishedBy"`
	PublishedAt    time.Time  `json:"publishedAt"`
	YankedAt       *time.Time `json:"yankedAt,omitempty"`
	YankReason     string     `json:"yankReason,omitempty"`
}

// Key 是注册表可管理的签名信任公钥。Bootstrap 选项传入、尚无数据库记录且未被
// 吊销的 key 不出现在 Key 列表中。
type Key struct {
	KeyID           string     `json:"keyId"`
	PublicKeyBase64 string     `json:"publicKeyBase64"`
	Status          KeyStatus  `json:"status"`
	CreatedAt       time.Time  `json:"createdAt"`
	RevokedAt       *time.Time `json:"revokedAt,omitempty"`
}

// AuditEntry 写入 mw_package_registry_audit。
type AuditEntry struct {
	Namespace string
	Name      string
	Version   string
	Action    string
	Actor     string
	Detail    map[string]any
	CreatedAt time.Time
}

// ListFilter 是元数据列表过滤条件。NamespacePrefix/NamePrefix 都是区分大小写的
// 规范小写前缀过滤；IncludeYanked=false 时仅返回 active 版本。
type ListFilter struct {
	NamespacePrefix string
	NamePrefix      string
	IncludeYanked   bool
	Limit           int
	Offset          int
}

// PackageSummary 是包级列表项，只含元数据。
type PackageSummary struct {
	Namespace         string     `json:"namespace"`
	Name              string     `json:"name"`
	LatestVersion     string     `json:"latestVersion,omitempty"`
	LatestPublishedAt *time.Time `json:"latestPublishedAt,omitempty"`
	Versions          int        `json:"versions"`
	YankedVersions    int        `json:"yankedVersions"`
}

// PackageList 是 GET /registry/packages 的返回结构。
type PackageList struct {
	Packages []PackageSummary `json:"packages"`
	Total    int              `json:"total"`
	Limit    int              `json:"limit"`
	Offset   int              `json:"offset"`
}

// VersionList 是 GET /registry/packages/{namespace}/{name} 的返回结构。
// 每个版本仅含元数据，不含 manifest 与 archive。
type VersionList struct {
	Namespace string     `json:"namespace"`
	Name      string     `json:"name"`
	Versions  []Artifact `json:"versions"`
	Total     int        `json:"total"`
	Limit     int        `json:"limit"`
	Offset    int        `json:"offset"`
}
