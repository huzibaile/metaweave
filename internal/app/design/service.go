// Package design 提供可视化设计工作台的草稿用例（DEF-034）。
package design

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/huzibaile/metaweave/internal/domain/audit"
	domain "github.com/huzibaile/metaweave/internal/domain/design"
)

const (
	// DefaultPresenceTTL 是「正在编辑」在线状态默认有效期；页面需在到期前心跳续期。
	// 不设排他编辑锁：design.read/design.write 持有者都可查看/编辑同一草稿，保存由 revision 乐观锁保护。
	DefaultPresenceTTL = 60 * time.Second
	// MaxNameLength 是草稿名称的最大字符数。
	MaxNameLength = 120
	// MaxDefinitionBytes 是草稿定义 JSON 的大小上限。
	MaxDefinitionBytes = 512 << 10
	// ExportFormat 是设计草稿导入导出文件的格式标识；导入只接受该版本。
	ExportFormat = "metaweave.design-draft.v1"
	// 设计工作台使用的权限资源与动作（ADR-058，基线假设待 PRODUCT-TBD-04 正式确认）。
	// read 查看草稿列表/详情；write 新建/保存/删除草稿与在线心跳；publish 是工作台「保存并发布」
	// 按钮的入口门控（发布数据面仍由既有元数据注册/发布权限与校验把关）。
	// manage 是拆权前的单一动作，作为兼容别名隐含 read/write/publish，既有授权无需迁移。
	PermissionResource = "design"
	PermissionRead     = "design.read"
	PermissionWrite    = "design.write"
	PermissionPublish  = "design.publish"
	PermissionManage   = "design.manage"
)

// Authorizer 判定主体能否使用设计工作台；返回错误表示拒绝。
type Authorizer interface {
	Authorize(ctx context.Context, principalID, action string) error
}

// AuditWriter 记录设计草稿审计；由审计服务实现。
type AuditWriter interface {
	Write(ctx context.Context, record audit.Record) error
}

// Repository 持久化设计草稿。Save 必须是原子的修订号条件更新，并在失败时
// 返回 domain.ErrNotFound / domain.ErrRevisionConflict；在线状态是每人的心跳记录。
type Repository interface {
	Create(ctx context.Context, draft domain.Draft) error
	Get(ctx context.Context, id string) (*domain.Draft, error)
	List(ctx context.Context, kind domain.Kind) ([]domain.Draft, error)
	Save(ctx context.Context, id, name string, definition []byte, baseRevision int, actor string, now time.Time) (domain.Draft, error)
	Delete(ctx context.Context, id, actor string, now time.Time) error
	TouchPresence(ctx context.Context, id, actor string, now, expiresAt time.Time) (domain.Draft, error)
	ReleasePresence(ctx context.Context, id, actor string) error
	ListPresence(ctx context.Context, id string, now time.Time) ([]domain.Editor, error)
}

// CreateInput 是新建草稿的输入。
type CreateInput struct {
	Kind       domain.Kind
	Name       string
	Definition map[string]any
}

// ExportEnvelope 是可移植的草稿导出结构：只含类型、名称与定义，
// 不含服务端 ID、修订号、创建者、时间戳或在线状态，导入时总是创建新草稿。
type ExportEnvelope struct {
	Format     string         `json:"format"`
	Kind       domain.Kind    `json:"kind"`
	Name       string         `json:"name"`
	Definition map[string]any `json:"definition"`
}

// ImportInput 与导出结构同形；Server 派生字段（id/revision/createdBy 等）不参与导入。
type ImportInput struct {
	Format     string         `json:"format"`
	Kind       domain.Kind    `json:"kind"`
	Name       string         `json:"name"`
	Definition map[string]any `json:"definition"`
}

// SaveInput 是保存草稿的输入；BaseRevision 必须等于当前修订号。
type SaveInput struct {
	Name         string
	Definition   map[string]any
	BaseRevision int
}

// Service 提供设计草稿用例：草稿保存、修订号乐观锁、在线协作者与权限判定。
type Service struct {
	repo        Repository
	authorizer  Authorizer
	audit       AuditWriter
	now         func() time.Time
	presenceTTL time.Duration
}

// Option 配置服务。
type Option func(*Service)

// WithAuthorizer 注册权限判定器。
func WithAuthorizer(a Authorizer) Option { return func(s *Service) { s.authorizer = a } }

// WithAuditWriter 注册审计写入器。
func WithAuditWriter(w AuditWriter) Option { return func(s *Service) { s.audit = w } }

