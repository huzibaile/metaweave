// Package registry 实现私有包仓库的用例服务：清单验签、不可变发布、yank、
// 元数据列表、拉取与信任 key 管理。服务端不执行包内容。
package registry

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domain "github.com/huzibaile/metaweave/internal/domain/registry"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

// PublishRequest 是发布输入。Manifest 是含 signature 的完整 manifest JSON；
// Archive 是原始包文件字节（包格式见 archive.go）。
type PublishRequest struct {
	Manifest []byte
	Archive  []byte
}

// Limits 是当前服务生效的大小上限（字节）。
type Limits struct {
	ManifestBytes int64 `json:"manifestBytes"`
	ArchiveBytes  int64 `json:"archiveBytes"`
}

// Authorizer 判定 actor 是否能对 (namespace, name) 执行 action。
// namespace/name 在包级操作上为空或过滤前缀；返回 nil 允许，返回错误拒绝。
type Authorizer interface {
	Authorize(ctx context.Context, actor, action, namespace, name string) error
}

// Store 是注册表持久化接口。列表只返回元数据（不要求填充 Manifest/Archive）。
// 若 Store 实现 dbtx.TxRunner，服务会在同一事务内执行发布、yank 与审计。
type Store interface {
	GetArtifact(ctx context.Context, namespace, name, version string) (*domain.Artifact, error)
	GetArchive(ctx context.Context, namespace, name, version string) ([]byte, error)
	CreateArtifact(ctx context.Context, artifact *domain.Artifact) error
	// UpdateStatus 条件更新状态；from 不匹配时不更新并返回 false。
	UpdateStatus(ctx context.Context, namespace, name, version string, from, to domain.Status, yankedAt *time.Time, yankReason string) (bool, error)
	// ListArtifacts 返回满足命名空间/包名前缀与 includeYanked 过滤的全部元数据；
	// 排序与分页由服务层完成。
	ListArtifacts(ctx context.Context, filter domain.ListFilter) ([]domain.Artifact, error)
	GetKey(ctx context.Context, keyID string) (*domain.Key, error)
	CreateKey(ctx context.Context, key *domain.Key) error
	// RevokeKey 条件把 active key 置为 revoked；不存在或非 active 时返回 false。
	RevokeKey(ctx context.Context, keyID string, revokedAt time.Time) (bool, error)
	ListKeys(ctx context.Context) ([]domain.Key, error)
	AppendAudit(ctx context.Context, entry *domain.AuditEntry) error
}

// Option 配置 Service。
type Option func(*Service)

// Service 是私有包仓库用例实现。
type Service struct {
	store         Store
	trustedKeys   map[string]ed25519.PublicKey
	authorizer    Authorizer
	manifestLimit int64
	archiveLimit  int64
	now           func() time.Time
}

// WithTrustedKeys 注入 bootstrap 信任公钥（keyID -> 32 字节 Ed25519 公钥）。
// 公钥被复制；长度不合法的条目会被忽略（永不匹配）。Bootstrap key 与数据库
// mw_package_registry_key 合并解析：数据库 revoked 优先，同 keyID 公钥不一致
// 在发布/拉取时按完整性错误拒绝。
func WithTrustedKeys(keys map[string]ed25519.PublicKey) Option {
	return func(s *Service) {
		s.trustedKeys = make(map[string]ed25519.PublicKey, len(keys))
		for keyID, publicKey := range keys {
			if len(publicKey) != ed25519.PublicKeySize {
				continue
			}
			s.trustedKeys[keyID] = append(ed25519.PublicKey(nil), publicKey...)
		}
	}
}

// WithAuthorizer 注入权限判定器。未注入时，已认证 actor 可执行全部动作。
func WithAuthorizer(authorizer Authorizer) Option {
	return func(s *Service) { s.authorizer = authorizer }
}

// WithLimits 设置 manifest 与 archive 大小上限（<=0 使用默认值，超过硬上限
// 则钳制到硬上限：manifest 1 MiB，archive 16 MiB）。
func WithLimits(manifestBytes, archiveBytes int64) Option {
	return func(s *Service) {
		switch {
		case manifestBytes <= 0:
			s.manifestLimit = domain.DefaultMaxManifestBytes
		case manifestBytes > domain.HardMaxManifestBytes:
			s.manifestLimit = domain.HardMaxManifestBytes
		default:
			s.manifestLimit = manifestBytes
		}
		switch {
		case archiveBytes <= 0:
			s.archiveLimit = domain.DefaultMaxArchiveBytes
		case archiveBytes > domain.HardMaxArchiveBytes:
			s.archiveLimit = domain.HardMaxArchiveBytes
		default:
			s.archiveLimit = archiveBytes
		}
	}
}

