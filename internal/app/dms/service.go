// Package dms 实现项目文档多版本管理的应用服务。
//
// 服务负责树形节点、文档版本、模板实例化以及编辑中/已定稿
// 两态流程；文件内容写入内容寻址的 blob 存储，数据库只保存
// 摘要键，因此同一份内容在多个版本、多份文档之间只落盘一次。
package dms

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/dms"
	"github.com/huzibaile/metaweave/internal/platform/blob"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

// 授权动作；授权器按资源 dms 判定这些动作。
const (
	// ActionRead 允许浏览树、文档与下载版本。
	ActionRead = "dms.read"
	// ActionWrite 允许建节点、建文档、上传版本、检出与回滚。
	ActionWrite = "dms.write"
	// ActionFinalize 允许定稿文档。
	ActionFinalize = "dms.finalize"
	// ActionAdmin 允许强制释放检出、取消定稿与删除节点。
	ActionAdmin = "dms.admin"
)

// 审计资源类别。
const (
	resourceKindNode         = "dms_node"
	resourceKindDocument     = "dms_document"
	resourceKindTemplate     = "dms_template"
	resourceKindDocumentVers = "dms_version"
)

// 默认参数；生产配置可覆盖。
const (
	defaultLockTTL   = 24 * time.Hour
	defaultMaxUpload = 200 << 20
)

// Authorizer 判定主体是否可执行文档管理动作；返回错误表示拒绝。
type Authorizer interface {
	Authorize(ctx context.Context, principalID, action string) error
}

// AuditWriter 记录文档管理审计；由审计服务实现。
type AuditWriter interface {
	Write(ctx context.Context, record domainaudit.Record) error
}

// Service 提供文档管理用例。
type Service struct {
	repo       domain.Repository
	blobs      *blob.Store
	audit      AuditWriter
	authorizer Authorizer
	enforce    bool
	now        func() time.Time
	lockTTL    time.Duration
	maxUpload  int64
}

// NewService 创建文档管理服务。repo 与 blobs 必须非空。
func NewService(repo domain.Repository, blobs *blob.Store) *Service {
	return &Service{
		repo:      repo,
		blobs:     blobs,
		now:       time.Now,
		lockTTL:   defaultLockTTL,
		maxUpload: defaultMaxUpload,
		enforce:   true,
	}
}

// SetAuditWriter 注册审计写入器；必须在服务开始处理请求前调用。
func (s *Service) SetAuditWriter(writer AuditWriter) { s.audit = writer }

// SetAuthorizer 注册授权器并开启强制权限校验；注册非空授权器即进入强制模式。
func (s *Service) SetAuthorizer(authorizer Authorizer) {
	s.authorizer = authorizer
	if authorizer != nil {
		s.enforce = true
	}
}

// SetEnforcePermissions 显式设置是否强制校验文档权限；仅隔离测试基座可设为 false。
func (s *Service) SetEnforcePermissions(enabled bool) { s.enforce = enabled }

// SetLockTTL 设置检出锁的默认有效期。
func (s *Service) SetLockTTL(ttl time.Duration) {
	if ttl > 0 {
		s.lockTTL = ttl
	}
}

// SetMaxUpload 设置单个文件的大小上限。
func (s *Service) SetMaxUpload(limit int64) {
	if limit > 0 {
		s.maxUpload = limit
	}
}

// MaxUpload 返回单个文件的大小上限。
func (s *Service) MaxUpload() int64 { return s.maxUpload }

// SetClock 替换时钟，供测试注入确定性时间。
func (s *Service) SetClock(clock func() time.Time) {
	if clock != nil {
		s.now = clock
	}
}

// CreateNodeInput 是创建树节点的请求。
type CreateNodeInput struct {
	Actor    string
	ParentID string
	Type     domain.NodeType
	Name     string
	Sequence int
}

