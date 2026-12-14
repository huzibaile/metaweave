package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/ai"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	"github.com/huzibaile/metaweave/internal/platform/id"
)

const (
	// DesignCapability 是设计态生成使用的模型能力。
	DesignCapability = "design.package"
	// DesignPromptVersion 标识系统提示与输出契约版本。
	DesignPromptVersion = "design.package.v1"
	designKindPackage   = "package"
	maxDesignPrompt     = 4096
)

// DesignRepository 持久化设计态草案。
type DesignRepository interface {
	CreateDesignDraft(ctx context.Context, draft *domain.DesignDraft) error
	GetDesignDraft(ctx context.Context, id string) (*domain.DesignDraft, error)
	UpdateDesignDraft(ctx context.Context, draft *domain.DesignDraft) error
}

// DesignMetadata 提供当前发布清单并执行批准后的安装。
type DesignMetadata interface {
	PackageExists(ctx context.Context, namespace string) (bool, error)
	CurrentManifest(ctx context.Context, namespace string) ([]byte, error)
	InstallManifest(ctx context.Context, raw []byte, actor string) (*domainmeta.InstallRecord, error)
}

// DesignService 编排“生成→差异预览→人工审批→安装发布”的设计态 AI 流程。
// 首版只允许为新命名空间生成完整包清单，避免覆盖式升级丢失字段权限。
type DesignService struct {
	repo     DesignRepository
	gateway  domain.Completer
	metadata DesignMetadata
	audit    AuditWriter
	now      func() time.Time
}

// DesignOption 定制设计态 AI 服务。
type DesignOption func(*DesignService)

// WithDesignClock 注入时钟。
func WithDesignClock(now func() time.Time) DesignOption {
	return func(s *DesignService) {
		if now != nil {
			s.now = now
		}
	}
}

// NewDesignService 创建设计态 AI 服务。
func NewDesignService(repo DesignRepository, gateway domain.Completer, metadata DesignMetadata, audit AuditWriter, opts ...DesignOption) *DesignService {
	s := &DesignService{repo: repo, gateway: gateway, metadata: metadata, audit: audit, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// GenerateDraft 调用受控模型生成完整包清单提案并落库为待审批草案。
func (s *DesignService) GenerateDraft(ctx context.Context, namespace, prompt, actor string) (*domain.DesignDraft, error) {
	namespace = strings.TrimSpace(namespace)
	prompt = strings.TrimSpace(prompt)
	if err := domainmeta.ValidateIdentifier("namespace", namespace); err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrInvalidInput, err)
	}
	if prompt == "" || len(prompt) > maxDesignPrompt {
		return nil, fmt.Errorf("%w: prompt must be 1..%d characters", domain.ErrInvalidInput, maxDesignPrompt)
	}
	if actor == "" {
		return nil, fmt.Errorf("%w: actor is required", domain.ErrInvalidInput)
	}
	if s.gateway == nil || !s.gateway.Enabled() {
		return nil, domain.ErrUnavailable
	}
	exists, err := s.metadata.PackageExists(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, fmt.Errorf("%w: namespace %q already exists; design drafts only create new packages", domain.ErrInvalidInput, namespace)
	}

	system := "你是 MetaWeave 元数据设计助手。只输出一个 JSON 对象，不要 Markdown。" +
		"对象必须符合 metaweave/v1alpha1 Package 清单：apiVersion、kind=PackageManifest、namespace、name、" +
		"packageKind(application|industry|common|customer_extension)、version(语义化)、description、resources（logicalId/name/kind/fields）。" +
		"字段支持 logicalId、name、label、type(string|text|integer|decimal|boolean|date|datetime|reference|json)、" +
		"required、unique、indexed、formula、reference（引用资源 logicalId）。不要输出签名、资产或种子数据。"
	response, err := s.gateway.Complete(ctx, domain.CompletionRequest{
		Capability:  DesignCapability,
		DataClass:   domain.DataClassInternal,
		System:      system,
		Messages:    []domain.Message{{Role: "user", Content: prompt}},
		MaxTokens:   4096,
		Temperature: 0.2,
		ExpectJSON:  true,
	})
	if err != nil {
		return nil, err
	}
	if response.JSON == nil {
		return nil, fmt.Errorf("%w: model returned no JSON object", domain.ErrInvalidResponse)
	}
	raw, err := json.Marshal(response.JSON)
	if err != nil {
		return nil, fmt.Errorf("marshal design proposal: %w", err)
	}

	var manifest domainmeta.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("%w: proposal is not a manifest: %v", domain.ErrInvalidInput, err)
	}
	if manifest.Namespace != namespace {
		return nil, fmt.Errorf("%w: proposal namespace %q does not match %q", domain.ErrInvalidInput, manifest.Namespace, namespace)
	}
	manifest.PackageKind = domainmeta.PackageKind(strings.TrimSpace(string(manifest.PackageKind)))
	if err := manifest.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrInvalidInput, err)
	}
	if len(manifest.Resources) == 0 {
		return nil, fmt.Errorf("%w: proposal must declare at least one resource", domain.ErrInvalidInput)
	}
	normalized, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("marshal normalized manifest: %w", err)
	}

	current, err := s.metadata.CurrentManifest(ctx, namespace)
	if err != nil {
		return nil, err
	}
	diff, err := buildDesignDiff(current, normalized)
	if err != nil {
		return nil, err
	}

	now := s.now().UTC()
	draft := &domain.DesignDraft{
		ID:            id.New(),
		Namespace:     namespace,
		Kind:          designKindPackage,
		Prompt:        prompt,
		Capability:    DesignCapability,
		Model:         response.Model,
		PromptVersion: DesignPromptVersion,
		Proposal:      json.RawMessage(normalized),
		ProposalHash:  hashProposal(normalized),
		Diff:          diff,
		Status:        domain.DesignDraftPending,
		CreatedBy:     actor,
		CreatedAt:     now,
	}
	if err := s.repo.CreateDesignDraft(ctx, draft); err != nil {
		return nil, err
	}
	s.writeAudit(ctx, actor, "ai.design.generate", draft.ID, domainaudit.EffectAllow,
		fmt.Sprintf("model=%s promptVersion=%s", response.Model, DesignPromptVersion))
	return draft, nil
}