// WithClock 替换时钟（主要供测试固定时间戳）。
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// NewService 创建注册表服务。store 不能为 nil。
func NewService(store Store, opts ...Option) *Service {
	if store == nil {
		panic("registry: nil store")
	}
	s := &Service{
		store:         store,
		trustedKeys:   make(map[string]ed25519.PublicKey),
		manifestLimit: domain.DefaultMaxManifestBytes,
		archiveLimit:  domain.DefaultMaxArchiveBytes,
		now:           func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Limits 返回生效的大小上限，供 HTTP 层限制请求体。
func (s *Service) Limits() Limits {
	return Limits{ManifestBytes: s.manifestLimit, ArchiveBytes: s.archiveLimit}
}

func (s *Service) requireActor(actor string) error {
	if strings.TrimSpace(actor) == "" {
		return domain.ErrUnauthenticated
	}
	return nil
}

func (s *Service) authorize(ctx context.Context, actor, action, namespace, name string) error {
	if err := s.requireActor(actor); err != nil {
		return err
	}
	if s.authorizer == nil {
		return nil
	}
	err := s.authorizer.Authorize(ctx, actor, action, namespace, name)
	if err == nil {
		return nil
	}
	if errors.Is(err, domain.ErrForbidden) {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%w: %v", domain.ErrForbidden, err)
}

func (s *Service) timestamp() time.Time {
	return s.now().UTC()
}

// resolveTrustedKey 合并 bootstrap 与数据库 key，并执行吊销检查。
func (s *Service) resolveTrustedKey(ctx context.Context, keyID string) (ed25519.PublicKey, error) {
	bootstrap, hasBootstrap := s.trustedKeys[keyID]
	stored, err := s.store.GetKey(ctx, keyID)
	switch {
	case err == nil:
		if stored.Status == domain.KeyRevoked {
			return nil, fmt.Errorf("%w: key %q", domain.ErrKeyRevoked, keyID)
		}
		if stored.Status != domain.KeyActive {
			return nil, fmt.Errorf("%w: repository key %q has unknown status %q", domain.ErrIntegrity, keyID, stored.Status)
		}
		publicKey, decodeErr := domain.DecodePublicKey(stored.PublicKeyBase64)
		if decodeErr != nil {
			return nil, fmt.Errorf("%w: repository key %q is invalid: %v", domain.ErrIntegrity, keyID, decodeErr)
		}
		if hasBootstrap && !bytes.Equal(bootstrap, publicKey) {
			return nil, fmt.Errorf("%w: repository key %q conflicts with bootstrap trust", domain.ErrIntegrity, keyID)
		}
		return publicKey, nil
	case errors.Is(err, domain.ErrNotFound):
		if hasBootstrap {
			return bootstrap, nil
		}
		return nil, fmt.Errorf("%w: key %q", domain.ErrUntrustedKey, keyID)
	default:
		return nil, err
	}
}

func (s *Service) verifyManifest(ctx context.Context, manifest *domainmeta.Manifest) error {
	if manifest.Signature == nil {
		return domain.ErrSignatureRequired
	}
	publicKey, err := s.resolveTrustedKey(ctx, manifest.Signature.KeyID)
	if err != nil {
		return err
	}
	return domain.VerifyManifestSignature(manifest, publicKey)
}

// loadVerifiedManifest 在读取路径重新验证存储清单的摘要、坐标、签名与当前 key
// 信任状态，防止数据库内容被替换或篡改。
func (s *Service) loadVerifiedManifest(ctx context.Context, artifact *domain.Artifact) (*domainmeta.Manifest, error) {
	if len(artifact.Manifest) == 0 {
		return nil, fmt.Errorf("%w: stored manifest is missing", domain.ErrIntegrity)
	}
	var manifest domainmeta.Manifest
	if err := json.Unmarshal(artifact.Manifest, &manifest); err != nil {
		return nil, fmt.Errorf("%w: stored manifest is not valid JSON: %v", domain.ErrIntegrity, err)
	}
	if err := manifest.Validate(); err != nil {
		return nil, fmt.Errorf("%w: stored manifest is invalid: %v", domain.ErrIntegrity, err)
	}
	digest, err := domain.ManifestDigest(&manifest)
	if err != nil {
		return nil, fmt.Errorf("%w: stored manifest digest: %v", domain.ErrIntegrity, err)
	}
	if digest != artifact.ManifestDigest {
		return nil, fmt.Errorf("%w: stored manifest digest mismatch", domain.ErrIntegrity)
	}
	if manifest.Namespace != artifact.Namespace || manifest.Name != artifact.Name ||
		manifest.Version != artifact.Version || string(manifest.PackageKind) != artifact.Kind {
		return nil, fmt.Errorf("%w: stored manifest identity does not match artifact row", domain.ErrIntegrity)
	}
	if manifest.Signature == nil {
		return nil, fmt.Errorf("%w: stored manifest has no signature", domain.ErrIntegrity)
	}
	if manifest.Signature.KeyID != artifact.SignatureKeyID {
		return nil, fmt.Errorf("%w: stored manifest keyId does not match artifact row", domain.ErrIntegrity)
	}
	publicKey, err := s.resolveTrustedKey(ctx, manifest.Signature.KeyID)
	if err != nil {
		return nil, err
	}
	if err := domain.VerifyManifestSignature(&manifest, publicKey); err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrIntegrity, err)
	}
	return &manifest, nil
}

// Publish 校验并不可变地发布一个制品版本。返回 (artifact, created, error)：
// 首次创建 created=true；同版本同 archive sha256 且同 manifest digest 的重复
// 发布幂等返回已有元数据且 created=false；内容不同或版本已 yank 返回
// ErrConflict。已 yank 的版本永不接受覆盖。
func (s *Service) Publish(ctx context.Context, actor string, req PublishRequest) (*domain.Artifact, bool, error) {
	if err := s.requireActor(actor); err != nil {
		return nil, false, err
	}
	if len(req.Manifest) == 0 {
		return nil, false, fmt.Errorf("%w: manifest is required", domain.ErrInvalidInput)
	}
	if int64(len(req.Manifest)) > s.manifestLimit {
		return nil, false, fmt.Errorf("%w: manifest exceeds %d bytes", domain.ErrTooLarge, s.manifestLimit)
	}
	if len(req.Archive) == 0 {
		return nil, false, fmt.Errorf("%w: archive is required", domain.ErrInvalidInput)
	}
	if int64(len(req.Archive)) > s.archiveLimit {
		return nil, false, fmt.Errorf("%w: archive exceeds %d bytes", domain.ErrTooLarge, s.archiveLimit)
	}
	var manifest domainmeta.Manifest
	if err := json.Unmarshal(req.Manifest, &manifest); err != nil {
		return nil, false, fmt.Errorf("%w: manifest is not valid JSON: %v", domain.ErrInvalidInput, err)
	}
	if err := manifest.Validate(); err != nil {
		return nil, false, fmt.Errorf("%w: %v", domain.ErrInvalidInput, err)
	}
	// 领域层比通用 metadata 校验更严格：规范小写坐标与完整 SemVer 预发布语法。
	if err := domain.ValidateIdentity(manifest.Namespace, manifest.Name, manifest.Version); err != nil {
		return nil, false, err
	}
	if err := s.authorize(ctx, actor, domain.ActionPublish, manifest.Namespace, manifest.Name); err != nil {
		return nil, false, err
	}
	if manifest.Signature == nil {
		return nil, false, domain.ErrSignatureRequired
	}
	if err := s.verifyManifest(ctx, &manifest); err != nil {
		return nil, false, err
	}
	storedManifest, err := domain.MarshalCanonicalArtifactManifest(&manifest)
	if err != nil {
		return nil, false, err
	}
	if err := verifyArchiveBinding(&manifest, storedManifest, req.Archive); err != nil {
		return nil, false, err
	}
	manifestDigest, err := domain.ManifestDigest(&manifest)
	if err != nil {
		return nil, false, err
	}
	archiveDigest := domain.ArchiveSHA256(req.Archive)
	now := s.timestamp()
	artifact := &domain.Artifact{
		Namespace:      manifest.Namespace,
		Name:           manifest.Name,
		Version:        manifest.Version,
		Kind:           string(manifest.PackageKind),
		SHA256:         archiveDigest,
		Size:           int64(len(req.Archive)),
		ManifestDigest: manifestDigest,
		SignatureKeyID: manifest.Signature.KeyID,
		Manifest:       storedManifest,
		Archive:        append([]byte(nil), req.Archive...),
		Status:         domain.StatusActive,
		PublishedBy:    actor,
		PublishedAt:    now,
	}
	var (
		result  *domain.Artifact
		created bool
		race    bool
	)
	err = dbtx.RunInTxOn(ctx, s.store, func(txCtx context.Context) error {
		existing, getErr := s.store.GetArtifact(txCtx, artifact.Namespace, artifact.Name, artifact.Version)
		switch {
		case getErr == nil:
			if existing.Status == domain.StatusYanked {
				return fmt.Errorf("%w: version %s/%s@%s is yanked and cannot be overwritten", domain.ErrConflict, artifact.Namespace, artifact.Name, artifact.Version)
			}
			if existing.SHA256 == archiveDigest && existing.ManifestDigest == manifestDigest {
				result = existing
				created = false
				return s.appendAudit(txCtx, artifact, actor, "registry.publish", publishAuditDetail(artifact, now, true))
			}
			return fmt.Errorf("%w: version %s/%s@%s already exists with different content", domain.ErrConflict, artifact.Namespace, artifact.Name, artifact.Version)
		case errors.Is(getErr, domain.ErrNotFound):
			// 继续创建；唯一键冲突由 CreateArtifact 返回 ErrConflict。
		default:
			return getErr
		}
		if createErr := s.store.CreateArtifact(txCtx, artifact); createErr != nil {
			if errors.Is(createErr, domain.ErrConflict) {
				race = true
				return nil
			}
			return createErr
		}
		result = artifact
		created = true
		return s.appendAudit(txCtx, artifact, actor, "registry.publish", publishAuditDetail(artifact, now, false))
	})
	if err != nil {
		return nil, false, err
	}
	if race {
		// 另一个并发发布先提交了同版本；重读并按相同幂等/冲突规则裁决。
		existing, getErr := s.store.GetArtifact(ctx, artifact.Namespace, artifact.Name, artifact.Version)
		if getErr != nil {
			return nil, false, getErr
		}
		if existing.Status == domain.StatusYanked {
			return nil, false, fmt.Errorf("%w: version %s/%s@%s is yanked and cannot be overwritten", domain.ErrConflict, artifact.Namespace, artifact.Name, artifact.Version)
		}
		if existing.SHA256 == archiveDigest && existing.ManifestDigest == manifestDigest {
			if auditErr := s.appendAudit(ctx, artifact, actor, "registry.publish", publishAuditDetail(artifact, now, true)); auditErr != nil {
				// 制品已由并发请求成功提交；此请求是幂等重放，审计写失败不改变成功结果。
				_ = auditErr
			}
			return existing, false, nil
		}
		return nil, false, fmt.Errorf("%w: version %s/%s@%s already exists with different content", domain.ErrConflict, artifact.Namespace, artifact.Name, artifact.Version)
	}
	return result, created, nil
}

func publishAuditDetail(artifact *domain.Artifact, at time.Time, idempotent bool) map[string]any {
	return map[string]any{
		"sha256":         artifact.SHA256,
		"size":           artifact.Size,
		"manifestDigest": artifact.ManifestDigest,
		"signatureKeyId": artifact.SignatureKeyID,
		"idempotent":     idempotent,
		"at":             at.Format(time.RFC3339Nano),
	}
}

func (s *Service) appendAudit(ctx context.Context, artifact *domain.Artifact, actor, action string, detail map[string]any) error {
	return s.store.AppendAudit(ctx, &domain.AuditEntry{
		Namespace: artifact.Namespace,
		Name:      artifact.Name,
		Version:   artifact.Version,
		Action:    action,
		Actor:     actor,
		Detail:    detail,
		CreatedAt: s.timestamp(),
	})
}

// GetManifest 返回 active 制品的元数据与可安装的完整（含签名）manifest JSON。
// yank 返回 ErrYanked；key 已吊销或不再受信返回 ErrKeyRevoked/ErrUntrustedKey。
func (s *Service) GetManifest(ctx context.Context, actor, namespace, name, version string) (*domain.Artifact, error) {
	if err := domain.ValidateIdentity(namespace, name, version); err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, actor, domain.ActionRead, namespace, name); err != nil {
		return nil, err
	}
	artifact, err := s.store.GetArtifact(ctx, namespace, name, version)
	if err != nil {
		return nil, err
	}
	if artifact.Status == domain.StatusYanked {
		return nil, fmt.Errorf("%w: %s/%s@%s", domain.ErrYanked, namespace, name, version)
	}
	if artifact.Status != domain.StatusActive {
		return nil, fmt.Errorf("%w: stored artifact has unknown status %q", domain.ErrIntegrity, artifact.Status)
	}
	if _, err := s.loadVerifiedManifest(ctx, artifact); err != nil {
		return nil, err
	}
	return artifact, nil
}