// CreateNode 在父节点下创建节点；父节点为空表示根节点。
// 类型与层级只影响展示，服务端不限制父子组合与深度。
func (s *Service) CreateNode(ctx context.Context, in CreateNodeInput) (*domain.Node, error) {
	if err := s.authorize(ctx, in.Actor, ActionWrite); err != nil {
		return nil, err
	}
	name := domain.TrimName(in.Name)
	if name == "" || len([]rune(name)) > 100 {
		return nil, fmt.Errorf("%w: 节点名称长度必须为 1-100 个字符", domain.ErrInvalidInput)
	}
	if !in.Type.Valid() {
		return nil, fmt.Errorf("%w: 未知节点类型", domain.ErrInvalidInput)
	}
	if in.ParentID != "" {
		_, err := s.repo.GetNode(ctx, in.ParentID)
		if err != nil {
			return nil, err
		}
	}
	node := &domain.Node{
		ID:        id.New(),
		ParentID:  in.ParentID,
		Type:      in.Type,
		Name:      name,
		Sequence:  in.Sequence,
		CreatedBy: in.Actor,
		CreatedAt: s.now().UTC(),
	}
	if err := s.repo.CreateNode(ctx, node); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, in.Actor, "dms.node.create", resourceKindNode, node.ID,
		map[string]any{"name": node.Name, "type": string(node.Type), "parentId": node.ParentID}); err != nil {
		return nil, err
	}
	return node, nil
}

// ListTree 返回全部节点；调用方按 parentId 组装树。
func (s *Service) ListTree(ctx context.Context, principalID string) ([]domain.Node, error) {
	if err := s.authorize(ctx, principalID, ActionRead); err != nil {
		return nil, err
	}
	return s.repo.ListNodes(ctx)
}

// DeleteNode 删除空节点；仍有子节点或文档时拒绝。
func (s *Service) DeleteNode(ctx context.Context, nodeID, actor string) error {
	if err := s.authorize(ctx, actor, ActionAdmin); err != nil {
		return err
	}
	if _, err := s.repo.GetNode(ctx, nodeID); err != nil {
		return err
	}
	children, err := s.repo.NodeChildCount(ctx, nodeID)
	if err != nil {
		return err
	}
	documents, err := s.repo.DocumentCount(ctx, nodeID)
	if err != nil {
		return err
	}
	references, err := s.repo.CountDocumentLinksByNode(ctx, nodeID)
	if err != nil {
		return err
	}
	if children > 0 || documents > 0 || references > 0 {
		return fmt.Errorf("%w: 请先删除子节点与文档", domain.ErrNodeNotEmpty)
	}
	if err := s.repo.DeleteNode(ctx, nodeID); err != nil {
		return err
	}
	return s.writeAudit(ctx, actor, "dms.node.delete", resourceKindNode, nodeID, nil)
}

// CreateDocumentInput 是创建文档的请求。
type CreateDocumentInput struct {
	Actor      string
	NodeID     string
	DocType    string
	Title      string
	TemplateID string
}