// WithNow 注入时钟（测试用）。
func WithNow(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithPresenceTTL 覆盖在线状态有效期（测试用）。
func WithPresenceTTL(ttl time.Duration) Option { return func(s *Service) { s.presenceTTL = ttl } }

// NewService 创建设计草稿服务。
func NewService(repo Repository, opts ...Option) *Service {
	s := &Service{repo: repo, now: time.Now, presenceTTL: DefaultPresenceTTL}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.presenceTTL <= 0 {
		s.presenceTTL = DefaultPresenceTTL
	}
	return s
}

// authorize 依次询问候选动作，任一放行即通过；全部拒绝时返回 ErrForbidden。
// 候选动作的最后一项通常是兼容别名 PermissionManage。
func (s *Service) authorize(ctx context.Context, actor string, actions ...string) error {
	if s.authorizer == nil {
		return nil
	}
	var lastErr error
	for _, action := range actions {
		err := s.authorizer.Authorize(ctx, actor, action)
		if err == nil {
			return nil
		}
		lastErr = err
	}
	return fmt.Errorf("%w: %v", domain.ErrForbidden, lastErr)
}

// authorizeRead 判定查看类操作：design.read 或兼容别名 design.manage。
func (s *Service) authorizeRead(ctx context.Context, actor string) error {
	return s.authorize(ctx, actor, PermissionRead, PermissionManage)
}

// authorizeWrite 判定变更类操作：design.write 或兼容别名 design.manage。
func (s *Service) authorizeWrite(ctx context.Context, actor string) error {
	return s.authorize(ctx, actor, PermissionWrite, PermissionManage)
}

func (s *Service) auditWrite(ctx context.Context, actor, action, resourceID string, after map[string]any) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Write(ctx, audit.Record{
		ID:           uuid.NewString(),
		Timestamp:    s.now().UTC(),
		PrincipalID:  actor,
		Action:       action,
		ResourceKind: "mw_design_draft",
		ResourceID:   resourceID,
		Effect:       audit.EffectAllow,
		After:        after,
		Message:      "设计工作台草稿",
	})
}

func validateName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || len([]rune(trimmed)) > MaxNameLength {
		return "", fmt.Errorf("%w: 草稿名称需为 1–%d 个字符", domain.ErrInvalid, MaxNameLength)
	}
	return trimmed, nil
}

func validateDefinition(definition map[string]any) error {
	if definition == nil {
		return fmt.Errorf("%w: definition 必须是 JSON 对象", domain.ErrInvalid)
	}
	raw, err := json.Marshal(definition)
	if err != nil {
		return fmt.Errorf("%w: definition 无法序列化: %v", domain.ErrInvalid, err)
	}
	if len(raw) > MaxDefinitionBytes {
		return fmt.Errorf("%w: definition 超过 %d 字节上限", domain.ErrInvalid, MaxDefinitionBytes)
	}
	return nil
}

// attachEditors 填充当前在线的协作者（心跳未过期者）。
func (s *Service) attachEditors(ctx context.Context, d *domain.Draft) {
	if d == nil {
		return
	}
	editors, err := s.repo.ListPresence(ctx, d.ID, s.now().UTC())
	if err != nil {
		return
	}
	d.Editors = editors
}

// List 列出草稿；kind 为空表示全部类型。
func (s *Service) List(ctx context.Context, actor string, kind domain.Kind) ([]domain.Draft, error) {
	if err := s.authorizeRead(ctx, actor); err != nil {
		return nil, err
	}
	if kind != "" && !kind.Valid() {
		return nil, fmt.Errorf("%w: 不支持的草稿类型 %q", domain.ErrInvalid, kind)
	}
	drafts, err := s.repo.List(ctx, kind)
	if err != nil {
		return nil, err
	}
	for i := range drafts {
		s.attachEditors(ctx, &drafts[i])
	}
	return drafts, nil
}

// Get 读取一份草稿。
func (s *Service) Get(ctx context.Context, actor, id string) (domain.Draft, error) {
	if err := s.authorizeRead(ctx, actor); err != nil {
		return domain.Draft{}, err
	}
	d, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.Draft{}, err
	}
	if d == nil {
		return domain.Draft{}, domain.ErrNotFound
	}
	s.attachEditors(ctx, d)
	return *d, nil
}

// Create 新建草稿（修订号 1）。创建者不自动占用编辑租约。
func (s *Service) Create(ctx context.Context, actor string, input CreateInput) (domain.Draft, error) {
	if err := s.authorizeWrite(ctx, actor); err != nil {
		return domain.Draft{}, err
	}
	return s.create(ctx, actor, input, "design.draft.create")
}