// GetArchive 返回 active 制品的元数据与 archive 原始字节，并在读取时校验
// manifest 签名、archive SHA-256 与 size。结果中的 Archive 字段已填充。
func (s *Service) GetArchive(ctx context.Context, actor, namespace, name, version string) (*domain.Artifact, error) {
	if err := domain.ValidateIdentity(namespace, name, version); err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, actor, domain.ActionRead, namespace, name); err != nil {
		return nil, err
	}
	artifact, err := s.store.GetArtifact(ctx, namespace, name, version)
	if err != nil {
		return nil, err
	}
	if artifact.Status == domain.StatusYanked {
		return nil, fmt.Errorf("%w: %s/%s@%s", domain.ErrYanked, namespace, name, version)
	}
	if artifact.Status != domain.StatusActive {
		return nil, fmt.Errorf("%w: stored artifact has unknown status %q", domain.ErrIntegrity, artifact.Status)
	}
	if _, err := s.loadVerifiedManifest(ctx, artifact); err != nil {
		return nil, err
	}
	archive, err := s.store.GetArchive(ctx, namespace, name, version)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, fmt.Errorf("%w: stored archive is missing", domain.ErrIntegrity)
		}
		return nil, err
	}
	if int64(len(archive)) != artifact.Size || domain.ArchiveSHA256(archive) != artifact.SHA256 {
		return nil, fmt.Errorf("%w: stored archive size or SHA-256 does not match metadata", domain.ErrIntegrity)
	}
	artifact.Archive = archive
	return artifact, nil
}