// CreateDocument 在节点上创建文档；指定模板时以模板当前版本初始化 v1。
func (s *Service) CreateDocument(ctx context.Context, in CreateDocumentInput) (*domain.Document, error) {
	if err := s.authorize(ctx, in.Actor, ActionWrite); err != nil {
		return nil, err
	}
	title := domain.TrimName(in.Title)
	if title == "" || len([]rune(title)) > 200 {
		return nil, fmt.Errorf("%w: 文档标题长度必须为 1-200 个字符", domain.ErrInvalidInput)
	}
	node, err := s.repo.GetNode(ctx, in.NodeID)
	if err != nil {
		return nil, err
	}
	if node.Type == domain.NodeSpace {
		return nil, fmt.Errorf("%w: 文档必须挂在项目、模块或阶段节点上", domain.ErrInvalidInput)
	}
	docType := domain.TrimName(in.DocType)
	now := s.now().UTC()
	doc := &domain.Document{
		ID:        id.New(),
		NodeID:    node.ID,
		DocType:   docType,
		Title:     title,
		State:     domain.StateEditing,
		CreatedBy: in.Actor,
		CreatedAt: now,
		UpdatedAt: now,
	}

	var templateVersion *domain.TemplateVersion
	if in.TemplateID != "" {
		template, err := s.repo.GetTemplate(ctx, in.TemplateID)
		if err != nil {
			return nil, err
		}
		if docType != "" && template.DocType != docType {
			return nil, fmt.Errorf("%w: 文档类型与模板类型不一致", domain.ErrInvalidInput)
		}
		if template.CurrentVersion < 1 {
			return nil, fmt.Errorf("%w: 模板还没有可用版本", domain.ErrInvalidInput)
		}
		doc.TemplateID = template.ID
		doc.DocType = template.DocType
		templateVersion, err = s.repo.GetTemplateVersion(ctx, template.ID, template.CurrentVersion)
		if err != nil {
			return nil, err
		}
	}
	if doc.DocType == "" {
		return nil, fmt.Errorf("%w: 文档类型不能为空", domain.ErrInvalidInput)
	}

	// 模板初始化出的 v1 也参与全文检索：先在事务外读取并提取，失败不阻断文档创建。
	var templateContent contentExtraction
	if templateVersion != nil {
		templateContent = s.extractVersionContent(templateVersion.StorageKey, templateVersion.Filename, templateVersion.ContentType)
	}

	err = s.repo.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.CreateDocument(txCtx, doc); err != nil {
			return err
		}
		if templateVersion != nil {
			version := &domain.Version{
				ID:            id.New(),
				DocumentID:    doc.ID,
				VersionNo:     1,
				SHA256:        templateVersion.SHA256,
				StorageKey:    templateVersion.StorageKey,
				Size:          templateVersion.Size,
				Filename:      templateVersion.Filename,
				ContentType:   templateVersion.ContentType,
				Label:         "从模板初始化",
				Uploader:      in.Actor,
				BaseVersionNo: 0,
				CreatedAt:     now,
			}
			if err := s.repo.CreateVersion(txCtx, version); err != nil {
				return err
			}
			if err := s.repo.UpsertSearchIndex(txCtx, buildIndexRecord(version, templateContent)); err != nil {
				return err
			}
			doc.CurrentVersion = 1
			if err := s.repo.SaveDocument(txCtx, doc); err != nil {
				return err
			}
		}
		return s.writeAudit(txCtx, in.Actor, "dms.document.create", resourceKindDocument, doc.ID,
			map[string]any{"title": doc.Title, "nodeId": doc.NodeID, "templateId": doc.TemplateID})
	})
	if err != nil {
		return nil, err
	}
	return doc, nil
}

// GetDocument 返回文档详情。
func (s *Service) GetDocument(ctx context.Context, docID, principalID string) (*domain.Document, error) {
	if err := s.authorize(ctx, principalID, ActionRead); err != nil {
		return nil, err
	}
	return s.repo.GetDocument(ctx, docID)
}

// ListDocuments 返回节点下的文档。
func (s *Service) ListDocuments(ctx context.Context, nodeID, principalID string) ([]domain.Document, error) {
	if err := s.authorize(ctx, principalID, ActionRead); err != nil {
		return nil, err
	}
	direct, err := s.repo.ListDocuments(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	linked, err := s.repo.ListLinkedDocuments(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Document, 0, len(direct)+len(linked))
	seen := make(map[string]struct{}, len(direct))
	for _, doc := range direct {
		seen[doc.ID] = struct{}{}
		out = append(out, doc)
	}
	for _, doc := range linked {
		if _, exists := seen[doc.ID]; exists {
			continue
		}
		doc.Linked = true
		out = append(out, doc)
	}
	return out, nil
}

// LinkDocument 把已有文档引用到另一个非空间节点（多归属）；文档本体仍只有一份。
func (s *Service) LinkDocument(ctx context.Context, docID, nodeID, actor string) (*domain.DocumentLink, error) {
	if err := s.authorize(ctx, actor, ActionWrite); err != nil {
		return nil, err
	}
	doc, err := s.repo.GetDocument(ctx, docID)
	if err != nil {
		return nil, err
	}
	node, err := s.repo.GetNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if node.Type == domain.NodeSpace {
		return nil, fmt.Errorf("%w: 文档只能引用到项目、模块或阶段节点", domain.ErrInvalidInput)
	}
	if node.ID == doc.NodeID {
		return nil, fmt.Errorf("%w: 文档已在目标节点主归属中", domain.ErrInvalidInput)
	}
	existing, err := s.repo.ListDocumentLinks(ctx, doc.ID)
	if err != nil {
		return nil, err
	}
	for i := range existing {
		if existing[i].NodeID == node.ID {
			return &existing[i], nil
		}
	}
	link := &domain.DocumentLink{
		DocumentID: doc.ID,
		NodeID:     node.ID,
		LinkedBy:   actor,
		LinkedAt:   s.now().UTC(),
	}
	if err := s.repo.CreateDocumentLink(ctx, link); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, actor, "dms.document.link", resourceKindDocument, doc.ID,
		map[string]any{"nodeId": node.ID, "title": doc.Title}); err != nil {
		return nil, err
	}
	return link, nil
}

