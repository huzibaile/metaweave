-- +goose Up
-- +goose StatementBegin
ALTER TABLE mw_workflow_state
    ADD COLUMN IF NOT EXISTS assignee_permission TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS timeout_minutes INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS escalate_permission TEXT NOT NULL DEFAULT '';
DO $$
BEGIN
    ALTER TABLE mw_workflow_state
        ADD CONSTRAINT mw_workflow_state_timeout_nonnegative CHECK (timeout_minutes >= 0);
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE mw_workflow_state
    DROP CONSTRAINT IF EXISTS mw_workflow_state_timeout_nonnegative,
    DROP COLUMN IF EXISTS assignee_permission,
    DROP COLUMN IF EXISTS timeout_minutes,
    DROP COLUMN IF EXISTS escalate_permission;
-- +goose StatementEnd
