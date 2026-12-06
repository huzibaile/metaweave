-- +goose Up
-- +goose StatementBegin

CREATE TABLE IF NOT EXISTS mw_resource_table (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id UUID NOT NULL REFERENCES mw_resource(id) ON DELETE RESTRICT,
    table_name TEXT NOT NULL,
    revision_id UUID NOT NULL REFERENCES mw_metadata_revision(id) ON DELETE RESTRICT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (resource_id, revision_id),
    UNIQUE (table_name)
);

CREATE INDEX IF NOT EXISTS idx_mw_resource_table_resource ON mw_resource_table(resource_id);

CREATE TABLE IF NOT EXISTS mw_table_column (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_table_id UUID NOT NULL REFERENCES mw_resource_table(id) ON DELETE CASCADE,
    field_id UUID NOT NULL REFERENCES mw_field(id) ON DELETE RESTRICT,
    field_logical_id TEXT NOT NULL,
    column_name TEXT NOT NULL,
    column_type TEXT NOT NULL,
    formula TEXT,
    required BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (resource_table_id, field_id),
    UNIQUE (resource_table_id, column_name)
);

CREATE INDEX IF NOT EXISTS idx_mw_table_column_table ON mw_table_column(resource_table_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS mw_table_column;
DROP TABLE IF EXISTS mw_resource_table;

-- +goose StatementEnd