// UnlinkDocument 移除文档在节点上的引用；主归属不受影响。
func (s *Service) UnlinkDocument(ctx context.Context, docID, nodeID, actor string) error {
	if err := s.authorize(ctx, actor, ActionWrite); err != nil {
		return err
	}
	if strings.TrimSpace(nodeID) == "" {
		return fmt.Errorf("%w: nodeId 不能为空", domain.ErrInvalidInput)
	}
	if err := s.repo.DeleteDocumentLink(ctx, docID, nodeID); err != nil {
		return err
	}
	return s.writeAudit(ctx, actor, "dms.document.unlink", resourceKindDocument, docID,
		map[string]any{"nodeId": nodeID})
}

// ListDocumentLinks 返回文档被引用到的其他节点。
func (s *Service) ListDocumentLinks(ctx context.Context, docID, principalID string) ([]domain.DocumentLink, error) {
	if err := s.authorize(ctx, principalID, ActionRead); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetDocument(ctx, docID); err != nil {
		return nil, err
	}
	return s.repo.ListDocumentLinks(ctx, docID)
}

// RenameDocument 修改编辑中文档的标题。
func (s *Service) RenameDocument(ctx context.Context, docID, title, actor string) (*domain.Document, error) {
	if err := s.authorize(ctx, actor, ActionWrite); err != nil {
		return nil, err
	}
	title = domain.TrimName(title)
	if title == "" || len([]rune(title)) > 200 {
		return nil, fmt.Errorf("%w: 文档标题长度必须为 1-200 个字符", domain.ErrInvalidInput)
	}
	doc, err := s.repo.GetDocument(ctx, docID)
	if err != nil {
		return nil, err
	}
	if err := ensureEditable(doc, actor, s.now().UTC()); err != nil {
		return nil, err
	}
	doc.Title = title
	doc.UpdatedAt = s.now().UTC()
	if err := s.repo.SaveDocument(ctx, doc); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, actor, "dms.document.rename", resourceKindDocument, doc.ID,
		map[string]any{"title": title}); err != nil {
		return nil, err
	}
	return doc, nil
}

// UploadVersionInput 是上传新版本的请求。
type UploadVersionInput struct {
	Actor       string
	Filename    string
	ContentType string
	Label       string
	Comment     string
	// BaseVersion 非空时要求与文档当前版本一致，用于发现并发编辑。
	BaseVersion *int
	Reader      io.Reader
}