// GetDraft 读取草案。
func (s *DesignService) GetDraft(ctx context.Context, id string) (*domain.DesignDraft, error) {
	draft, err := s.repo.GetDesignDraft(ctx, id)
	if err != nil {
		return nil, err
	}
	if draft == nil {
		return nil, domain.ErrDesignNotFound
	}
	return draft, nil
}

// DecideDraft 记录人工审批；审批人必须与创建人不同（四眼原则），
// 且提案哈希必须与生成时一致。
func (s *DesignService) DecideDraft(ctx context.Context, draftID, actor string, approve bool, comment, expectedHash string) (*domain.DesignDraft, error) {
	if actor == "" {
		return nil, fmt.Errorf("%w: actor is required", domain.ErrInvalidInput)
	}
	if len(comment) > 2000 {
		return nil, fmt.Errorf("%w: comment must be at most 2000 characters", domain.ErrInvalidInput)
	}
	draft, err := s.GetDraft(ctx, draftID)
	if err != nil {
		return nil, err
	}
	if draft.Status != domain.DesignDraftPending {
		return nil, fmt.Errorf("%w: draft is %s, not pending", domain.ErrDesignConflict, draft.Status)
	}
	if draft.CreatedBy == actor {
		return nil, fmt.Errorf("%w: reviewer must differ from creator", domain.ErrDesignForbidden)
	}
	if expectedHash != "" && expectedHash != draft.ProposalHash {
		return nil, fmt.Errorf("%w: proposal hash mismatch", domain.ErrDesignConflict)
	}
	if hashProposal(draft.Proposal) != draft.ProposalHash {
		return nil, fmt.Errorf("%w: stored proposal hash mismatch", domain.ErrDesignConflict)
	}
	now := s.now().UTC()
	draft.ReviewedBy = actor
	draft.ReviewedAt = &now
	draft.ReviewComment = strings.TrimSpace(comment)
	if approve {
		draft.Status = domain.DesignDraftApproved
	} else {
		draft.Status = domain.DesignDraftRejected
	}
	if err := s.repo.UpdateDesignDraft(ctx, draft); err != nil {
		return nil, err
	}
	action := "ai.design.approve"
	effect := domainaudit.EffectAllow
	if !approve {
		action = "ai.design.reject"
		effect = domainaudit.EffectDeny
	}
	s.writeAudit(ctx, actor, action, draft.ID, effect, draft.ReviewComment)
	return draft, nil
}

