-- +goose Up
-- +goose StatementBegin

-- Workflow definitions: one logical workflow per resource.
CREATE TABLE IF NOT EXISTS mw_workflow (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id   UUID NOT NULL REFERENCES mw_resource(id) ON DELETE CASCADE,
    logical_id    TEXT NOT NULL,
    name          TEXT NOT NULL,
    initial_state TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by    TEXT NOT NULL DEFAULT '',
    UNIQUE(resource_id, logical_id)
);

CREATE TABLE IF NOT EXISTS mw_workflow_state (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workflow_id UUID NOT NULL REFERENCES mw_workflow(id) ON DELETE CASCADE,
    code        TEXT NOT NULL,
    name        TEXT NOT NULL DEFAULT '',
    final       BOOLEAN NOT NULL DEFAULT false,
    sort_order  INT NOT NULL DEFAULT 0,
    UNIQUE(workflow_id, code)
);

-- One transition per (workflow, action, from state).
CREATE TABLE IF NOT EXISTS mw_workflow_transition (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workflow_id UUID NOT NULL REFERENCES mw_workflow(id) ON DELETE CASCADE,
    action      TEXT NOT NULL,
    from_state  TEXT NOT NULL,
    to_state    TEXT NOT NULL,
    permission  TEXT NOT NULL DEFAULT '',
    UNIQUE(workflow_id, action, from_state)
);

-- Instances: one document flowing through one workflow.
CREATE TABLE IF NOT EXISTS mw_workflow_instance (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workflow_id   UUID NOT NULL REFERENCES mw_workflow(id) ON DELETE RESTRICT,
    document_id   UUID NOT NULL,
    current_state TEXT NOT NULL,
    version       INT NOT NULL DEFAULT 1,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by    TEXT NOT NULL DEFAULT '',
    UNIQUE(workflow_id, document_id)
);

CREATE TABLE IF NOT EXISTS mw_workflow_history (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    instance_id     UUID NOT NULL REFERENCES mw_workflow_instance(id) ON DELETE CASCADE,
    action          TEXT NOT NULL,
    from_state      TEXT NOT NULL,
    to_state        TEXT NOT NULL,
    actor           TEXT NOT NULL DEFAULT '',
    idempotency_key TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Retried transitions with the same key resolve to the existing history row.
CREATE UNIQUE INDEX IF NOT EXISTS uq_mw_workflow_history_key
    ON mw_workflow_history(instance_id, idempotency_key)
    WHERE idempotency_key <> '';

CREATE INDEX IF NOT EXISTS idx_mw_workflow_instance_document ON mw_workflow_instance(document_id);
CREATE INDEX IF NOT EXISTS idx_mw_workflow_history_instance ON mw_workflow_history(instance_id, created_at);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS mw_workflow_history;
DROP TABLE IF EXISTS mw_workflow_instance;
DROP TABLE IF EXISTS mw_workflow_transition;
DROP TABLE IF EXISTS mw_workflow_state;
DROP TABLE IF EXISTS mw_workflow;

-- +goose StatementEnd
