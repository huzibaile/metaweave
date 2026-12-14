-- +goose Up
CREATE TABLE IF NOT EXISTS mw_package_asset (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    revision_id UUID NOT NULL REFERENCES mw_metadata_revision(id) ON DELETE CASCADE,
    path TEXT NOT NULL,
    media_type TEXT NOT NULL,
    size BIGINT NOT NULL,
    sha256 TEXT NOT NULL,
    content BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (revision_id, path)
);

CREATE INDEX IF NOT EXISTS idx_mw_package_asset_revision ON mw_package_asset (revision_id);

-- +goose Down
DROP TABLE IF EXISTS mw_package_asset;
