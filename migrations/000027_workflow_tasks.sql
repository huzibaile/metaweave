-- +goose Up
-- +goose StatementBegin

-- One open approval task per (instance, state). Rows are deleted when the
-- instance leaves the state, so the table only contains actionable work.
CREATE TABLE IF NOT EXISTS mw_workflow_task (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    instance_id         UUID NOT NULL REFERENCES mw_workflow_instance(id) ON DELETE CASCADE,
    resource_id         UUID NOT NULL REFERENCES mw_resource(id) ON DELETE CASCADE,
    document_id         UUID NOT NULL,
    state               TEXT NOT NULL,
    required_permission TEXT NOT NULL,
    escalate_permission TEXT NOT NULL DEFAULT '',
    due_at              TIMESTAMPTZ,
    escalated_at        TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(instance_id, state)
);

CREATE INDEX IF NOT EXISTS idx_mw_workflow_task_due
    ON mw_workflow_task(due_at) WHERE due_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_mw_workflow_task_instance ON mw_workflow_task(instance_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS mw_workflow_task;

-- +goose StatementEnd
