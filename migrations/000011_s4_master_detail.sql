-- +goose Up
-- +goose StatementBegin

-- ADR-025: master_detail relations carry the owner field that binds a detail
-- row to its master.
ALTER TABLE mw_relation ADD COLUMN IF NOT EXISTS owner_field TEXT NOT NULL DEFAULT '';

-- Reference columns remember their target resource so delete protection can
-- find referencing tables without rescanning all metadata.
ALTER TABLE mw_table_column ADD COLUMN IF NOT EXISTS reference_resource_id UUID REFERENCES mw_resource(id) ON DELETE SET NULL;

-- Materialized master_detail bindings for one resource table (versioned with
-- the revision, not read from staging state at runtime).
CREATE TABLE IF NOT EXISTS mw_resource_table_relation (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_table_id  UUID NOT NULL REFERENCES mw_resource_table(id) ON DELETE CASCADE,
    name               TEXT NOT NULL,
    target_resource_id UUID NOT NULL REFERENCES mw_resource(id) ON DELETE CASCADE,
    child_table_name   TEXT NOT NULL,
    owner_field        TEXT NOT NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (resource_table_id, name)
);

CREATE INDEX IF NOT EXISTS idx_mw_table_relation_target ON mw_table_column(reference_resource_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS mw_resource_table_relation;
ALTER TABLE mw_table_column DROP COLUMN IF EXISTS reference_resource_id;
ALTER TABLE mw_relation DROP COLUMN IF EXISTS owner_field;

-- +goose StatementEnd
