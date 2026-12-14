-- +goose Up
-- +goose StatementBegin
-- DEF-041：设计态 AI 草案。模型只生成完整包清单提案，
-- 人工审批通过后才允许安装；审批与创建人分离（四眼）。
CREATE TABLE IF NOT EXISTS mw_ai_design_draft (
    id              TEXT PRIMARY KEY,
    namespace       TEXT NOT NULL,
    kind            TEXT NOT NULL DEFAULT 'package',
    prompt          TEXT NOT NULL,
    capability      TEXT NOT NULL,
    model           TEXT NOT NULL,
    prompt_version  TEXT NOT NULL,
    proposal        JSONB NOT NULL,
    proposal_hash   TEXT NOT NULL,
    diff            JSONB NOT NULL DEFAULT '[]'::jsonb,
    status          TEXT NOT NULL,
    review_comment  TEXT NOT NULL DEFAULT '',
    created_by      TEXT NOT NULL,
    reviewed_by     TEXT NOT NULL DEFAULT '',
    reviewed_at     TIMESTAMPTZ,
    applied_by      TEXT NOT NULL DEFAULT '',
    applied_at      TIMESTAMPTZ,
    revision_id     TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL,
    CONSTRAINT mw_ai_design_draft_status_check
        CHECK (status IN ('pending', 'approved', 'rejected', 'applied'))
);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX IF NOT EXISTS mw_ai_design_draft_namespace_idx ON mw_ai_design_draft (namespace, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS mw_ai_design_draft;
-- +goose StatementEnd
