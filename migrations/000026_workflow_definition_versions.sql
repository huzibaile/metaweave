-- +goose Up
-- +goose StatementBegin

-- Workflow definitions become immutable versions. A logical workflow has
-- exactly one active version; instances keep the definition ID they started on.
ALTER TABLE mw_workflow ADD COLUMN IF NOT EXISTS version INT NOT NULL DEFAULT 1;
ALTER TABLE mw_workflow ADD COLUMN IF NOT EXISTS active BOOLEAN NOT NULL DEFAULT true;

ALTER TABLE mw_workflow DROP CONSTRAINT IF EXISTS mw_workflow_resource_id_logical_id_key;
CREATE UNIQUE INDEX IF NOT EXISTS uq_mw_workflow_resource_logical_version
    ON mw_workflow(resource_id, logical_id, version);
CREATE UNIQUE INDEX IF NOT EXISTS uq_mw_workflow_active_logical
    ON mw_workflow(resource_id, logical_id) WHERE active;

ALTER TABLE mw_workflow_instance ADD COLUMN IF NOT EXISTS workflow_version INT NOT NULL DEFAULT 1;
UPDATE mw_workflow_instance i
SET workflow_version = w.version
FROM mw_workflow w
WHERE w.id = i.workflow_id;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE mw_workflow_instance DROP COLUMN IF EXISTS workflow_version;
DROP INDEX IF EXISTS uq_mw_workflow_active_logical;
DROP INDEX IF EXISTS uq_mw_workflow_resource_logical_version;
ALTER TABLE mw_workflow DROP COLUMN IF EXISTS active;
ALTER TABLE mw_workflow DROP COLUMN IF EXISTS version;

-- +goose StatementEnd
