-- +goose Up
-- +goose StatementBegin

-- DEF-002：毒事件隔离。超过最大尝试次数的 outbox 事件标记为死信，
-- 不再参与正常领取，也不再出现在待发布列表；人工重放会清空标记。
ALTER TABLE mw_outbox
    ADD COLUMN IF NOT EXISTS dead_lettered_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_mw_outbox_dead_letter
    ON mw_outbox(dead_lettered_at)
    WHERE dead_lettered_at IS NOT NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS idx_mw_outbox_dead_letter;
ALTER TABLE mw_outbox
    DROP COLUMN IF EXISTS dead_lettered_at;

-- +goose StatementEnd