func normalizePaging(filter domain.ListFilter, defaultLimit int) (limit, offset int) {
	limit, offset = filter.Limit, filter.Offset
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > domain.MaxListLimit {
		limit = domain.MaxListLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func validateListFilter(filter domain.ListFilter) error {
	if filter.NamespacePrefix != "" {
		if len(filter.NamespacePrefix) > 48 {
			return fmt.Errorf("%w: invalid namespace prefix", domain.ErrInvalidInput)
		}
		for i, r := range filter.NamespacePrefix {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9' && i > 0) || (r == '_' && i > 0) {
				continue
			}
			return fmt.Errorf("%w: invalid namespace prefix %q", domain.ErrInvalidInput, filter.NamespacePrefix)
		}
	}
	if filter.NamePrefix != "" {
		if len(filter.NamePrefix) > 128 {
			return fmt.Errorf("%w: invalid name prefix", domain.ErrInvalidInput)
		}
		for i, r := range filter.NamePrefix {
			alnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
			allowed := alnum || (i > 0 && (r == '.' || r == '_' || r == '-'))
			if !allowed {
				return fmt.Errorf("%w: invalid name prefix %q", domain.ErrInvalidInput, filter.NamePrefix)
			}
		}
		if strings.Contains(filter.NamePrefix, "..") {
			return fmt.Errorf("%w: invalid name prefix %q", domain.ErrInvalidInput, filter.NamePrefix)
		}
	}
	return nil
}

// ListPackages 返回按 (namespace, name) 聚合的包摘要元数据。Prefix 过滤为规范
// 小写前缀；includeYanked 控制 yanked 版本是否参与计数与列表。摘要的
// LatestVersion 只在 active 版本中选取（全部 yank 时为空）。
func (s *Service) ListPackages(ctx context.Context, actor string, filter domain.ListFilter) (*domain.PackageList, error) {
	if err := s.authorize(ctx, actor, domain.ActionRead, filter.NamespacePrefix, filter.NamePrefix); err != nil {
		return nil, err
	}
	if err := validateListFilter(filter); err != nil {
		return nil, err
	}
	limit, offset := normalizePaging(filter, domain.DefaultPackageListLimit)
	artifacts, err := s.store.ListArtifacts(ctx, domain.ListFilter{
		NamespacePrefix: filter.NamespacePrefix,
		NamePrefix:      filter.NamePrefix,
		IncludeYanked:   filter.IncludeYanked,
	})
	if err != nil {
		return nil, err
	}
	type group struct {
		summary domain.PackageSummary
		any     bool
	}
	groups := make(map[string]*group)
	for _, artifact := range artifacts {
		if filter.NamespacePrefix != "" && !strings.HasPrefix(artifact.Namespace, filter.NamespacePrefix) {
			continue
		}
		if filter.NamePrefix != "" && !strings.HasPrefix(artifact.Name, filter.NamePrefix) {
			continue
		}
		if !filter.IncludeYanked && artifact.Status == domain.StatusYanked {
			continue
		}
		key := artifact.Namespace + "\x00" + artifact.Name
		g := groups[key]
		if g == nil {
			g = &group{summary: domain.PackageSummary{Namespace: artifact.Namespace, Name: artifact.Name}}
			groups[key] = g
		}
		g.summary.Versions++
		if artifact.Status == domain.StatusYanked {
			g.summary.YankedVersions++
			continue
		}
		if g.summary.LatestVersion == "" || domain.CompareVersion(artifact.Version, g.summary.LatestVersion) > 0 {
			g.summary.LatestVersion = artifact.Version
			publishedAt := artifact.PublishedAt
			g.summary.LatestPublishedAt = &publishedAt
		}
	}
	summaries := make([]domain.PackageSummary, 0, len(groups))
	for _, g := range groups {
		summaries = append(summaries, g.summary)
	}
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].Namespace != summaries[j].Namespace {
			return summaries[i].Namespace < summaries[j].Namespace
		}
		return summaries[i].Name < summaries[j].Name
	})
	total := len(summaries)
	if offset >= total {
		summaries = summaries[:0]
	} else {
		end := offset + limit
		if end > total {
			end = total
		}
		summaries = summaries[offset:end]
	}
	return &domain.PackageList{Packages: summaries, Total: total, Limit: limit, Offset: offset}, nil
}