// UploadVersion 上传并登记一个新版本；上传者持有检出锁时自动释放。
func (s *Service) UploadVersion(ctx context.Context, docID string, in UploadVersionInput) (*domain.Version, error) {
	if err := s.authorize(ctx, in.Actor, ActionWrite); err != nil {
		return nil, err
	}
	if in.Reader == nil {
		return nil, fmt.Errorf("%w: 缺少文件内容", domain.ErrInvalidInput)
	}
	doc, err := s.repo.GetDocument(ctx, docID)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	if err := ensureEditable(doc, in.Actor, now); err != nil {
		return nil, err
	}
	if in.BaseVersion != nil && *in.BaseVersion != doc.CurrentVersion {
		return nil, fmt.Errorf("%w: 文档已更新到 v%d，请基于最新版本修改", domain.ErrConflict, doc.CurrentVersion)
	}

	sha, size, key, err := s.putContent(in.Reader)
	if err != nil {
		return nil, err
	}
	filename := sanitizeFilename(in.Filename)
	contentType := contentTypeOrJSON(in.ContentType)
	extraction := s.extractVersionContent(key, filename, contentType)
	version := &domain.Version{
		ID:            id.New(),
		DocumentID:    doc.ID,
		SHA256:        sha,
		StorageKey:    key,
		Size:          size,
		Filename:      filename,
		ContentType:   contentType,
		Label:         strings.TrimSpace(in.Label),
		Comment:       strings.TrimSpace(in.Comment),
		BaseVersionNo: doc.CurrentVersion,
		Uploader:      in.Actor,
		CreatedAt:     now,
	}

	err = s.repo.RunInTx(ctx, func(txCtx context.Context) error {
		next, err := s.repo.NextVersionNo(txCtx, doc.ID)
		if err != nil {
			return err
		}
		version.VersionNo = next
		if err := s.repo.CreateVersion(txCtx, version); err != nil {
			return err
		}
		if err := s.repo.UpsertSearchIndex(txCtx, buildIndexRecord(version, extraction)); err != nil {
			return err
		}
		doc.CurrentVersion = next
		doc.UpdatedAt = now
		if doc.LockedBy == in.Actor {
			doc.LockedBy = ""
			doc.LockedAt = nil
			doc.LockExpiresAt = nil
		}
		if err := s.repo.SaveDocument(txCtx, doc); err != nil {
			return err
		}
		return s.writeAudit(txCtx, in.Actor, "dms.version.upload", resourceKindDocumentVers, version.ID,
			map[string]any{
				"documentId": doc.ID,
				"version":    version.VersionNo,
				"sha256":     version.SHA256,
				"filename":   version.Filename,
				"label":      version.Label,
			})
	})
	if err != nil {
		return nil, err
	}
	return version, nil
}

// ListVersions 按版本号倒序返回文档版本。
func (s *Service) ListVersions(ctx context.Context, docID, principalID string) ([]domain.Version, error) {
	if err := s.authorize(ctx, principalID, ActionRead); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetDocument(ctx, docID); err != nil {
		return nil, err
	}
	return s.repo.ListVersions(ctx, docID)
}

// OpenVersion 打开文档版本的下载流。
func (s *Service) OpenVersion(ctx context.Context, docID string, versionNo int, principalID string) (*domain.Version, io.ReadCloser, error) {
	if err := s.authorize(ctx, principalID, ActionRead); err != nil {
		return nil, nil, err
	}
	version, err := s.repo.GetVersion(ctx, docID, versionNo)
	if err != nil {
		return nil, nil, err
	}
	reader, err := s.blobs.Open(version.StorageKey)
	if err != nil {
		return nil, nil, fmt.Errorf("open document version content: %w", err)
	}
	return version, reader, nil
}

// OpenCurrent 打开文档当前版本的下载流。
func (s *Service) OpenCurrent(ctx context.Context, docID, principalID string) (*domain.Version, io.ReadCloser, error) {
	doc, err := s.GetDocument(ctx, docID, principalID)
	if err != nil {
		return nil, nil, err
	}
	if doc.CurrentVersion < 1 {
		return nil, nil, fmt.Errorf("%w: 文档还没有版本", domain.ErrNotFound)
	}
	return s.OpenVersion(ctx, docID, doc.CurrentVersion, principalID)
}

