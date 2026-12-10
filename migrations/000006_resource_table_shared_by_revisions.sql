-- +goose Up
-- +goose StatementBegin

-- A physical table is shared by every revision of a resource, while
-- mw_resource_table keeps one row per (resource, revision) mapping. The
-- original UNIQUE (table_name) constraint made publishing a second revision of
-- the same resource fail, so replace it with a plain index.
ALTER TABLE mw_resource_table DROP CONSTRAINT IF EXISTS mw_resource_table_table_name_key;
CREATE INDEX IF NOT EXISTS idx_mw_resource_table_name ON mw_resource_table(table_name);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS idx_mw_resource_table_name;
ALTER TABLE mw_resource_table ADD CONSTRAINT mw_resource_table_table_name_key UNIQUE (table_name);

-- +goose StatementEnd
