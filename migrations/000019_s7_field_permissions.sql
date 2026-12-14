-- +goose Up
-- 字段级读写权限：空字符串表示不额外限制。
ALTER TABLE mw_field ADD COLUMN IF NOT EXISTS read_permission TEXT NOT NULL DEFAULT '';
ALTER TABLE mw_field ADD COLUMN IF NOT EXISTS write_permission TEXT NOT NULL DEFAULT '';
ALTER TABLE mw_table_column ADD COLUMN IF NOT EXISTS read_permission TEXT NOT NULL DEFAULT '';
ALTER TABLE mw_table_column ADD COLUMN IF NOT EXISTS write_permission TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE mw_table_column DROP COLUMN IF EXISTS write_permission;
ALTER TABLE mw_table_column DROP COLUMN IF EXISTS read_permission;
ALTER TABLE mw_field DROP COLUMN IF EXISTS write_permission;
ALTER TABLE mw_field DROP COLUMN IF EXISTS read_permission;