// Rollback 把历史版本内容登记为一个新版本，历史记录不可变。
func (s *Service) Rollback(ctx context.Context, docID string, versionNo int, comment, actor string) (*domain.Version, error) {
	if err := s.authorize(ctx, actor, ActionWrite); err != nil {
		return nil, err
	}
	comment = strings.TrimSpace(comment)
	if comment == "" {
		return nil, fmt.Errorf("%w: 回滚必须填写原因", domain.ErrInvalidInput)
	}
	doc, err := s.repo.GetDocument(ctx, docID)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	if err := ensureEditable(doc, actor, now); err != nil {
		return nil, err
	}
	target, err := s.repo.GetVersion(ctx, docID, versionNo)
	if err != nil {
		return nil, err
	}
	if target.VersionNo == doc.CurrentVersion {
		return nil, fmt.Errorf("%w: 目标版本已是当前版本", domain.ErrInvalidInput)
	}
	// 回滚产生的新版本复用目标版本内容，检索索引也随新版本号刷新。
	extraction := s.extractVersionContent(target.StorageKey, target.Filename, target.ContentType)
	version := &domain.Version{
		ID:            id.New(),
		DocumentID:    doc.ID,
		SHA256:        target.SHA256,
		StorageKey:    target.StorageKey,
		Size:          target.Size,
		Filename:      target.Filename,
		ContentType:   target.ContentType,
		Label:         fmt.Sprintf("回滚至 v%d", target.VersionNo),
		Comment:       comment,
		BaseVersionNo: doc.CurrentVersion,
		Uploader:      actor,
		CreatedAt:     now,
	}
	err = s.repo.RunInTx(ctx, func(txCtx context.Context) error {
		next, err := s.repo.NextVersionNo(txCtx, doc.ID)
		if err != nil {
			return err
		}
		version.VersionNo = next
		if err := s.repo.CreateVersion(txCtx, version); err != nil {
			return err
		}
		if err := s.repo.UpsertSearchIndex(txCtx, buildIndexRecord(version, extraction)); err != nil {
			return err
		}
		doc.CurrentVersion = next
		doc.UpdatedAt = now
		if doc.LockedBy == actor {
			doc.LockedBy = ""
			doc.LockedAt = nil
			doc.LockExpiresAt = nil
		}
		if err := s.repo.SaveDocument(txCtx, doc); err != nil {
			return err
		}
		return s.writeAudit(txCtx, actor, "dms.version.rollback", resourceKindDocumentVers, version.ID,
			map[string]any{"documentId": doc.ID, "version": version.VersionNo, "sourceVersion": target.VersionNo, "reason": comment})
	})
	if err != nil {
		return nil, err
	}
	return version, nil
}

// Lock 为文档建立或续期检出锁；他人持锁时返回 ErrLocked。
func (s *Service) Lock(ctx context.Context, docID, actor string) (*domain.Document, error) {
	if err := s.authorize(ctx, actor, ActionWrite); err != nil {
		return nil, err
	}
	doc, err := s.repo.GetDocument(ctx, docID)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	if doc.State == domain.StateFinalized {
		return nil, domain.ErrFinalized
	}
	if doc.LockActive(now) && doc.LockedBy != actor {
		return nil, fmt.Errorf("%w: 文档已被 %s 检出", domain.ErrLocked, doc.LockedBy)
	}
	expires := now.Add(s.lockTTL)
	doc.LockedBy = actor
	doc.LockedAt = &now
	doc.LockExpiresAt = &expires
	doc.UpdatedAt = now
	if err := s.repo.SaveDocument(ctx, doc); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, actor, "dms.document.lock", resourceKindDocument, doc.ID,
		map[string]any{"expiresAt": expires.Format(time.RFC3339)}); err != nil {
		return nil, err
	}
	return doc, nil
}

// Unlock 释放检出锁；force 需要管理员动作。
func (s *Service) Unlock(ctx context.Context, docID, actor string, force bool) (*domain.Document, error) {
	required := ActionWrite
	if force {
		required = ActionAdmin
	}
	if err := s.authorize(ctx, actor, required); err != nil {
		return nil, err
	}
	doc, err := s.repo.GetDocument(ctx, docID)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	if doc.LockActive(now) && doc.LockedBy != actor && !force {
		return nil, fmt.Errorf("%w: 无法释放他人持有的检出锁", domain.ErrForbidden)
	}
	doc.LockedBy = ""
	doc.LockedAt = nil
	doc.LockExpiresAt = nil
	doc.UpdatedAt = now
	if err := s.repo.SaveDocument(ctx, doc); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, actor, "dms.document.unlock", resourceKindDocument, doc.ID,
		map[string]any{"force": force}); err != nil {
		return nil, err
	}
	return doc, nil
}

