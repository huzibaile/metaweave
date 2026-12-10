-- +goose Up
-- +goose StatementBegin

-- Field default values are part of the published column mapping: the document
-- service must apply them on create and on nested child rows without consulting
-- the metadata snapshot at write time.
ALTER TABLE mw_table_column ADD COLUMN IF NOT EXISTS default_value TEXT NOT NULL DEFAULT '';

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE mw_table_column DROP COLUMN IF EXISTS default_value;
-- +goose StatementEnd
