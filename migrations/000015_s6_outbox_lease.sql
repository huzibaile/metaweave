-- +goose Up
-- +goose StatementBegin

-- 多实例 outbox 中继：抢占租约，避免同一事件被多个中继同时投递。
-- lease_expires_at 为空表示未被持有；过期租约允许其他实例重新抢占。
ALTER TABLE mw_outbox
    ADD COLUMN IF NOT EXISTS lease_expires_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS leased_by TEXT;

CREATE INDEX IF NOT EXISTS idx_mw_outbox_lease
    ON mw_outbox(lease_expires_at)
    WHERE published_at IS NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS idx_mw_outbox_lease;
ALTER TABLE mw_outbox
    DROP COLUMN IF EXISTS leased_by,
    DROP COLUMN IF EXISTS lease_expires_at;

-- +goose StatementEnd
