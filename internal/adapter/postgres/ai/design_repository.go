package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	domain "github.com/huzibaile/metaweave/internal/domain/ai"
	"github.com/huzibaile/metaweave/internal/platform/dbtx"
)

const designDraftSelect = `SELECT id, namespace, kind, prompt, capability, model, prompt_version,
	proposal, proposal_hash, diff, status, review_comment, created_by,
	reviewed_by, reviewed_at, applied_by, applied_at, revision_id, created_at
	FROM mw_ai_design_draft`

// CreateDesignDraft 持久化设计态草案。
func (r *Repository) CreateDesignDraft(ctx context.Context, draft *domain.DesignDraft) error {
	diff, err := json.Marshal(draft.Diff)
	if err != nil {
		return fmt.Errorf("marshal design diff: %w", err)
	}
	_, err = dbtx.From(ctx, r.pool).Exec(ctx, `INSERT INTO mw_ai_design_draft
		(id, namespace, kind, prompt, capability, model, prompt_version, proposal,
		 proposal_hash, diff, status, review_comment, created_by, reviewed_by,
		 reviewed_at, applied_by, applied_at, revision_id, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		draft.ID, draft.Namespace, draft.Kind, draft.Prompt, draft.Capability, draft.Model,
		draft.PromptVersion, draft.Proposal, draft.ProposalHash, diff, string(draft.Status),
		draft.ReviewComment, draft.CreatedBy, draft.ReviewedBy, draft.ReviewedAt,
		draft.AppliedBy, draft.AppliedAt, draft.RevisionID, draft.CreatedAt)
	if err != nil {
		return fmt.Errorf("create ai design draft: %w", err)
	}
	return nil
}

// GetDesignDraft 读取设计态草案；不存在返回 (nil, nil)。
func (r *Repository) GetDesignDraft(ctx context.Context, id string) (*domain.DesignDraft, error) {
	row := dbtx.From(ctx, r.pool).QueryRow(ctx, designDraftSelect+` WHERE id=$1`, id)
	draft, err := scanDesignDraft(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ai design draft: %w", err)
	}
	return draft, nil
}

// UpdateDesignDraft 保存审批/应用后的状态。
func (r *Repository) UpdateDesignDraft(ctx context.Context, draft *domain.DesignDraft) error {
	_, err := dbtx.From(ctx, r.pool).Exec(ctx, `UPDATE mw_ai_design_draft SET
		status=$2, review_comment=$3, reviewed_by=$4, reviewed_at=$5,
		applied_by=$6, applied_at=$7, revision_id=$8
		WHERE id=$1`,
		draft.ID, string(draft.Status), draft.ReviewComment, draft.ReviewedBy,
		draft.ReviewedAt, draft.AppliedBy, draft.AppliedAt, draft.RevisionID)
	if err != nil {
		return fmt.Errorf("update ai design draft: %w", err)
	}
	return nil
}

type designScanner interface {
	Scan(dest ...any) error
}

func scanDesignDraft(row designScanner) (*domain.DesignDraft, error) {
	var draft domain.DesignDraft
	var proposal, diff []byte
	var status string
	if err := row.Scan(&draft.ID, &draft.Namespace, &draft.Kind, &draft.Prompt,
		&draft.Capability, &draft.Model, &draft.PromptVersion, &proposal,
		&draft.ProposalHash, &diff, &status, &draft.ReviewComment, &draft.CreatedBy,
		&draft.ReviewedBy, &draft.ReviewedAt, &draft.AppliedBy, &draft.AppliedAt,
		&draft.RevisionID, &draft.CreatedAt); err != nil {
		return nil, err
	}
	draft.Proposal = json.RawMessage(proposal)
	draft.Status = domain.DesignDraftStatus(status)
	if err := json.Unmarshal(diff, &draft.Diff); err != nil {
		return nil, fmt.Errorf("decode design diff: %w", err)
	}
	return &draft, nil
}