// Finalize 把编辑中的文档定稿；定稿后内容不可修改。
func (s *Service) Finalize(ctx context.Context, docID, actor string) (*domain.Document, error) {
	if err := s.authorize(ctx, actor, ActionFinalize); err != nil {
		return nil, err
	}
	doc, err := s.repo.GetDocument(ctx, docID)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	if doc.State == domain.StateFinalized {
		return nil, fmt.Errorf("%w: 文档已定稿", domain.ErrConflict)
	}
	if doc.LockActive(now) && doc.LockedBy != actor {
		return nil, fmt.Errorf("%w: 文档被 %s 检出", domain.ErrLocked, doc.LockedBy)
	}
	if doc.CurrentVersion < 1 {
		return nil, fmt.Errorf("%w: 文档还没有版本，不能定稿", domain.ErrInvalidInput)
	}
	current, err := s.repo.GetVersion(ctx, doc.ID, doc.CurrentVersion)
	if err != nil {
		return nil, err
	}
	if current.Uploader == actor {
		return nil, fmt.Errorf("%w: 定稿人必须是当前版本上传者以外的成员（四眼复核）", domain.ErrForbidden)
	}
	doc.State = domain.StateFinalized
	doc.FinalizedBy = actor
	doc.FinalizedAt = &now
	doc.StatusReason = ""
	doc.LockedBy = ""
	doc.LockedAt = nil
	doc.LockExpiresAt = nil
	doc.UpdatedAt = now
	if err := s.repo.SaveDocument(ctx, doc); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, actor, "dms.document.finalize", resourceKindDocument, doc.ID,
		map[string]any{"version": doc.CurrentVersion}); err != nil {
		return nil, err
	}
	return doc, nil
}

// Reopen 取消定稿并回到编辑中；理由必填并写入文档状态说明。
func (s *Service) Reopen(ctx context.Context, docID, reason, actor string) (*domain.Document, error) {
	if err := s.authorize(ctx, actor, ActionAdmin); err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fmt.Errorf("%w: 取消定稿必须填写理由", domain.ErrInvalidInput)
	}
	doc, err := s.repo.GetDocument(ctx, docID)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	if doc.State != domain.StateFinalized {
		return nil, fmt.Errorf("%w: 只有已定稿文档可以取消定稿", domain.ErrConflict)
	}
	doc.State = domain.StateEditing
	doc.FinalizedBy = ""
	doc.FinalizedAt = nil
	doc.StatusReason = reason
	doc.UpdatedAt = now
	if err := s.repo.SaveDocument(ctx, doc); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, actor, "dms.document.reopen", resourceKindDocument, doc.ID,
		map[string]any{"reason": reason}); err != nil {
		return nil, err
	}
	return doc, nil
}

// CreateTemplate 创建文档模板。
func (s *Service) CreateTemplate(ctx context.Context, docType, name, actor string) (*domain.Template, error) {
	if err := s.authorize(ctx, actor, ActionWrite); err != nil {
		return nil, err
	}
	docType = domain.TrimName(docType)
	name = domain.TrimName(name)
	if docType == "" || len([]rune(docType)) > 50 {
		return nil, fmt.Errorf("%w: 模板类型长度必须为 1-50 个字符", domain.ErrInvalidInput)
	}
	if name == "" || len([]rune(name)) > 100 {
		return nil, fmt.Errorf("%w: 模板名称长度必须为 1-100 个字符", domain.ErrInvalidInput)
	}
	template := &domain.Template{
		ID:        id.New(),
		DocType:   docType,
		Name:      name,
		CreatedBy: actor,
		CreatedAt: s.now().UTC(),
	}
	if err := s.repo.CreateTemplate(ctx, template); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, actor, "dms.template.create", resourceKindTemplate, template.ID,
		map[string]any{"docType": docType, "name": name}); err != nil {
		return nil, err
	}
	return template, nil
}

// ListTemplates 返回全部模板。
func (s *Service) ListTemplates(ctx context.Context, principalID string) ([]domain.Template, error) {
	if err := s.authorize(ctx, principalID, ActionRead); err != nil {
		return nil, err
	}
	return s.repo.ListTemplates(ctx)
}