// ListVersions 返回某个包的版本元数据列表（按 SemVer 降序，不含 manifest/archive）。
func (s *Service) ListVersions(ctx context.Context, actor, namespace, name string, filter domain.ListFilter) (*domain.VersionList, error) {
	if err := domain.ValidateNamespace(namespace); err != nil {
		return nil, err
	}
	if err := domain.ValidateName(name); err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, actor, domain.ActionRead, namespace, name); err != nil {
		return nil, err
	}
	limit, offset := normalizePaging(filter, domain.DefaultVersionListLimit)
	artifacts, err := s.store.ListArtifacts(ctx, domain.ListFilter{
		NamespacePrefix: namespace,
		NamePrefix:      name,
		IncludeYanked:   filter.IncludeYanked,
	})
	if err != nil {
		return nil, err
	}
	versions := make([]domain.Artifact, 0)
	for _, artifact := range artifacts {
		if artifact.Namespace != namespace || artifact.Name != name {
			continue
		}
		if !filter.IncludeYanked && artifact.Status == domain.StatusYanked {
			continue
		}
		artifact.Manifest = nil
		artifact.Archive = nil
		versions = append(versions, artifact)
	}
	sort.Slice(versions, func(i, j int) bool {
		if cmp := domain.CompareVersion(versions[i].Version, versions[j].Version); cmp != 0 {
			return cmp > 0
		}
		return versions[i].PublishedAt.After(versions[j].PublishedAt)
	})
	total := len(versions)
	if offset >= total {
		versions = versions[:0]
	} else {
		end := offset + limit
		if end > total {
			end = total
		}
		versions = versions[offset:end]
	}
	return &domain.VersionList{
		Namespace: namespace,
		Name:      name,
		Versions:  versions,
		Total:     total,
		Limit:     limit,
		Offset:    offset,
	}, nil
}

