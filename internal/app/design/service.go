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
	// DefaultLeaseTTL 是编辑租约默认有效期；页面需在到期前续约。
	DefaultLeaseTTL = 120 * time.Second
	// MaxNameLength 是草稿名称的最大字符数。
	MaxNameLength = 120
	// MaxDefinitionBytes 是草稿定义 JSON 的大小上限。
	MaxDefinitionBytes = 512 << 10
	// 设计工作台使用的权限资源与动作。
	PermissionResource = "design"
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

// Repository 持久化设计草稿。Save/AcquireLease 必须是原子的条件更新，并在失败时
// 返回 domain.ErrNotFound / domain.ErrRevisionConflict / domain.ErrLeaseHeld。
type Repository interface {
	Create(ctx context.Context, draft domain.Draft) error
	Get(ctx context.Context, id string) (*domain.Draft, error)
	List(ctx context.Context, kind domain.Kind) ([]domain.Draft, error)
	Save(ctx context.Context, id, name string, definition []byte, baseRevision int, actor string, now time.Time) (domain.Draft, error)
	Delete(ctx context.Context, id, actor string, now time.Time) error
	AcquireLease(ctx context.Context, id, actor string, now, expiresAt time.Time) (domain.Draft, error)
	ReleaseLease(ctx context.Context, id, actor string) error
}

// CreateInput 是新建草稿的输入。
type CreateInput struct {
	Kind       domain.Kind
	Name       string
	Definition map[string]any
}

// SaveInput 是保存草稿的输入；BaseRevision 必须等于当前修订号。
type SaveInput struct {
	Name         string
	Definition   map[string]any
	BaseRevision int
}

// Service 提供设计草稿用例：草稿保存、修订号乐观锁、编辑租约与权限判定。
type Service struct {
	repo       Repository
	authorizer Authorizer
	audit      AuditWriter
	now        func() time.Time
	leaseTTL   time.Duration
}

// Option 配置服务。
type Option func(*Service)

// WithAuthorizer 注册权限判定器。
func WithAuthorizer(a Authorizer) Option { return func(s *Service) { s.authorizer = a } }

// WithAuditWriter 注册审计写入器。
func WithAuditWriter(w AuditWriter) Option { return func(s *Service) { s.audit = w } }

// WithNow 注入时钟（测试用）。
func WithNow(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithLeaseTTL 覆盖租约有效期（测试用）。
func WithLeaseTTL(ttl time.Duration) Option { return func(s *Service) { s.leaseTTL = ttl } }

// NewService 创建设计草稿服务。
func NewService(repo Repository, opts ...Option) *Service {
	s := &Service{repo: repo, now: time.Now, leaseTTL: DefaultLeaseTTL}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.leaseTTL <= 0 {
		s.leaseTTL = DefaultLeaseTTL
	}
	return s
}

func (s *Service) authorize(ctx context.Context, actor string) error {
	if s.authorizer == nil {
		return nil
	}
	if err := s.authorizer.Authorize(ctx, actor, PermissionManage); err != nil {
		return fmt.Errorf("%w: %v", domain.ErrForbidden, err)
	}
	return nil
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

// normalizeLease 清理已经过期的租约信息，让调用方看到空闲状态。
func (s *Service) normalizeLease(d *domain.Draft) {
	if d == nil || d.LeaseExpiresAt == nil {
		return
	}
	if !d.LeaseExpiresAt.After(s.now()) {
		d.LeaseOwner = ""
		d.LeaseExpiresAt = nil
	}
}

// List 列出草稿；kind 为空表示全部类型。
func (s *Service) List(ctx context.Context, actor string, kind domain.Kind) ([]domain.Draft, error) {
	if err := s.authorize(ctx, actor); err != nil {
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
		s.normalizeLease(&drafts[i])
	}
	return drafts, nil
}

// Get 读取一份草稿。
func (s *Service) Get(ctx context.Context, actor, id string) (domain.Draft, error) {
	if err := s.authorize(ctx, actor); err != nil {
		return domain.Draft{}, err
	}
	d, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.Draft{}, err
	}
	if d == nil {
		return domain.Draft{}, domain.ErrNotFound
	}
	s.normalizeLease(d)
	return *d, nil
}

// Create 新建草稿（修订号 1）。创建者不自动占用编辑租约。
func (s *Service) Create(ctx context.Context, actor string, input CreateInput) (domain.Draft, error) {
	if err := s.authorize(ctx, actor); err != nil {
		return domain.Draft{}, err
	}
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
	s.auditWrite(ctx, actor, "design.draft.create", draft.ID, map[string]any{
		"kind": string(draft.Kind), "name": draft.Name, "revision": draft.Revision,
	})
	return draft, nil
}

// Save 以乐观锁保存草稿：仅当 baseRevision 等于当前修订号且租约空闲/由本人持有/已过期时成功。
func (s *Service) Save(ctx context.Context, actor, id string, input SaveInput) (domain.Draft, error) {
	if err := s.authorize(ctx, actor); err != nil {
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
	s.normalizeLease(&saved)
	s.auditWrite(ctx, actor, "design.draft.save", saved.ID, map[string]any{
		"name": saved.Name, "revision": saved.Revision, "baseRevision": input.BaseRevision,
	})
	return saved, nil
}

// Delete 删除草稿；他人持有有效租约时拒绝。
func (s *Service) Delete(ctx context.Context, actor, id string) error {
	if err := s.authorize(ctx, actor); err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, id, actor, s.now().UTC()); err != nil {
		return err
	}
	s.auditWrite(ctx, actor, "design.draft.delete", id, nil)
	return nil
}

// AcquireLease 获取或续租编辑租约；他人持有时返回 ErrLeaseHeld。
func (s *Service) AcquireLease(ctx context.Context, actor, id string) (domain.Draft, error) {
	if err := s.authorize(ctx, actor); err != nil {
		return domain.Draft{}, err
	}
	now := s.now().UTC()
	d, err := s.repo.AcquireLease(ctx, id, actor, now, now.Add(s.leaseTTL))
	if err != nil {
		return domain.Draft{}, err
	}
	s.normalizeLease(&d)
	return d, nil
}

// ReleaseLease 释放本人持有的租约；未持有时为空操作。
func (s *Service) ReleaseLease(ctx context.Context, actor, id string) error {
	if err := s.authorize(ctx, actor); err != nil {
		return err
	}
	return s.repo.ReleaseLease(ctx, id, actor)
}
