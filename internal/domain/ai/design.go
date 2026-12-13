package ai

import (
	"encoding/json"
	"errors"
	"time"
)

// DesignDraftStatus 是设计态草案的生命周期。
type DesignDraftStatus string

const (
	DesignDraftPending  DesignDraftStatus = "pending"
	DesignDraftApproved DesignDraftStatus = "approved"
	DesignDraftRejected DesignDraftStatus = "rejected"
	DesignDraftApplied  DesignDraftStatus = "applied"
)

var (
	// ErrDesignNotFound 表示草案不存在。
	ErrDesignNotFound = errors.New("ai design draft not found")
	// ErrDesignForbidden 表示审批人不满足四眼原则或无权限。
	ErrDesignForbidden = errors.New("ai design draft not permitted")
	// ErrDesignConflict 表示状态机或内容完整性冲突。
	ErrDesignConflict = errors.New("ai design draft conflict")
)

// DesignDiff 是一条提案相对当前发布状态的差异。
type DesignDiff struct {
	Resource string `json:"resource"`
	Field    string `json:"field,omitempty"`
	Change   string `json:"change"`
	Before   string `json:"before,omitempty"`
	After    string `json:"after,omitempty"`
}

// DesignDraft 是一次设计态 AI 生成的不可变提案及其审批记录。
type DesignDraft struct {
	ID            string            `json:"id"`
	Namespace     string            `json:"namespace"`
	Kind          string            `json:"kind"`
	Prompt        string            `json:"prompt"`
	Capability    string            `json:"capability"`
	Model         string            `json:"model"`
	PromptVersion string            `json:"promptVersion"`
	Proposal      json.RawMessage   `json:"proposal"`
	ProposalHash  string            `json:"proposalHash"`
	Diff          []DesignDiff      `json:"diff"`
	Status        DesignDraftStatus `json:"status"`
	ReviewComment string            `json:"reviewComment,omitempty"`
	CreatedBy     string            `json:"createdBy"`
	ReviewedBy    string            `json:"reviewedBy,omitempty"`
	ReviewedAt    *time.Time        `json:"reviewedAt,omitempty"`
	AppliedBy     string            `json:"appliedBy,omitempty"`
	AppliedAt     *time.Time        `json:"appliedAt,omitempty"`
	RevisionID    string            `json:"revisionId,omitempty"`
	CreatedAt     time.Time         `json:"createdAt"`
}
