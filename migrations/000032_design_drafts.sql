-- +goose Up
-- 设计工作台草稿（DEF-034）：保存可视化编辑中的元数据/流程定义，带修订号乐观锁与编辑租约。
CREATE TABLE mw_design_draft (
    id               TEXT PRIMARY KEY,
    kind             TEXT NOT NULL,
    name             TEXT NOT NULL,
    definition       JSONB NOT NULL,
    revision         INTEGER NOT NULL DEFAULT 1,
    lease_owner      TEXT NOT NULL DEFAULT '',
    lease_expires_at TIMESTAMPTZ,
    created_by       TEXT NOT NULL,
    updated_by       TEXT NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT mw_design_draft_kind_check CHECK (kind IN ('metadata', 'workflow')),
    CONSTRAINT mw_design_draft_revision_check CHECK (revision >= 1)
);

CREATE INDEX mw_design_draft_kind_updated_idx ON mw_design_draft (kind, updated_at DESC);

-- +goose Down
DROP TABLE mw_design_draft;
