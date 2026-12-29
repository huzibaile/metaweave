-- +goose Up
-- DEF-017 并行会签：状态声明 sign_mode(+signers) 与 veto 流转。
ALTER TABLE mw_workflow_state
    ADD COLUMN IF NOT EXISTS sign_mode TEXT NOT NULL DEFAULT 'single',
    ADD COLUMN IF NOT EXISTS signers TEXT[] NOT NULL DEFAULT '{}';
-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE mw_workflow_state ADD CONSTRAINT mw_workflow_state_sign_mode_check CHECK (sign_mode IN ('single', 'all'));
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;
-- +goose StatementEnd
ALTER TABLE mw_workflow_transition
    ADD COLUMN IF NOT EXISTS veto BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE mw_workflow_task
    ADD COLUMN IF NOT EXISTS sign_mode TEXT NOT NULL DEFAULT 'single',
    ADD COLUMN IF NOT EXISTS signers TEXT[] NOT NULL DEFAULT '{}';
CREATE TABLE IF NOT EXISTS mw_workflow_signoff (
    task_id    UUID NOT NULL REFERENCES mw_workflow_task(id) ON DELETE CASCADE,
    signer_id  TEXT NOT NULL,
    decision   TEXT NOT NULL CHECK (decision IN ('approve', 'veto')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, signer_id)
);
-- +goose Down
DROP TABLE IF EXISTS mw_workflow_signoff;
ALTER TABLE mw_workflow_task DROP COLUMN IF EXISTS signers, DROP COLUMN IF EXISTS sign_mode;
ALTER TABLE mw_workflow_transition DROP COLUMN IF EXISTS veto;
ALTER TABLE mw_workflow_state DROP CONSTRAINT IF EXISTS mw_workflow_state_sign_mode_check,
    DROP COLUMN IF EXISTS signers, DROP COLUMN IF EXISTS sign_mode;