// UploadTemplateVersion 上传模板新版本并把它设为当前版本。
func (s *Service) UploadTemplateVersion(ctx context.Context, templateID, filename, contentType string, reader io.Reader, actor string) (*domain.TemplateVersion, error) {
	if err := s.authorize(ctx, actor, ActionWrite); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetTemplate(ctx, templateID); err != nil {
		return nil, err
	}
	if reader == nil {
		return nil, fmt.Errorf("%w: 缺少文件内容", domain.ErrInvalidInput)
	}
	sha, size, key, err := s.putContent(reader)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	version := &domain.TemplateVersion{
		ID:          id.New(),
		TemplateID:  templateID,
		SHA256:      sha,
		StorageKey:  key,
		Size:        size,
		Filename:    sanitizeFilename(filename),
		ContentType: contentTypeOrJSON(contentType),
		Uploader:    actor,
		CreatedAt:   now,
	}
	err = s.repo.RunInTx(ctx, func(txCtx context.Context) error {
		next, err := s.repo.NextTemplateVersionNo(txCtx, templateID)
		if err != nil {
			return err
		}
		version.VersionNo = next
		if err := s.repo.CreateTemplateVersion(txCtx, version); err != nil {
			return err
		}
		if err := s.repo.SetTemplateCurrent(txCtx, templateID, next); err != nil {
			return err
		}
		return s.writeAudit(txCtx, actor, "dms.template.version.upload", resourceKindTemplate, templateID,
			map[string]any{"version": next, "sha256": sha, "filename": version.Filename})
	})
	if err != nil {
		return nil, err
	}
	return version, nil
}

// ListTemplateVersions 返回模板版本。
func (s *Service) ListTemplateVersions(ctx context.Context, templateID, principalID string) ([]domain.TemplateVersion, error) {
	if err := s.authorize(ctx, principalID, ActionRead); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetTemplate(ctx, templateID); err != nil {
		return nil, err
	}
	return s.repo.ListTemplateVersions(ctx, templateID)
}

// OpenTemplateVersion 打开模板版本的下载流。
func (s *Service) OpenTemplateVersion(ctx context.Context, templateID string, versionNo int, principalID string) (*domain.TemplateVersion, io.ReadCloser, error) {
	if err := s.authorize(ctx, principalID, ActionRead); err != nil {
		return nil, nil, err
	}
	version, err := s.repo.GetTemplateVersion(ctx, templateID, versionNo)
	if err != nil {
		return nil, nil, err
	}
	reader, err := s.blobs.Open(version.StorageKey)
	if err != nil {
		return nil, nil, fmt.Errorf("open template version content: %w", err)
	}
	return version, reader, nil
}

func (s *Service) authorize(ctx context.Context, actor, action string) error {
	if !s.enforce {
		return nil
	}
	if s.authorizer == nil || strings.TrimSpace(actor) == "" {
		return fmt.Errorf("%w: 文档权限校验未正确配置或缺少调用主体", domain.ErrForbidden)
	}
	if err := s.authorizer.Authorize(ctx, actor, action); err != nil {
		return fmt.Errorf("%w: %v", domain.ErrForbidden, err)
	}
	return nil
}

func (s *Service) putContent(reader io.Reader) (string, int64, string, error) {
	sha, size, key, err := s.blobs.Put(io.LimitReader(reader, s.maxUpload+1))
	if err != nil {
		return "", 0, "", err
	}
	if size > s.maxUpload {
		return "", 0, "", fmt.Errorf("%w: 单个文件不能超过 %d 字节", domain.ErrTooLarge, s.maxUpload)
	}
	return sha, size, key, nil
}

func (s *Service) writeAudit(ctx context.Context, actor, action, resourceKind, resourceID string, after map[string]any) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Write(ctx, domainaudit.Record{
		Timestamp:    s.now().UTC(),
		PrincipalID:  actor,
		Action:       action,
		ResourceKind: resourceKind,
		ResourceID:   resourceID,
		Effect:       domainaudit.EffectAllow,
		After:        after,
	})
}

func ensureEditable(doc *domain.Document, actor string, now time.Time) error {
	if doc.State == domain.StateFinalized {
		return fmt.Errorf("%w: 已定稿文档不可修改，请先取消定稿", domain.ErrFinalized)
	}
	if doc.LockActive(now) && doc.LockedBy != actor {
		return fmt.Errorf("%w: 文档被 %s 检出", domain.ErrLocked, doc.LockedBy)
	}
	return nil
}

func sanitizeFilename(name string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"))
	if base == "" || base == "." || base == "/" {
		return "document"
	}
	return base
}

func contentTypeOrJSON(contentType string) string {
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		return "application/octet-stream"
	}
	return contentType
}
