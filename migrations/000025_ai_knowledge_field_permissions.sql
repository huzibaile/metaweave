-- +goose Up
-- +goose StatementBegin
-- 切片记录读取其字段所需的权限，检索时按调用方字段读权限整片过滤。
ALTER TABLE mw_ai_knowledge_chunk
    ADD COLUMN IF NOT EXISTS permissions TEXT[] NOT NULL DEFAULT '{}';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE mw_ai_knowledge_chunk DROP COLUMN IF EXISTS permissions;
-- +goose StatementEnd
