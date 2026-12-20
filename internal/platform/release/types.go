// Package release 实现 MetaWeave 服务端发布制品的构建、漏洞扫描门禁、
// Ed25519 签名校验、环境提升与回退。制品仓库是本地不可变目录，
// 不依赖远端 registry 或 DEF-046 的元数据包仓库。
package release

const (
	// ManifestFileName 是发布清单文件名。
	ManifestFileName = "release-manifest.json"
	// SignatureFileName 是发布签名的文件名。
	SignatureFileName = "release-signature.json"
	// SBOMFileName 是 CycloneDX SBOM 的文件名。
	SBOMFileName = "sbom.cdx.json"
	// ChecksumsFileName 是制品校验和文件名。
	ChecksumsFileName = "SHA256SUMS"
	// ScanReportFileName 是漏洞扫描报告文件名。
	ScanReportFileName = "scan-report.json"
	// SchemaVersion 是本版本所有 JSON 文档的模式版本。
	SchemaVersion = 1
	// ReleaseName 是制品名称。
	ReleaseName = "metaweave"
	// SignatureAlgorithm 是唯一允许的签名算法。
	SignatureAlgorithm = "ed25519"
	// digestDomain 是规范摘要的域分隔前缀，避免跨协议重放。
	digestDomain = "metaweave-release-v1"
)

// 扫描状态。inspection 只接受 passed 或 skipped；failed/unavailable 只出现在被拒报告里。
const (
	ScanStatusPassed      = "passed"
	ScanStatusFailed      = "failed"
	ScanStatusSkipped     = "skipped"
	ScanStatusUnavailable = "unavailable"
)

// 提升记录的动作类型。
const (
	ActionPromote  = "promote"
	ActionRollback = "rollback"
)

// Manifest 是 release-manifest.json 的结构；签名覆盖该文件的原始字节。
type Manifest struct {
	SchemaVersion   int                `json:"schemaVersion"`
	Name            string             `json:"name"`
	Version         string             `json:"version"`
	Commit          string             `json:"commit"`
	Dirty           bool               `json:"dirty"`
	BuildTime       string             `json:"buildTime"`
	SourceDateEpoch int64              `json:"sourceDateEpoch"`
	GoVersion       string             `json:"goVersion"`
	Platforms       []PlatformArtifact `json:"platforms"`
	SBOM            SBOMRef            `json:"sbom"`
	Scan            ScanSummary        `json:"scan"`
	Checksums       ChecksumsRef       `json:"checksums"`
}

// PlatformArtifact 是单个平台二进制的元数据。
type PlatformArtifact struct {
	Platform   string `json:"platform"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	File       string `json:"file"`
	SHA256     string `json:"sha256"`
	Size       int64  `json:"size"`
	SBOMDigest string `json:"sbomDigest"`
}

// SBOMRef 是 SBOM 文件的元数据。
type SBOMRef struct {
	File        string `json:"file"`
	Format      string `json:"format"`
	SpecVersion string `json:"specVersion"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
}

// ChecksumsRef 是 SHA256SUMS 文件的元数据。
type ChecksumsRef struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

// ScanSummary 是清单中的扫描门禁摘要。
type ScanSummary struct {
	Status           string `json:"status"`
	Tool             string `json:"tool"`
	ToolVersion      string `json:"toolVersion"`
	ReportFile       string `json:"reportFile"`
	ReportSHA256     string `json:"reportSha256"`
	FindingsCount    int    `json:"findingsCount"`
	Reason           string `json:"reason"`
	AllowUnavailable bool   `json:"allowUnavailable"`
}

// ScanFinding 是一条 govulncheck finding 的摘要。
type ScanFinding struct {
	OSV          string   `json:"osv"`
	Summary      string   `json:"summary,omitempty"`
	Aliases      []string `json:"aliases,omitempty"`
	Module       string   `json:"module,omitempty"`
	Version      string   `json:"version,omitempty"`
	Package      string   `json:"package,omitempty"`
	Function     string   `json:"function,omitempty"`
	FixedVersion string   `json:"fixedVersion,omitempty"`
}

// ScanReport 是 scan-report.json 的结构。
type ScanReport struct {
	SchemaVersion    int           `json:"schemaVersion"`
	Status           string        `json:"status"`
	Tool             string        `json:"tool"`
	ToolVersion      string        `json:"toolVersion"`
	Mode             string        `json:"mode"`
	Target           string        `json:"target"`
	Reason           string        `json:"reason"`
	AllowUnavailable bool          `json:"allowUnavailable"`
	Findings         []ScanFinding `json:"findings"`
	FindingsCount    int           `json:"findingsCount"`
	StartedAt        string        `json:"startedAt"`
	FinishedAt       string        `json:"finishedAt"`
	DurationMs       int64         `json:"durationMs"`
}

// Signature 是 release-signature.json 的结构。
type Signature struct {
	SchemaVersion int    `json:"schemaVersion"`
	Algorithm     string `json:"alg"`
	KeyID         string `json:"keyId"`
	Digest        string `json:"digest"`
	Signature     string `json:"signature"`
}

// PromotionRecord 是一次环境提升或回退的历史记录。
type PromotionRecord struct {
	Sequence        int    `json:"sequence"`
	Action          string `json:"action"`
	Version         string `json:"version"`
	PreviousVersion string `json:"previousVersion"`
	ArtifactDigest  string `json:"artifactDigest"`
	SignatureKeyID  string `json:"signatureKeyId"`
	ScanStatus      string `json:"scanStatus"`
	Operator        string `json:"operator"`
	At              string `json:"at"`
	Reason          string `json:"reason,omitempty"`
}

// EnvironmentState 是一个环境的当前版本与历史记录。
type EnvironmentState struct {
	SchemaVersion  int               `json:"schemaVersion"`
	Environment    string            `json:"environment"`
	CurrentVersion string            `json:"currentVersion"`
	CurrentDigest  string            `json:"currentDigest"`
	UpdatedAt      string            `json:"updatedAt"`
	History        []PromotionRecord `json:"history"`
}

// YankRecord 是一条版本撤回记录。
type YankRecord struct {
	Version  string `json:"version"`
	Reason   string `json:"reason"`
	Operator string `json:"operator"`
	At       string `json:"at"`
}

// YankedState 是 yanked.json 的结构。
type YankedState struct {
	SchemaVersion int          `json:"schemaVersion"`
	Yanked        []YankRecord `json:"yanked"`
}

// StatusReport 是 status 命令的输出。
type StatusReport struct {
	SchemaVersion int                `json:"schemaVersion"`
	Environments  []EnvironmentState `json:"environments"`
	Yanked        []YankRecord       `json:"yanked"`
}
