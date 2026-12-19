-- +goose Up
-- 设计工作台多人协作（DEF-034）：取消排他编辑租约列，改为按用户记录「正在编辑」心跳。
-- 不设排他锁：design.manage 持有者都可编辑同一草稿，保存由 revision 乐观锁保护。
ALTER TABLE mw_design_draft DROP COLUMN lease_owner, DROP COLUMN lease_expires_at;

CREATE TABLE mw_design_editor_presence (
    draft_id     TEXT NOT NULL REFERENCES mw_design_draft (id) ON DELETE CASCADE,
    principal_id TEXT NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL,
    expires_at   TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (draft_id, principal_id)
);

CREATE INDEX mw_design_editor_presence_expires_idx ON mw_design_editor_presence (draft_id, expires_at);

-- +goose Down
DROP TABLE mw_design_editor_presence;
ALTER TABLE mw_design_draft ADD COLUMN lease_owner TEXT NOT NULL DEFAULT '', ADD COLUMN lease_expires_at TIMESTAMPTZ;