func (s *Service) create(ctx context.Context, actor string, input CreateInput, auditAction string) (domain.Draft, error) {
	if !input.Kind.Valid() {
		return domain.Draft{}, fmt.Errorf("%w: 不支持的草稿类型 %q", domain.ErrInvalid, input.Kind)
	}
	name, err := validateName(input.Name)
	if err != nil {
		return domain.Draft{}, err
	}
	if err := validateDefinition(input.Definition); err != nil {
		return domain.Draft{}, err
	}
	now := s.now().UTC()
	draft := domain.Draft{
		ID:         uuid.NewString(),
		Kind:       input.Kind,
		Name:       name,
		Definition: input.Definition,
		Revision:   1,
		CreatedBy:  actor,
		UpdatedBy:  actor,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.repo.Create(ctx, draft); err != nil {
		return domain.Draft{}, err
	}
	s.auditWrite(ctx, actor, auditAction, draft.ID, map[string]any{
		"kind": string(draft.Kind), "name": draft.Name, "revision": draft.Revision,
	})
	return draft, nil
}

// Export 返回一份草稿的可移植 JSON 文档（要求 design.read 或兼容别名）。
func (s *Service) Export(ctx context.Context, actor, id string) (ExportEnvelope, error) {
	if err := s.authorizeRead(ctx, actor); err != nil {
		return ExportEnvelope{}, err
	}
	d, err := s.repo.Get(ctx, id)
	if err != nil {
		return ExportEnvelope{}, err
	}
	if d == nil {
		return ExportEnvelope{}, domain.ErrNotFound
	}
	return ExportEnvelope{
		Format:     ExportFormat,
		Kind:       d.Kind,
		Name:       d.Name,
		Definition: d.Definition,
	}, nil
}

// Import 从导出文档创建一份新草稿（要求 design.write 或兼容别名）。
// 导入永不覆盖已有草稿：新 ID、修订号 1、创建者/更新者为导入人，并写入 import 审计。
func (s *Service) Import(ctx context.Context, actor string, input ImportInput) (domain.Draft, error) {
	if err := s.authorizeWrite(ctx, actor); err != nil {
		return domain.Draft{}, err
	}
	if input.Format != ExportFormat {
		return domain.Draft{}, fmt.Errorf("%w: 导入文件 format 必须为 %s", domain.ErrInvalid, ExportFormat)
	}
	return s.create(ctx, actor, CreateInput{Kind: input.Kind, Name: input.Name, Definition: input.Definition}, "design.draft.import")
}

// Save 以乐观锁保存草稿：仅当 baseRevision 等于当前修订号时成功；多人可同时编辑，
// 后保存者若基于旧修订号会得到 ErrRevisionConflict，由前端选择重新加载或覆盖。
func (s *Service) Save(ctx context.Context, actor, id string, input SaveInput) (domain.Draft, error) {
	if err := s.authorizeWrite(ctx, actor); err != nil {
		return domain.Draft{}, err
	}
	name, err := validateName(input.Name)
	if err != nil {
		return domain.Draft{}, err
	}
	if err := validateDefinition(input.Definition); err != nil {
		return domain.Draft{}, err
	}
	if input.BaseRevision < 1 {
		return domain.Draft{}, fmt.Errorf("%w: baseRevision 必须 >= 1", domain.ErrInvalid)
	}
	raw, err := json.Marshal(input.Definition)
	if err != nil {
		return domain.Draft{}, fmt.Errorf("%w: definition 无法序列化: %v", domain.ErrInvalid, err)
	}
	now := s.now().UTC()
	saved, err := s.repo.Save(ctx, id, name, raw, input.BaseRevision, actor, now)
	if err != nil {
		return domain.Draft{}, err
	}
	s.attachEditors(ctx, &saved)
	s.auditWrite(ctx, actor, "design.draft.save", saved.ID, map[string]any{
		"name": saved.Name, "revision": saved.Revision, "baseRevision": input.BaseRevision,
	})
	return saved, nil
}

// Delete 删除草稿（要求 design.write 或 design.manage；在线状态随外键级联删除）。
func (s *Service) Delete(ctx context.Context, actor, id string) error {
	if err := s.authorizeWrite(ctx, actor); err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, id, actor, s.now().UTC()); err != nil {
		return err
	}
	s.auditWrite(ctx, actor, "design.draft.delete", id, nil)
	return nil
}

// TouchPresence 记录主体正在编辑该草稿（加入或心跳），返回含在线协作者列表的草稿。
// 不做排他判定：同一草稿可以有多位协作者同时编辑。
func (s *Service) TouchPresence(ctx context.Context, actor, id string) (domain.Draft, error) {
	if err := s.authorizeWrite(ctx, actor); err != nil {
		return domain.Draft{}, err
	}
	now := s.now().UTC()
	d, err := s.repo.TouchPresence(ctx, id, actor, now, now.Add(s.presenceTTL))
	if err != nil {
		return domain.Draft{}, err
	}
	s.attachEditors(ctx, &d)
	return d, nil
}

// ReleasePresence 移除本人的在线状态；未在线时为空操作。
func (s *Service) ReleasePresence(ctx context.Context, actor, id string) error {
	if err := s.authorizeWrite(ctx, actor); err != nil {
		return err
	}
	return s.repo.ReleasePresence(ctx, id, actor)
}