// ApplyDraft 安装已批准的清单完成发布；仅审批人可执行。
func (s *DesignService) ApplyDraft(ctx context.Context, draftID, actor string) (*domain.DesignDraft, error) {
	draft, err := s.GetDraft(ctx, draftID)
	if err != nil {
		return nil, err
	}
	if draft.Status != domain.DesignDraftApproved {
		return nil, fmt.Errorf("%w: draft is %s, not approved", domain.ErrDesignConflict, draft.Status)
	}
	if actor == "" || actor != draft.ReviewedBy {
		return nil, fmt.Errorf("%w: only the approver may apply", domain.ErrDesignForbidden)
	}
	if hashProposal(draft.Proposal) != draft.ProposalHash {
		return nil, fmt.Errorf("%w: stored proposal hash mismatch", domain.ErrDesignConflict)
	}
	// 草案生成到审批之间命名空间可能已被占用；此时安装会退化为升级，
	// 可能删除清单外状态，因此拒绝应用。
	exists, err := s.metadata.PackageExists(ctx, draft.Namespace)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, fmt.Errorf("%w: namespace %q was created after the draft", domain.ErrDesignConflict, draft.Namespace)
	}
	record, err := s.metadata.InstallManifest(ctx, draft.Proposal, actor)
	if err != nil {
		s.writeAudit(ctx, actor, "ai.design.apply", draft.ID, domainaudit.EffectDeny, "install failed")
		return nil, err
	}
	now := s.now().UTC()
	draft.Status = domain.DesignDraftApplied
	draft.AppliedBy = actor
	draft.AppliedAt = &now
	draft.RevisionID = record.RevisionID
	if err := s.repo.UpdateDesignDraft(ctx, draft); err != nil {
		return nil, err
	}
	s.writeAudit(ctx, actor, "ai.design.apply", draft.ID, domainaudit.EffectAllow, "revision="+record.RevisionID)
	return draft, nil
}

func (s *DesignService) writeAudit(ctx context.Context, actor, action, resourceID, effect, reason string) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Write(ctx, domainaudit.Record{
		PrincipalID:  actor,
		Action:       action,
		ResourceKind: domainaudit.ResourceKindPackage,
		ResourceID:   resourceID,
		Effect:       effect,
		Outcome:      string(effect),
		Message:      reason,
	})
}

func hashProposal(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// buildDesignDiff 计算提案相对当前发布清单的结构化差异。
func buildDesignDiff(current, proposed []byte) ([]domain.DesignDiff, error) {
	var next domainmeta.Manifest
	if err := json.Unmarshal(proposed, &next); err != nil {
		return nil, fmt.Errorf("decode proposed manifest: %w", err)
	}
	var prev domainmeta.Manifest
	if len(current) > 0 {
		if err := json.Unmarshal(current, &prev); err != nil {
			return nil, fmt.Errorf("decode current manifest: %w", err)
		}
	}
	prevResources := make(map[string]domainmeta.ManifestResource, len(prev.Resources))
	for _, r := range prev.Resources {
		prevResources[r.LogicalID] = r
	}
	var diff []domain.DesignDiff
	for _, r := range next.Resources {
		old, ok := prevResources[r.LogicalID]
		if !ok {
			diff = append(diff, domain.DesignDiff{Resource: r.LogicalID, Change: "resource.added", After: r.Name})
			continue
		}
		delete(prevResources, r.LogicalID)
		oldFields := make(map[string]domainmeta.ManifestField, len(old.Fields))
		for _, f := range old.Fields {
			oldFields[f.LogicalID] = f
		}
		for _, f := range r.Fields {
			before, exists := oldFields[f.LogicalID]
			if !exists {
				diff = append(diff, domain.DesignDiff{Resource: r.LogicalID, Field: f.LogicalID, Change: "field.added", After: string(f.Type)})
				continue
			}
			delete(oldFields, f.LogicalID)
			if beforeJSON, _ := json.Marshal(before); string(beforeJSON) != mustJSON(f) {
				diff = append(diff, domain.DesignDiff{Resource: r.LogicalID, Field: f.LogicalID, Change: "field.changed", Before: string(beforeJSON), After: mustJSON(f)})
			}
		}
		for logicalID := range oldFields {
			diff = append(diff, domain.DesignDiff{Resource: r.LogicalID, Field: logicalID, Change: "field.removed", Before: logicalID})
		}
	}
	for logicalID := range prevResources {
		diff = append(diff, domain.DesignDiff{Resource: logicalID, Change: "resource.removed", Before: logicalID})
	}
	return diff, nil
}

func mustJSON(value any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}
