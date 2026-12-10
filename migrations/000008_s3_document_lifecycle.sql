-- +goose Up
-- +goose StatementBegin

-- Business tables are created dynamically per resource. Add lifecycle columns
-- to every existing document table; future tables include them in CREATE TABLE.
DO $$
DECLARE
    t TEXT;
BEGIN
    FOR t IN
        SELECT table_name
        FROM information_schema.tables
        WHERE table_schema = 'public' AND table_name LIKE 'mw_doc_%' AND table_type = 'BASE TABLE'
    LOOP
        EXECUTE format(
            'ALTER TABLE %I ADD COLUMN IF NOT EXISTS docstatus SMALLINT NOT NULL DEFAULT 0 CHECK (docstatus IN (0,1,2))', t);
        EXECUTE format(
            'ALTER TABLE %I ADD COLUMN IF NOT EXISTS archived_at TIMESTAMPTZ', t);
        EXECUTE format(
            'ALTER TABLE %I ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ', t);
    END LOOP;
END $$;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DO $$
DECLARE
    t TEXT;
BEGIN
    FOR t IN
        SELECT table_name
        FROM information_schema.tables
        WHERE table_schema = 'public' AND table_name LIKE 'mw_doc_%' AND table_type = 'BASE TABLE'
    LOOP
        EXECUTE format('ALTER TABLE %I DROP COLUMN IF EXISTS docstatus', t);
        EXECUTE format('ALTER TABLE %I DROP COLUMN IF EXISTS archived_at', t);
        EXECUTE format('ALTER TABLE %I DROP COLUMN IF EXISTS deleted_at', t);
    END LOOP;
END $$;

-- +goose StatementEnd
