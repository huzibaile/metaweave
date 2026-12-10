-- +goose Up
-- +goose StatementBegin

-- S4 manifest digest (ADR-024): store the SHA-256 of the canonical manifest
-- JSON on each revision so reinstalling the same version with identical
-- content is an idempotent no-op while different content is a conflict.
ALTER TABLE mw_metadata_revision ADD COLUMN IF NOT EXISTS manifest_digest TEXT NOT NULL DEFAULT '';

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE mw_metadata_revision DROP COLUMN IF EXISTS manifest_digest;

-- +goose StatementEnd
