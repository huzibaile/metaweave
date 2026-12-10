-- +goose Up
-- +goose StatementBegin

-- S4 package installation (ADR-024): packages can be disabled without
-- deletion; mw_package_install is the append-only record of every install,
-- upgrade, rollback, deactivation and reactivation attempt.
ALTER TABLE mw_package ADD COLUMN IF NOT EXISTS disabled_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS mw_package_install (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id   UUID NOT NULL REFERENCES mw_package(id) ON DELETE CASCADE,
    operation    TEXT NOT NULL CHECK (operation IN ('install', 'upgrade', 'rollback', 'deactivate', 'reactivate')),
    from_version TEXT NOT NULL DEFAULT '',
    to_version   TEXT NOT NULL,
    revision_id  UUID,
    outcome      TEXT NOT NULL CHECK (outcome IN ('success', 'failed')),
    message      TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_mw_package_install_package ON mw_package_install (package_id, created_at);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS mw_package_install;
ALTER TABLE mw_package DROP COLUMN IF EXISTS disabled_at;

-- +goose StatementEnd