// Yank 将版本标记为 yanked（幂等）。yanked 制品不可拉取、不可被覆盖。
func (s *Service) Yank(ctx context.Context, actor, namespace, name, version, reason string) (*domain.Artifact, error) {
	if err := domain.ValidateIdentity(namespace, name, version); err != nil {
		return nil, err
	}
	if len(reason) > domain.MaxYankReasonBytes {
		return nil, fmt.Errorf("%w: yank reason exceeds %d bytes", domain.ErrInvalidInput, domain.MaxYankReasonBytes)
	}
	if err := s.authorize(ctx, actor, domain.ActionYank, namespace, name); err != nil {
		return nil, err
	}
	now := s.timestamp()
	var result *domain.Artifact
	err := dbtx.RunInTxOn(ctx, s.store, func(txCtx context.Context) error {
		artifact, err := s.store.GetArtifact(txCtx, namespace, name, version)
		if err != nil {
			return err
		}
		if artifact.Status == domain.StatusYanked {
			result = artifact
			return s.appendAudit(txCtx, artifact, actor, "registry.yank", map[string]any{"idempotent": true, "reason": artifact.YankReason})
		}
		changed, err := s.store.UpdateStatus(txCtx, namespace, name, version, domain.StatusActive, domain.StatusYanked, &now, reason)
		if err != nil {
			return err
		}
		updated, err := s.store.GetArtifact(txCtx, namespace, name, version)
		if err != nil {
			return err
		}
		if !changed && updated.Status != domain.StatusYanked {
			return fmt.Errorf("%w: version %s/%s@%s changed concurrently", domain.ErrConflict, namespace, name, version)
		}
		result = updated
		return s.appendAudit(txCtx, updated, actor, "registry.yank", map[string]any{"idempotent": !changed, "reason": reason})
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Unyank 恢复一个版本为 active（幂等）。version 仍保留原发布日期与不可变内容。
func (s *Service) Unyank(ctx context.Context, actor, namespace, name, version string) (*domain.Artifact, error) {
	if err := domain.ValidateIdentity(namespace, name, version); err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, actor, domain.ActionYank, namespace, name); err != nil {
		return nil, err
	}
	var result *domain.Artifact
	err := dbtx.RunInTxOn(ctx, s.store, func(txCtx context.Context) error {
		artifact, err := s.store.GetArtifact(txCtx, namespace, name, version)
		if err != nil {
			return err
		}
		if artifact.Status == domain.StatusActive {
			result = artifact
			return s.appendAudit(txCtx, artifact, actor, "registry.unyank", map[string]any{"idempotent": true})
		}
		changed, err := s.store.UpdateStatus(txCtx, namespace, name, version, domain.StatusYanked, domain.StatusActive, nil, "")
		if err != nil {
			return err
		}
		updated, err := s.store.GetArtifact(txCtx, namespace, name, version)
		if err != nil {
			return err
		}
		if !changed && updated.Status != domain.StatusActive {
			return fmt.Errorf("%w: version %s/%s@%s changed concurrently", domain.ErrConflict, namespace, name, version)
		}
		result = updated
		return s.appendAudit(txCtx, updated, actor, "registry.unyank", map[string]any{"idempotent": !changed})
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// RegisterKey 登记一个 active 的 Ed25519 信任公钥（标准 Base64）。同公钥重复
// 登记幂等；不同公钥或复用已吊销 key id 返回 ErrKeyConflict。
func (s *Service) RegisterKey(ctx context.Context, actor, keyID, publicKeyBase64 string) (*domain.Key, error) {
	if err := s.requireActor(actor); err != nil {
		return nil, err
	}
	if err := domain.ValidateKeyID(keyID); err != nil {
		return nil, err
	}
	publicKey, err := domain.DecodePublicKey(publicKeyBase64)
	if err != nil {
		return nil, err
	}
	canonical := domain.EncodePublicKey(publicKey)
	if err := s.authorize(ctx, actor, domain.ActionKey, "", ""); err != nil {
		return nil, err
	}
	if bootstrap, ok := s.trustedKeys[keyID]; ok && !bytes.Equal(bootstrap, publicKey) {
		return nil, fmt.Errorf("%w: key %q conflicts with bootstrap trust", domain.ErrKeyConflict, keyID)
	}
	now := s.timestamp()
	var result *domain.Key
	err = dbtx.RunInTxOn(ctx, s.store, func(txCtx context.Context) error {
		existing, getErr := s.store.GetKey(txCtx, keyID)
		switch {
		case getErr == nil:
			if existing.Status == domain.KeyRevoked {
				return fmt.Errorf("%w: key %q is revoked and cannot be reactivated", domain.ErrKeyConflict, keyID)
			}
			if existing.PublicKeyBase64 != canonical {
				return fmt.Errorf("%w: key %q is already registered with a different public key", domain.ErrKeyConflict, keyID)
			}
			result = existing
			return s.store.AppendAudit(txCtx, keyAudit(keyID, actor, "registry.key.register", now, true))
		case errors.Is(getErr, domain.ErrNotFound):
			key := &domain.Key{KeyID: keyID, PublicKeyBase64: canonical, Status: domain.KeyActive, CreatedAt: now}
			if createErr := s.store.CreateKey(txCtx, key); createErr != nil {
				return createErr
			}
			result = key
			return s.store.AppendAudit(txCtx, keyAudit(keyID, actor, "registry.key.register", now, false))
		default:
			return getErr
		}
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func keyAudit(keyID, actor, action string, at time.Time, idempotent bool) *domain.AuditEntry {
	return &domain.AuditEntry{
		Action:    action,
		Actor:     actor,
		Detail:    map[string]any{"keyId": keyID, "idempotent": idempotent, "at": at.Format(time.RFC3339Nano)},
		CreatedAt: at,
	}
}

// RevokeKey 吊销签名 key（active -> revoked，幂等）。吊销立即阻止用该 key 的
// 新发布，也阻止拉取由其签名的既有制品；应同时 yank 受影响的版本。
// 仅存在于 bootstrap 的 key 会物化为一行 revoked 记录，确保重启后仍生效。
func (s *Service) RevokeKey(ctx context.Context, actor, keyID string) (*domain.Key, error) {
	if err := s.requireActor(actor); err != nil {
		return nil, err
	}
	if err := domain.ValidateKeyID(keyID); err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, actor, domain.ActionKey, "", ""); err != nil {
		return nil, err
	}
	now := s.timestamp()
	var result *domain.Key
	err := dbtx.RunInTxOn(ctx, s.store, func(txCtx context.Context) error {
		existing, getErr := s.store.GetKey(txCtx, keyID)
		switch {
		case getErr == nil:
			if existing.Status == domain.KeyRevoked {
				result = existing
				return s.store.AppendAudit(txCtx, keyAudit(keyID, actor, "registry.key.revoke", now, true))
			}
			changed, err := s.store.RevokeKey(txCtx, keyID, now)
			if err != nil {
				return err
			}
			updated, err := s.store.GetKey(txCtx, keyID)
			if err != nil {
				return err
			}
			if !changed && updated.Status != domain.KeyRevoked {
				return fmt.Errorf("%w: key %q changed concurrently", domain.ErrKeyConflict, keyID)
			}
			result = updated
			return s.store.AppendAudit(txCtx, keyAudit(keyID, actor, "registry.key.revoke", now, !changed))
		case errors.Is(getErr, domain.ErrNotFound):
			bootstrap, ok := s.trustedKeys[keyID]
			if !ok {
				return fmt.Errorf("%w: key %q", domain.ErrNotFound, keyID)
			}
			key := &domain.Key{
				KeyID:           keyID,
				PublicKeyBase64: domain.EncodePublicKey(bootstrap),
				Status:          domain.KeyRevoked,
				CreatedAt:       now,
				RevokedAt:       &now,
			}
			if createErr := s.store.CreateKey(txCtx, key); createErr != nil {
				return createErr
			}
			result = key
			return s.store.AppendAudit(txCtx, keyAudit(keyID, actor, "registry.key.revoke", now, false))
		default:
			return getErr
		}
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ListKeys 返回数据库中已登记的 key 元数据（不包含私钥；bootstrap-only key 不列出）。
func (s *Service) ListKeys(ctx context.Context, actor string) ([]domain.Key, error) {
	if err := s.authorize(ctx, actor, domain.ActionKey, "", ""); err != nil {
		return nil, err
	}
	keys, err := s.store.ListKeys(ctx)
	if err != nil {
		return nil, err
	}
	if keys == nil {
		keys = []domain.Key{}
	}
	return keys, nil
}
